//go:build !windows

package shell

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// Dry makes everything that would show on the desktop only say so, for tests
// and development.
var Dry bool

// Scripts is where the short scripts go that terminal windows start with.
var Scripts = filepath.Join(os.TempDir(), "ximium")

// ErrDeclined means the person closed the question for the password.
var ErrDeclined = errors.New("the question for your password was closed")

// environ leaves out what is meant for Ximium's own window.
func environ() []string {
	var out []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "WEBKIT_") && !strings.HasPrefix(kv, "XIMIUM_") && !strings.HasPrefix(kv, "GDK_BACKEND=") {
			out = append(out, kv)
		}
	}
	return out
}

// detach starts a program that stays open after Ximium.
func detach(dir string, env []string, exe string, args ...string) error {
	if Dry {
		log.Println("start", exe, args)
		return nil
	}
	c := exec.Command(exe, args...)
	c.Dir, c.Env = dir, env
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return err
	}
	go func() { _ = c.Wait() }()
	return nil
}

// Start starts a program with arguments, the way a click in the menu would.
func Start(dir string, env []string, exe string, args ...string) error {
	return detach(dir, env, exe, args...)
}

// Terminal opens a command in a terminal window and leaves a prompt there.
func Terminal(dir string, env []string, note string, cmd []string) error {
	return window(dir, env, note, cmd, stay)
}

// TerminalIn opens a terminal window in which an environment of Python is
// active. It has to be the shell that stays which reads its script.
func TerminalIn(dir string, env []string, note, activate string) error {
	q := Quote(activate)
	after := ". " + q + "\n" + stay
	switch filepath.Base(os.Getenv("SHELL")) {
	case "bash":
		after = "rc=$(mktemp)\ncat > \"$rc\" <<'XIMIUM'\n[ -f ~/.bashrc ] && . ~/.bashrc\n. " + q + "\nXIMIUM\necho \"rm -f -- '$rc'\" >> \"$rc\"\nexec \"$SHELL\" --rcfile \"$rc\" -i"
	case "fish":
		after = `exec "$SHELL" -C ` + Quote("source "+Quote(activate+".fish"))
	}
	return window(dir, env, note, nil, after)
}

// Quote wraps a word for sh.
func Quote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n!\"#$&'()*;<=>?[\\]^`{|}~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

var reVarName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// script is what a terminal window starts with: the note, the command, and
// then a prompt that stays.
func script(dir string, env []string, note string, cmd []string, after string) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\nrm -f -- \"$0\"\n")
	if runtime.GOOS == "darwin" {
		b.WriteString("clear\n") // the Terminal shows how it was started
	}
	fmt.Fprintf(&b, "cd -- %s\n", Quote(dir))
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if was, ok := os.LookupEnv(k); reVarName.MatchString(k) && (k == "PATH" || !ok || was != v) {
			fmt.Fprintf(&b, "export %s=%s\n", k, Quote(v))
		}
	}
	if note != "" {
		fmt.Fprintf(&b, "printf '%%s\\n' %s\n", Quote(note))
	}
	if len(cmd) > 0 {
		words := make([]string, len(cmd))
		for i, c := range cmd {
			words[i] = Quote(c)
		}
		b.WriteString(strings.Join(words, " ") + "\n")
	}
	b.WriteString(after + "\n")
	return b.String()
}

// writeScript saves a script for one window. It removes itself when it runs;
// what a window that never opened left behind goes after a day.
func writeScript(text, ending string) (string, error) {
	if err := os.MkdirAll(Scripts, 0o700); err != nil {
		return "", err
	}
	old, _ := filepath.Glob(filepath.Join(Scripts, "window-*"))
	for _, p := range old {
		if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) > 24*time.Hour {
			_ = os.Remove(p)
		}
	}
	f, err := os.CreateTemp(Scripts, "window-*"+ending)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		return "", err
	}
	return f.Name(), f.Chmod(0o700)
}

// Run runs a line in the shell and waits for it.
func Run(ctx context.Context, exe, args string, _, _ bool) (uint32, error) {
	err := exec.CommandContext(ctx, "/bin/sh", "-c", strings.TrimSpace(Quote(exe)+" "+args)).Run()
	return 0, err
}

// IsAdmin reports whether Ximium itself runs as root.
func IsAdmin() bool { return os.Geteuid() == 0 }

func checked(paths []string) error {
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			return errors.New("not a full path")
		}
	}
	return nil
}
