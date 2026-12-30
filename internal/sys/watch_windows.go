package sys

import (
	"context"
	"sync"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type watched struct {
	t    Target
	h    windows.Handle // what to wait for
	key  registry.Key
	dead bool
}

// arm asks Windows to report the next change.
func (w *watched) arm() bool {
	if w.t.Dir != "" {
		return windows.FindNextChangeNotification(w.h) == nil
	}
	// Without the last flag the watch would end with the thread that set it.
	const names, values, anyThread = 1, 4, 0x10000000
	return windows.RegNotifyChangeKeyValue(windows.Handle(w.key), true, names|values|anyThread, w.h, true) == nil
}

func (w *watched) close() {
	if w.t.Dir != "" {
		_ = windows.FindCloseChangeNotification(w.h)
		return
	}
	w.key.Close()
	windows.CloseHandle(w.h)
}

func open(t Target) (*watched, bool) {
	if t.Dir != "" {
		h, err := windows.FindFirstChangeNotification(t.Dir, t.Tree, windows.FILE_NOTIFY_CHANGE_DIR_NAME|windows.FILE_NOTIFY_CHANGE_FILE_NAME)
		return &watched{t: t, h: h}, err == nil
	}
	k, err := registry.OpenKey(hive(t.Hive), t.Key, registry.NOTIFY|view(t.View))
	if err != nil {
		return nil, false
	}
	ev, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		k.Close()
		return nil, false
	}
	w := &watched{t: t, h: ev, key: k}
	if !w.arm() {
		w.close()
		return nil, false
	}
	return w, true
}

// Watch reports changes until ctx ends. Windows waits; nothing is polled.
func Watch(ctx context.Context, targets []Target, changed func(id string)) {
	var ws []*watched
	for _, t := range targets {
		if w, ok := open(t); ok {
			ws = append(ws, w)
		}
	}
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return
	}
	var wg sync.WaitGroup
	for len(ws) > 0 {
		n := min(len(ws), 60) // one wait can cover 64 things
		part := ws[:n]
		ws = ws[n:]
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				hs := []windows.Handle{stop}
				var live []*watched
				for _, w := range part {
					if !w.dead {
						hs, live = append(hs, w.h), append(live, w)
					}
				}
				e, err := windows.WaitForMultipleObjects(hs, false, windows.INFINITE)
				i := int(e - windows.WAIT_OBJECT_0)
				if err != nil || i <= 0 || i > len(live) {
					break
				}
				w := live[i-1]
				w.dead = !w.arm()
				changed(w.t.ID)
			}
			for _, w := range part {
				w.close()
			}
		}()
	}
	<-ctx.Done()
	_ = windows.SetEvent(stop)
	wg.Wait()
	windows.CloseHandle(stop)
}
