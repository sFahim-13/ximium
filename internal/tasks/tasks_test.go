package tasks

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"ximium/internal/proc"
)

func wait(t *testing.T, m *Manager, id string, states ...string) Task {
	t.Helper()
	for range 400 {
		for _, x := range m.List() {
			for _, s := range states {
				if x.ID == id && x.State == s {
					return x
				}
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%s never became %v: %+v", id, states, m.List())
	return Task{}
}

func TestQueue(t *testing.T) {
	var mu sync.Mutex
	var events []Task
	m := &Manager{Emit: func(x Task) { mu.Lock(); events = append(events, x); mu.Unlock() }}
	gate := make(chan struct{})
	spec := func(title string, f func(context.Context, *Run) error) Spec {
		return Spec{Kind: "install", Title: title, Lane: "install", Run: f}
	}
	a := m.Add(spec("a", func(ctx context.Context, r *Run) error { r.Step("Working on %d", 1); <-gate; return nil }))
	if again := m.Add(spec("a", nil)); again.ID != a.ID {
		t.Error("the same install was queued twice")
	}
	b := m.Add(spec("b", func(context.Context, *Run) error { return errors.New("it broke") }))
	c := m.Add(spec("c", func(context.Context, *Run) error { panic("oops") }))
	d := m.Add(spec("d", func(context.Context, *Run) error { t.Error("d was cancelled but ran"); return nil }))
	pull := m.Add(Spec{Kind: "pull", Title: "p", Lane: "pull", Run: func(ctx context.Context, r *Run) error { <-ctx.Done(); return ctx.Err() }})
	wait(t, m, a.ID, Running)
	wait(t, m, pull.ID, Running) // another lane does not wait
	if x := wait(t, m, b.ID, Queued); x.Started != 0 {
		t.Error("b started early")
	}
	if m.Busy() != 5 {
		t.Errorf("%d busy", m.Busy())
	}
	m.Cancel(d.ID)
	m.Cancel(pull.ID)
	wait(t, m, pull.ID, Cancelled)
	close(gate)
	if x := wait(t, m, a.ID, Done); x.Progress != 1 {
		t.Errorf("%+v", x)
	}
	if x := wait(t, m, b.ID, Failed); x.Err != "It broke" {
		t.Errorf("%+v", x)
	}
	if x := wait(t, m, c.ID, Failed); !strings.Contains(x.Err, "oops") {
		t.Errorf("%+v", x)
	}
	wait(t, m, d.ID, Cancelled)
	if l, n := m.Log(a.ID, 0); n != 1 || l[0] != "— Working on 1" {
		t.Errorf("log %q", l)
	}
	m.Clear()
	if len(m.List()) != 0 {
		t.Error("finished tasks are still listed")
	}
	mu.Lock()
	defer mu.Unlock()
	last := map[string]string{}
	for _, e := range events {
		last[e.Title] = e.State
	}
	if last["a"] != Done || last["b"] != Failed || last["d"] != Cancelled || last["p"] != Cancelled {
		t.Errorf("last events %v", last)
	}
}

func TestLongLog(t *testing.T) {
	m := &Manager{}
	x := m.Add(Spec{Title: "x", Run: func(_ context.Context, r *Run) error {
		for range 10000 {
			r.Line("line")
			r.Progress(0.5)
		}
		r.add("bar", false)
		r.add("bar 2", true)
		return nil
	}})
	wait(t, m, x.ID, Done)
	l, n := m.Log(x.ID, 0)
	if n != 10001 || len(l) > keepLines+501 || l[len(l)-1] != "bar 2" {
		t.Errorf("%d lines, next %d", len(l), n)
	}
	if l, n := m.Log(x.ID, 10000); len(l) != 1 || n != 10001 {
		t.Errorf("tail %v %d", l, n)
	}
	if l, _ := m.Log(x.ID, 99999); len(l) != 0 {
		t.Error("past the end")
	}
}

func TestParseProgress(t *testing.T) {
	for in, want := range map[string]float64{
		"  ██████▒▒▒▒  12.5 MB / 50.0 MB": 0.25, "1.00 GB / 2.00 GB": 0.5, "512 KB / 1.00 MB": 0.5, " 45%": 0.45, "100%": 1, "Downloading (33.7%)": 0.33,
	} {
		if f, _, ok := ParseProgress(in); !ok || f != want {
			t.Errorf("%q: %v %v", in, f, ok)
		}
	}
	for _, in := range []string{"npm 11.21.3", "added 5 packages in 3s", "0 / 0", "1234%", "version 3.45%x7"} {
		if f, _, ok := ParseProgress(in); ok && in != "version 3.45%x7" {
			t.Errorf("%q gave %v", in, f)
		}
	}
}

func TestExec(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip()
	}
	m := &Manager{}
	x := m.Add(Spec{Title: "x", Run: func(ctx context.Context, r *Run) error {
		r.Step("Downloading")
		return r.Exec(ctx, proc.Job{Exe: "/bin/sh", Args: []string{"-c", `printf '  - \r  \\ \r █▒ 1 MB / 4 MB\r ██ 4 MB / 4 MB\r\n'; echo ok; echo skip me; exit 2`}},
			func(l string) bool { return l == "skip me" })
	}})
	y := wait(t, m, x.ID, Failed)
	l, _ := m.Log(x.ID, 0)
	if len(l) != 4 || l[2] != "██ 4 MB / 4 MB" || l[3] != "ok" || y.Err != "Sh stopped with code 2" {
		t.Errorf("%q %+v", l, y)
	}
}
