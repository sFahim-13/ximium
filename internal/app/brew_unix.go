//go:build !windows

package app

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"ximium/internal/proc"
	"ximium/internal/scan"
	"ximium/internal/shell"
	"ximium/internal/tasks"
)

func (a *App) brew() string {
	if p := scan.BrewPrefix(a.Sys); p != "" {
		return filepath.Join(p, "bin", "brew")
	}
	return ""
}

var reBrewName = regexp.MustCompile(`^[a-z0-9][a-z0-9@+._-]*(/[a-z0-9][a-z0-9._-]*/[a-z0-9][a-z0-9@+._-]*)?$`)

const needBrew = "This needs Homebrew. Install it from the Install page first and try again."

func (a *App) brewEnv() []string {
	return a.Sys.Environ(map[string]string{"NO_COLOR": "1", "HOMEBREW_NO_COLOR": "1", "HOMEBREW_NO_EMOJI": "1", "HOMEBREW_NO_ENV_HINTS": "1", "NONINTERACTIVE": "1",
		"PATH": filepath.Dir(a.brew()) + ":" + a.Sys.Env("PATH")})
}

// brewRun runs Homebrew. When it wants a password, it goes on in a terminal
// window, because that is where Homebrew asks for it.
func (a *App) brewRun(ctx context.Context, r *tasks.Run, args ...string) error {
	exe := a.brew()
	if exe == "" {
		return errors.New(needBrew)
	}
	complaint, sudo := "", false
	err := r.Exec(ctx, proc.Job{Exe: exe, Args: args, Env: a.brewEnv(), Dir: a.Sys.Home}, func(l string) bool {
		t := strings.TrimSpace(l)
		if m, ok := strings.CutPrefix(t, "==> "); ok && !strings.HasPrefix(m, "Caveats") && len(m) < 120 {
			r.Detail(m)
		}
		if m, ok := strings.CutPrefix(t, "Error: "); ok && complaint == "" {
			complaint = m
		}
		sudo = sudo || strings.HasPrefix(t, "sudo: ") || strings.Contains(t, "requires administrator access")
		return false
	})
	if err == nil || ctx.Err() != nil {
		return err
	}
	if sudo {
		if e := shell.Terminal(a.Sys.Home, a.brewEnv(), "", append([]string{exe}, args...)); e == nil {
			r.Note("Homebrew wants your password for this, so it goes on in the terminal window that has opened.", nil)
			return nil
		}
	}
	if complaint != "" {
		return errors.New(complaint)
	}
	return err
}

// brewOutdated asks Homebrew what is newer.
func (a *App) brewOutdated(ctx context.Context) map[string]string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	var b strings.Builder
	if err := proc.Run(ctx, proc.Job{Exe: a.brew(), Args: []string{"outdated", "--json=v2"}, Env: a.brewEnv(), Dir: a.Sys.Home, Low: true, Line: func(l string, _ bool) { b.WriteString(l + "\n") }}); err != nil {
		return nil
	}
	return readOutdated(b.String())
}

// readOutdated returns the newest versions by row: "brew:<name>" or
// "cask:<name>".
func readOutdated(text string) map[string]string {
	at := strings.IndexByte(text, '{') // after what it says about fetching its list
	if at < 0 {
		return nil
	}
	var v struct {
		Formulae, Casks []struct {
			Name    string `json:"name"`
			Current string `json:"current_version"`
			Pinned  bool   `json:"pinned"`
		}
	}
	if json.NewDecoder(strings.NewReader(text[at:])).Decode(&v) != nil {
		return nil
	}
	out := map[string]string{}
	for _, f := range v.Formulae {
		if !f.Pinned {
			n, _, _ := strings.Cut(f.Current, "_")
			out["brew:"+f.Name[strings.LastIndexByte(f.Name, '/')+1:]] = n
		}
	}
	for _, c := range v.Casks {
		n, _, _ := strings.Cut(c.Current, ",")
		out["cask:"+c.Name] = n
	}
	return out
}
