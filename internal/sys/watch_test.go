package sys

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWatch(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan string, 20)
	done := make(chan struct{})
	go func() {
		Watch(ctx, []Target{{ID: "a", Dir: a}, {ID: "gone", Dir: filepath.Join(a, "no")}, {ID: "b", Dir: b}}, func(id string) { got <- id })
		close(done)
	}()
	time.Sleep(400 * time.Millisecond)
	want := func(id string) {
		t.Helper()
		select {
		case g := <-got:
			if g != id {
				t.Fatalf("got %q, want %q", g, id)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no news about %q", id)
		}
	}
	for i := range 2 { // twice, to see that the watch is set again
		if err := os.Mkdir(filepath.Join(b, string(rune('x'+i))), 0o755); err != nil {
			t.Fatal(err)
		}
		want("b")
		time.Sleep(1100 * time.Millisecond)
		for len(got) > 0 {
			<-got
		}
	}
	if err := os.Mkdir(filepath.Join(a, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	want("a")
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the watch did not end")
	}
}
