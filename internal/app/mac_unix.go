//go:build !windows

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ximium/internal/catalog"
	"ximium/internal/fetch"
	"ximium/internal/proc"
	"ximium/internal/shell"
	"ximium/internal/sys"
	"ximium/internal/tasks"
)

// said runs a program and returns what it printed last.
func (a *App) said(ctx context.Context, exe string, args ...string) (string, error) {
	last := ""
	err := proc.Run(ctx, proc.Job{Exe: exe, Args: args, Env: a.Sys.Environ(nil), Dir: "/", Line: func(l string, _ bool) {
		if t := strings.TrimSpace(l); t != "" {
			last = t
		}
	}})
	return last, err
}

// putApp downloads an app for the Mac, has macOS check who made it, and puts
// it among the other apps.
func (a *App) putApp(ctx context.Context, r *tasks.Run, t *catalog.Tool, d download) error {
	file, clean, err := a.getFile(ctx, r, t.Name, d)
	if err != nil {
		return err
	}
	defer clean()
	r.Step("Unpacking %s", t.Name)
	dir := filepath.Join(filepath.Dir(file), "unpacked")
	switch l := strings.ToLower(d.file); {
	case strings.HasSuffix(l, ".dmg"):
		if err := os.Mkdir(dir, 0o700); err != nil {
			return err
		}
		if said, err := a.said(ctx, "/usr/bin/hdiutil", "attach", "-nobrowse", "-readonly", "-noautoopen", "-mountpoint", dir, file); err != nil {
			return fmt.Errorf("the disk image did not open: %s", firstOf(said, err.Error()))
		}
		defer func() {
			for range 5 {
				if _, err := a.said(context.Background(), "/usr/bin/hdiutil", "detach", dir); err == nil {
					return
				}
				time.Sleep(time.Second)
			}
			_, _ = a.said(context.Background(), "/usr/bin/hdiutil", "detach", "-force", dir)
		}()
	case strings.HasSuffix(l, ".zip"), !strings.Contains(l, "."), strings.HasPrefix(l, "stable"):
		if said, err := a.said(ctx, "/usr/bin/ditto", "-xk", file, dir); err != nil { // keeps what the signature covers
			return fmt.Errorf("it could not be unpacked: %s", firstOf(said, err.Error()))
		}
	default:
		if err := fetch.Unpack(ctx, file, d.file, dir); err != nil {
			return err
		}
	}
	apps, _ := filepath.Glob(filepath.Join(dir, "*.app"))
	if len(apps) == 0 {
		apps, _ = filepath.Glob(filepath.Join(dir, "*", "*.app"))
	}
	if len(apps) == 0 {
		return errors.New("the download holds no app")
	}
	app := apps[0]
	r.Step("Checking who made %s", t.Name)
	if said, err := a.said(ctx, "/usr/bin/codesign", "--verify", "--strict", app); err != nil {
		return fmt.Errorf("its signature is not right, so it was not installed: %s", firstOf(said, err.Error()))
	}
	if said, err := a.said(ctx, "/usr/sbin/spctl", "--assess", "--type", "execute", "--verbose=2", app); err != nil {
		return fmt.Errorf("macOS does not trust it, so it was not installed: %s", firstOf(said, err.Error()))
	}
	r.Step("Installing %s", t.Name)
	folder := a.Sys.At("/Applications")
	if !sys.Writable(folder) {
		folder = filepath.Join(a.Sys.Home, "Applications")
		if err := os.MkdirAll(folder, 0o755); err != nil {
			return err
		}
	}
	to := filepath.Join(folder, filepath.Base(app))
	fresh := filepath.Join(folder, ".ximium-"+filepath.Base(app))
	_ = os.RemoveAll(fresh)
	if said, err := a.said(ctx, "/usr/bin/ditto", app, fresh); err != nil {
		_ = os.RemoveAll(fresh)
		return errors.New(firstOf(said, err.Error()))
	}
	if _, err := os.Lstat(to); err == nil {
		if err := shell.Recycle(to); err != nil {
			_ = os.RemoveAll(fresh)
			return errors.New("macOS did not let Ximium replace the app. Allow it in System Settings, under Privacy & Security and App Management, and try again")
		}
	}
	if err := os.Rename(fresh, to); err != nil {
		_ = os.RemoveAll(fresh)
		return err
	}
	cmd := ""
	for name, in := range d.bins {
		if _, ok := a.link(filepath.Join(to, in), name); ok && sys.Exists(filepath.Join(to, in)) {
			cmd = name
		}
	}
	if cmd != "" {
		return a.onPath(r, cmd)
	}
	return nil
}

// commandLineTools has Apple's own installer bring Git and the compilers.
func (a *App) commandLineTools(ctx context.Context, r *tasks.Run) error {
	git := a.Sys.At("/Library/Developer/CommandLineTools/usr/bin/git")
	if sys.Exists(git) {
		return nil
	}
	r.Step("Asking macOS for its Command Line Tools")
	if err := r.Exec(ctx, proc.Job{Exe: "/usr/bin/xcode-select", Args: []string{"--install"}, Env: a.Sys.Environ(nil), Dir: "/"}, nil); err != nil {
		return err
	}
	r.Detail("Click Install in the window that macOS has opened")
	return a.waitFor(ctx, time.Hour, func() bool { return sys.Exists(git) }, func() bool {
		ps, _ := a.table.List()
		for _, p := range ps {
			if strings.Contains(p.Exe, "Install Command Line Developer Tools") || strings.Contains(p.Exe, "softwareupdated") && p.Mem > 0 && strings.Contains(p.Exe, "Install") {
				return true
			}
		}
		return false
	}, "the window was closed before the tools were installed")
}

// waitFor waits until something is there. While alive says no for a while, it
// gives up.
func (a *App) waitFor(ctx context.Context, most time.Duration, there, alive func() bool, sorry string) error {
	seen := time.Now()
	for start := time.Now(); time.Since(start) < most; {
		if there() {
			return nil
		}
		if alive() {
			seen = time.Now()
		} else if time.Since(seen) > 25*time.Second {
			return errors.New(sorry)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(1500 * time.Millisecond):
		}
	}
	return errors.New(sorry)
}

// installBrew opens Homebrew's own installer in a terminal window, where it
// asks for the password.
func (a *App) installBrew(ctx context.Context, r *tasks.Run) error {
	r.Step("Homebrew's installer runs in the Terminal")
	cmd := []string{"/bin/bash", "-c", `/bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"`}
	if err := shell.Terminal(a.Sys.Home, a.Sys.Environ(nil), "This is the installer from brew.sh. It asks for your password.", cmd); err != nil {
		return err
	}
	r.Detail("Follow Homebrew's installer in the Terminal window")
	if err := a.waitFor(ctx, 40*time.Minute, func() bool { return a.brew() != "" }, func() bool { return true }, "Homebrew was not installed"); err != nil {
		return err
	}
	return nil
}
