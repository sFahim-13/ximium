package sys

import (
	"context"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

func TestWatchRegistry(t *testing.T) {
	const path = `Software\XimiumTest`
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { k.Close(); _ = registry.DeleteKey(registry.CURRENT_USER, path) }()
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan string, 20)
	done := make(chan struct{})
	go func() {
		Watch(ctx, []Target{{ID: "reg", Hive: "HKCU", Key: path}, {ID: "none", Hive: "HKCU", Key: path + `\none`}}, func(id string) { got <- id })
		close(done)
	}()
	time.Sleep(300 * time.Millisecond)
	for i := range 3 {
		if err := k.SetDWordValue("x", uint32(i)); err != nil {
			t.Fatal(err)
		}
		select {
		case <-got:
		case <-time.After(3 * time.Second):
			t.Fatalf("change %d went unnoticed", i)
		}
		time.Sleep(100 * time.Millisecond)
	}
	cancel()
	<-done
}
