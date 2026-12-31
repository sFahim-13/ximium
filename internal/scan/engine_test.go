package scan

import (
	"context"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"ximium/internal/sys"
)

// A scan asked for while another is under way has to wait for a fresh look.
func TestOverlappingScans(t *testing.T) {
	var state, runs atomic.Int32
	entered, hold := make(chan struct{}, 9), make(chan struct{})
	src := &Source{ID: "x", Label: "X", Scan: func(context.Context, *sys.System) ([]Item, error) {
		seen := state.Load()
		runs.Add(1)
		entered <- struct{}{}
		<-hold
		return []Item{{ID: "a", Name: "a", Version: strconv.Itoa(int(seen))}}, nil
	}}
	e := New(sys.Current())
	e.Sources = []*Source{src}
	version := func() string { it, _ := e.Find("a"); return it.Version }
	first, others := make(chan string, 1), make(chan string, 3)
	go func() { e.Scan(context.Background()); first <- version() }()
	<-entered
	state.Store(1) // something was installed after the first look
	for range 3 {
		go func() { e.Scan(context.Background(), "x"); others <- version() }()
	}
	for {
		e.mu.Lock()
		n := len(e.waiting["x"])
		e.mu.Unlock()
		if n == 3 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	hold <- struct{}{}
	<-entered
	select {
	case v := <-others:
		t.Fatalf("returned with the old look: %s", v)
	case <-time.After(30 * time.Millisecond):
	}
	hold <- struct{}{}
	for range 3 {
		if v := <-others; v != "1" {
			t.Errorf("saw %s", v)
		}
	}
	<-first
	if runs.Load() != 2 || len(e.running) != 0 || len(e.waiting) != 0 {
		t.Errorf("%d runs, left %v %v", runs.Load(), e.running, e.waiting)
	}
}
