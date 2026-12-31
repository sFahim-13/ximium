package app

import (
	"context"
	"reflect"
	"slices"
	"sync"
	"time"

	"ximium/internal/docker"
	"ximium/internal/sys"
	"ximium/internal/tasks"
)

// watchTargets lists the places where installs leave a trace.
func (a *App) watchTargets() []sys.Target {
	var out []sys.Target
	for _, s := range a.Eng.Sources {
		if s.Watch == nil {
			continue
		}
		for _, d := range s.Watch(a.Sys) {
			if sys.IsDir(d) {
				out = append(out, sys.Target{ID: s.ID, Dir: d, Tree: s.Tree})
			}
		}
	}
	if a.Sys.Unix() {
		return out
	}
	const un = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`
	return append(out,
		sys.Target{ID: "programs", Hive: "HKLM", Key: un}, sys.Target{ID: "programs", Hive: "HKLM", Key: un, View: sys.View32},
		sys.Target{ID: "programs", Hive: "HKCU", Key: un},
		sys.Target{ID: "store", Hive: "HKCU", Key: `Software\Classes\Local Settings\Software\Microsoft\Windows\CurrentVersion\AppModel\Repository\Packages`},
		sys.Target{ID: "env", Hive: "HKCU", Key: `Environment`},
		sys.Target{ID: "wsl", Hive: "HKCU", Key: `Software\Microsoft\Windows\CurrentVersion\Lxss`})
}

// changing reports whether a task is replacing or removing files.
func (a *App) changing() bool {
	return slices.ContainsFunc(a.Tasks.List(), func(t tasks.Task) bool { return t.Active() && t.Kind != "pull" && t.Kind != "backup" })
}

// watchLoop rescans a source shortly after something about it changes, so
// installs made elsewhere show up on their own. While a task is at work it
// lets go of the folders, because an uninstaller cannot remove a folder that
// is being watched.
func (a *App) watchLoop(ctx context.Context) {
	var mu sync.Mutex
	dirty := map[string]bool{}
	kick := make(chan struct{}, 1)
	changed := func(id string) {
		mu.Lock()
		dirty[id] = true
		mu.Unlock()
		select {
		case kick <- struct{}{}:
		default:
		}
	}
	var targets []sys.Target
	var stop func()
	begin := func() {
		if stop != nil {
			stop()
		}
		targets = a.watchTargets()
		list := targets
		wctx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			sys.Watch(wctx, list, changed)
		}()
		stop = func() {
			cancel()
			<-done
			stop = nil
		}
	}
	begin()
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	dockerUp := docker.Up(ctx)
	tick := time.NewTicker(7 * time.Second)
	defer tick.Stop()
	for n := 0; ; {
		select {
		case <-ctx.Done():
			return
		case <-a.taskPoke:
			if busy := a.changing(); busy && stop != nil {
				stop()
			} else if !busy && stop == nil {
				begin()
				a.Eng.Scan(ctx)
				a.wake()
			}
		case <-kick:
			// Installers make many changes; wait for a quiet moment.
			select {
			case <-ctx.Done():
				return
			case <-time.After(1200 * time.Millisecond):
			}
			mu.Lock()
			ids := []string{}
			for id := range dirty {
				ids = append(ids, id)
			}
			dirty = map[string]bool{}
			mu.Unlock()
			if stop == nil || len(ids) == 0 {
				continue // everything is scanned again after the task
			}
			for _, id := range slices.Clone(ids) {
				switch id {
				case "env":
					a.Sys.RefreshEnv()
					ids = append(ids, "commands", "runtimes")
				case "programs":
					ids = append(ids, "commands", "runtimes", "python")
				}
			}
			a.Eng.Scan(ctx, ids...)
			a.wake()
			if !reflect.DeepEqual(a.watchTargets(), targets) {
				begin()
			}
		case <-tick.C:
			// Docker has no folder to watch; notice it coming and going, and
			// refresh the containers while somebody is looking.
			front := a.watched.Load() == 2
			up := docker.Up(ctx)
			if up != dockerUp || up && front {
				dockerUp = up
				a.Eng.Scan(ctx, "docker")
				a.wake()
			}
			// A folder that did not exist before may be there now.
			if n++; front && n%4 == 0 && stop != nil {
				if next := a.watchTargets(); !reflect.DeepEqual(next, targets) {
					begin()
					a.Eng.Scan(ctx)
					a.wake()
				}
			}
		}
	}
}
