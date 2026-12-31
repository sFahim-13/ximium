package shell

import (
	"errors"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// Open opens a page, file or folder with whatever the desktop uses for it.
func Open(target string) error {
	for _, c := range [][]string{{"xdg-open"}, {"gio", "open"}, {"exo-open"}, {"kde-open"}} {
		if exe, err := exec.LookPath(c[0]); err == nil {
			return detach("", environ(), exe, append(c[1:], target)...)
		}
	}
	if Dry {
		log.Println("open", target)
		return nil
	}
	return errors.New("this system does not say what opens it: xdg-open is missing")
}

func fileURI(path string) string { return (&url.URL{Scheme: "file", Path: path}).String() }

// Reveal shows a file selected in the file manager, or opens a folder.
func Reveal(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return errors.New("it is no longer there")
	}
	if Dry {
		log.Println("reveal", path)
		return nil
	}
	call := "ShowItems"
	if st.IsDir() {
		call = "ShowFolders"
	}
	if bus, err := dbus.ConnectSessionBus(); err == nil {
		defer bus.Close()
		done := bus.Object("org.freedesktop.FileManager1", "/org/freedesktop/FileManager1").
			Go("org.freedesktop.FileManager1."+call, 0, make(chan *dbus.Call, 1), []string{fileURI(path)}, "")
		select {
		case c := <-done.Done:
			if c.Err == nil {
				return nil
			}
		case <-time.After(4 * time.Second):
			return nil // it is on its way
		}
	}
	if !st.IsDir() {
		path = filepath.Dir(path)
	}
	return Open(path)
}

// Launch starts a program.
func Launch(exe string, env []string) error { return detach("", env, exe) }

// Terminals and how they are told to run a command, the ones that belong to a
// desktop first.
var terminals = []struct {
	name    string
	args    []string
	desktop string
}{
	{"ptyxis", []string{"--new-window", "--"}, "GNOME"},
	{"kgx", []string{"--"}, "GNOME"},
	{"gnome-terminal", []string{"--"}, "GNOME"},
	{"konsole", []string{"-e"}, "KDE"},
	{"xfce4-terminal", []string{"-x"}, "XFCE"},
	{"mate-terminal", []string{"-x"}, "MATE"},
	{"qterminal", []string{"-e"}, "LXQt"},
	{"lxterminal", []string{"-e"}, "LXDE"},
	{"deepin-terminal", []string{"-e"}, "Deepin"},
	{"io.elementary.terminal", []string{"-x"}, "Pantheon"},
	{"cosmic-term", []string{"-e"}, "COSMIC"},
	{"tilix", []string{"-e"}, ""},
	{"terminator", []string{"-x"}, ""},
	{"ghostty", []string{"-e"}, ""},
	{"kitty", nil, ""},
	{"alacritty", []string{"-e"}, ""},
	{"wezterm", []string{"start", "--"}, ""},
	{"foot", nil, ""},
	{"urxvt", []string{"-e"}, ""},
	{"xterm", []string{"-e"}, ""},
}

// findTerminal returns the command that opens a terminal window and runs what
// follows. The person's own choice comes first, then what fits the desktop.
func findTerminal(which func(string) string, getenv func(string) string) []string {
	if p := which("xdg-terminal-exec"); p != "" {
		return []string{p}
	}
	if t := getenv("TERMINAL"); t != "" {
		for _, k := range terminals {
			if k.name == filepath.Base(t) {
				if p := which(t); p != "" {
					return append([]string{p}, k.args...)
				}
			}
		}
	}
	desktop := getenv("XDG_CURRENT_DESKTOP")
	for _, k := range terminals {
		if k.desktop != "" && strings.Contains(strings.ToUpper(desktop), strings.ToUpper(k.desktop)) {
			if p := which(k.name); p != "" {
				return append([]string{p}, k.args...)
			}
		}
	}
	if p := which("x-terminal-emulator"); p != "" {
		return []string{p, "-e"}
	}
	for _, k := range terminals {
		if p := which(k.name); p != "" {
			return append([]string{p}, k.args...)
		}
	}
	return nil
}

func look(name string) string {
	p, _ := exec.LookPath(name)
	return p
}

// stay leaves a prompt behind.
const stay = `exec "${SHELL:-/bin/sh}"`

func window(dir string, env []string, note string, cmd []string, after string) error {
	text := script(dir, env, note, cmd, after)
	if Dry {
		log.Println("terminal in", dir, prompt(note, cmd))
		return nil
	}
	term := findTerminal(look, os.Getenv)
	if term == nil {
		return errors.New("there is no terminal program on this computer that Ximium knows")
	}
	p, err := writeScript(text, ".sh")
	if err != nil {
		return err
	}
	return detach(dir, environ(), term[0], append(term[1:], p)...)
}
