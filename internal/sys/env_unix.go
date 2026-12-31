//go:build !windows

package sys

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Current describes the computer Ximium runs on. XIMIUM_ROOT names a made-up
// PC instead, for development.
func Current() *System {
	if root := os.Getenv("XIMIUM_ROOT"); root != "" {
		return Fake(root)
	}
	home, _ := os.UserHomeDir()
	s := Unixlike(runtime.GOOS, "", home)
	if s.OS == "linux" {
		if d := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(d) {
			s.Roaming = d
		}
		if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
			s.Local, s.DataDir = d, filepath.Join(d, "ximium")
		}
	}
	s.shell.real = true
	var path string
	if b, err := os.ReadFile(filepath.Join(s.DataDir, "path.json")); err == nil {
		_ = json.Unmarshal(b, &path)
	}
	s.SetEnv(s.complete(ownEnv(), path))
	s.RefreshDrives()
	return s
}

// shellEnv is what the person's own shell sets up. A program that is started
// from a menu or the Dock knows nothing of that, and so nothing of tools that
// were added to PATH in ~/.zshrc or ~/.bashrc.
type shellEnv struct {
	mu    sync.Mutex
	real  bool // not a made-up system
	stamp string
	vars  map[string]string
}

// Files that shells read when they start.
var shellFiles = []string{
	".profile", ".bash_profile", ".bash_login", ".bashrc", ".zshenv", ".zprofile", ".zshrc", ".zlogin", ".config/fish/config.fish",
	"/etc/profile", "/etc/environment", "/etc/bash.bashrc", "/etc/bashrc", "/etc/zshrc", "/etc/zprofile", "/etc/paths", "/etc/paths.d",
}

func (s *System) shellStamp() string {
	var b strings.Builder
	for _, f := range shellFiles {
		if !filepath.IsAbs(f) {
			f = filepath.Join(s.Home, f)
		}
		if st, err := os.Stat(f); err == nil {
			fmt.Fprintf(&b, "%s %d %d;", f, st.Size(), st.ModTime().UnixNano())
		}
	}
	return b.String() + os.Getenv("SHELL")
}

// RefreshEnv asks the shell for its environment when the files it reads have
// changed since the last time, as they do after some installs.
func (s *System) RefreshEnv() {
	c := &s.shell
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.real {
		return
	}
	if now := s.shellStamp(); now != c.stamp || c.vars == nil {
		c.stamp = now
		if vars := askShell(os.Getenv("SHELL"), true, s.On("darwin")); vars != nil {
			c.vars = vars
			if b, err := json.Marshal(vars["PATH"]); err == nil && os.MkdirAll(s.DataDir, 0o755) == nil {
				_ = os.WriteFile(filepath.Join(s.DataDir, "path.json"), b, 0o600)
			}
		}
	}
	env := ownEnv()
	for k, v := range c.vars {
		env[k] = v
	}
	s.SetEnv(s.complete(env, ""))
}

// ownEnv is the environment Ximium was started with, without what is meant for
// its own window.
func ownEnv() map[string]string {
	m := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok && !strings.HasPrefix(k, "WEBKIT_") && !strings.HasPrefix(k, "XIMIUM_") && k != "GDK_BACKEND" {
			m[k] = v
		}
	}
	return m
}

// complete adds the folders to PATH that installers use, when they are there.
func (s *System) complete(env map[string]string, path string) map[string]string {
	var dirs []string
	seen := map[string]bool{}
	add := func(list ...string) {
		for _, d := range list {
			if d != "" && !seen[d] {
				seen[d] = true
				dirs = append(dirs, d)
			}
		}
	}
	add(filepath.SplitList(path)...)
	add(filepath.SplitList(env["PATH"])...)
	for _, d := range []string{s.Bin(), "/opt/homebrew/bin", "/opt/homebrew/sbin", "/usr/local/bin", "/home/linuxbrew/.linuxbrew/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin",
		"/snap/bin", filepath.Join(s.Home, ".cargo", "bin"), filepath.Join(s.Home, ".bun", "bin"), filepath.Join(s.Home, ".deno", "bin"), filepath.Join(s.Home, "go", "bin")} {
		if IsDir(d) {
			add(d)
		}
	}
	env["PATH"] = strings.Join(dirs, ":")
	if env["HOME"] == "" {
		env["HOME"] = s.Home
	}
	return env
}

const envMark = "\x01XIMIUM\x01"

// PrintEnv writes the environment for askShell, which runs Ximium in the shell.
func PrintEnv() {
	b, _ := json.Marshal(os.Environ())
	fmt.Print(envMark, string(b), envMark)
}

// askShell starts the person's shell the way a terminal would and has it say
// what it set up. On a Mac every window has a login shell. Elsewhere only the
// desktop session has one, and its terminals add to that. A shell that hangs is
// given up on.
func askShell(shell string, session, mac bool) map[string]string {
	self, err := os.Executable()
	if err != nil {
		return nil
	}
	if shell == "" {
		shell = "/bin/sh"
	}
	switch filepath.Base(shell) {
	case "bash", "zsh", "fish", "sh", "dash", "ksh":
	default:
		return nil // others want to be asked in ways of their own
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	say := quote(self) + " --env"
	args := []string{"-i", "-c", say}
	if mac {
		args = []string{"-l", "-i", "-c", say}
	} else if session {
		args = []string{"-l", "-c", "exec " + quote(shell) + " -i -c " + quote(say)}
	}
	c := exec.Command(shell, args...)
	for k, v := range ownEnv() {
		c.Env = append(c.Env, k+"="+v)
	}
	c.Env = append(c.Env, "XIMIUM_ASKS=1", "ZSH_TMUX_AUTOSTART=false")
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var out bytes.Buffer
	c.Stdout = &out
	c.WaitDelay = time.Second
	if c.Start() != nil {
		return nil
	}
	stop := context.AfterFunc(ctx, func() { _ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL) })
	defer stop()
	_ = c.Wait()
	parts := strings.Split(out.String(), envMark)
	if len(parts) != 3 {
		return nil
	}
	var list []string
	if json.Unmarshal([]byte(parts[1]), &list) != nil {
		return nil
	}
	m := map[string]string{}
	for _, kv := range list {
		k, v, ok := strings.Cut(kv, "=")
		switch k {
		case "", "_", "SHLVL", "PWD", "OLDPWD", "TERM", "PS1", "XIMIUM_ASKS", "ZSH_TMUX_AUTOSTART":
			continue
		}
		if ok {
			m[k] = v
		}
	}
	return m
}

// TerminalFinds reports whether somebody who types a command in a new terminal
// window gets the one in ~/.local/bin. Without a name it says whether that
// folder is on PATH at all.
func (s *System) TerminalFinds(cmd string) bool {
	vars := askShell(os.Getenv("SHELL"), false, s.On("darwin"))
	for _, d := range filepath.SplitList(vars["PATH"]) {
		if SamePath(d, s.Bin()) {
			return true
		}
		if cmd != "" && Exists(filepath.Join(d, cmd)) {
			return false
		}
	}
	return false
}

// AddToPath puts ~/.local/bin at the front of PATH in the file that the
// person's shell reads, and returns that file.
func (s *System) AddToPath() (string, error) {
	file, line := s.pathFile(filepath.Base(os.Getenv("SHELL")))
	if file == "" {
		return "", fmt.Errorf("it does not know the shell %s", filepath.Base(os.Getenv("SHELL")))
	}
	b, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		return file, err
	}
	if !strings.Contains(string(b), line) {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return file, err
		}
		text := "\n# Added by Ximium for the tools it installs\n" + line + "\n"
		if len(b) > 0 && b[len(b)-1] != '\n' {
			text = "\n" + text
		}
		f, err := os.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return file, err
		}
		if _, err := f.WriteString(strings.TrimPrefix(text, map[bool]string{true: "\n"}[len(b) == 0])); err != nil {
			f.Close()
			return file, err
		}
		if err := f.Close(); err != nil {
			return file, err
		}
	}
	s.shell.mu.Lock()
	s.shell.vars = nil // ask again
	s.shell.mu.Unlock()
	return file, nil
}

// pathFile names the file where a shell looks for PATH, and what to write.
func (s *System) pathFile(shell string) (file, line string) {
	line = `export PATH="$HOME/.local/bin:$PATH"`
	switch shell {
	case "zsh":
		dir := s.Env("ZDOTDIR")
		if !filepath.IsAbs(dir) {
			dir = s.Home
		}
		return filepath.Join(dir, ".zshrc"), line
	case "bash":
		if !s.On("darwin") {
			return filepath.Join(s.Home, ".bashrc"), line
		}
		for _, n := range []string{".bash_profile", ".bash_login", ".profile"} { // it reads only the first of them
			if Exists(filepath.Join(s.Home, n)) {
				return filepath.Join(s.Home, n), line
			}
		}
		return filepath.Join(s.Home, ".bash_profile"), line
	case "fish":
		return filepath.Join(s.Home, ".config", "fish", "conf.d", "ximium.fish"), `set -gx PATH "$HOME/.local/bin" $PATH`
	case "sh", "dash", "ksh", "":
		return filepath.Join(s.Home, ".profile"), line
	}
	return "", ""
}

func writable(dir string) bool { return unix.Access(dir, unix.W_OK) == nil }
