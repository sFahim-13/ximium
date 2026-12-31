package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"ximium/internal/catalog"
	"ximium/internal/scan"
	"ximium/internal/sys"
	"ximium/internal/tasks"
)

// Do installs, updates, starts, stops or removes tools without a window and
// writes down how it goes. The tests on real computers use it.
func Do(w io.Writer, what string, ids []string) int {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Minute)
	defer cancel()
	a := New(sys.Current())
	a.ctx = ctx
	bad := 0
	a.Emit = func(event string, data any) {
		if n, ok := data.(Notice); ok && event == "notice" {
			fmt.Fprintf(w, "     %s: %s %s\n", n.Kind, n.Title, n.Text)
			if n.Kind == "error" {
				bad++
			}
		}
	}
	a.Sys.RefreshEnv()
	a.Eng.Scan(ctx)
	a.look(ctx)
	go a.pollLoop(ctx)
	for _, id := range ids {
		start := time.Now()
		it, err := a.do(ctx, w, what, id)
		mark := "ok  "
		if err != nil {
			mark = "FAIL"
			bad++
		}
		fmt.Fprintf(w, "%s %s %s in %.1f s", mark, what, id, time.Since(start).Seconds())
		if err != nil {
			fmt.Fprintf(w, ": %v", err)
		}
		if it != nil {
			fmt.Fprintf(w, ": %s %s, %s, %s [%s]", it.Name, it.Version, it.Source, it.Path, strings.Join(it.Can, " "))
		}
		fmt.Fprintln(w)
	}
	a.Close()
	return min(bad, 1)
}

func (a *App) do(ctx context.Context, w io.Writer, what, id string) (*scan.Item, error) {
	look := func() *scan.Item {
		for _, it := range a.Eng.Items() {
			if (it.Tool == id || it.ID == id) && it.Source != "extension" && it.Source != "mcp" {
				return &it
			}
		}
		return nil
	}
	if what == "install" {
		t := catalog.Get(id)
		if t == nil {
			return nil, errors.New("no such tool")
		}
		for _, s := range a.plan(t).Steps {
			fmt.Fprintln(w, "     plan:", s)
		}
		task, err := a.install(t)
		if err == nil {
			err = a.await(ctx, w, task)
		}
		it := look()
		if err == nil && t.Cmd != "" && a.Sys.Unix() && it != nil && it.X["app"] == "" {
			cmd, _, _ := strings.Cut(t.Cmd, " ")
			fmt.Fprintf(w, "     a new terminal finds %s: %v\n", cmd, a.Sys.TerminalFinds(cmd))
		}
		return it, err
	}
	it := look()
	if it == nil {
		return nil, errGone
	}
	action := what
	if what == "uninstall" {
		if it.Source == "container" {
			action = "delete"
		}
		fmt.Fprintf(w, "     also goes: %+v\n", a.goes(it))
	}
	if what == "update" && it.Source == "windows" {
		a.checkUpdates(ctx, true) // winget says how
	}
	out, err := a.act(it.ID, action, "")
	if err != nil {
		return it, err
	}
	if task, ok := out.(tasks.Task); ok {
		err = a.await(ctx, w, task)
		if now := look(); what == "update" && it.Source == "windows" && err == nil && now != nil && now.Version == it.Version {
			return now, errors.New("it is still the old version")
		}
		if what == "uninstall" && err == nil {
			if _, there := a.Eng.Find(it.ID); there {
				return it, errors.New("it is still there")
			}
			return look(), nil // another copy, if there is one
		}
		return look(), err
	}
	for end := time.Now().Add(3 * time.Minute); (what == "start" || what == "restart" || what == "stop") && time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		st := a.state(it.ID)
		if what == "stop" && st == nil {
			return it, nil
		}
		if what != "stop" && st != nil && st.State == "running" && !a.busyServices() {
			fmt.Fprintf(w, "     running: pid %d, ports %v, %s, by Ximium %v, kept from the graphics card %v\n", st.PID, st.Ports, st.URL, st.Mine, st.Held)
			return it, nil
		}
		if what != "stop" && st == nil && !a.busyServices() {
			return it, errors.New("it is not running. " + lastWords(a.logPath(it)))
		}
	}
	if what == "launch" || what == "terminal" {
		return it, nil
	}
	return it, errors.New("it took too long")
}

// await follows a task to its end.
func (a *App) await(ctx context.Context, w io.Writer, t tasks.Task) error {
	next := 0
	for {
		var lines []string
		lines, next = a.Tasks.Log(t.ID, next)
		for _, l := range lines {
			fmt.Fprintln(w, "       "+l)
		}
		all := a.Tasks.List()
		i := slices.IndexFunc(all, func(x tasks.Task) bool { return x.ID == t.ID })
		if i < 0 {
			return errors.New("the task is gone")
		}
		if t = all[i]; !t.Active() {
			if t.Note != "" {
				fmt.Fprintln(w, "     note:", t.Note)
			}
			if t.State != tasks.Done {
				return errors.New(t.State + ": " + t.Err)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}
