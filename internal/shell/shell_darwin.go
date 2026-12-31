package shell

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"
)

const opener = "/usr/bin/open"

// Open opens a page, file or folder with whatever the Mac uses for it.
func Open(target string) error { return detach("", environ(), opener, target) }

// Reveal shows a file or an app selected in the Finder, or opens a folder.
func Reveal(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return errors.New("it is no longer there")
	}
	if st.IsDir() && !strings.HasSuffix(path, ".app") {
		return Open(path)
	}
	return detach("", environ(), opener, "-R", path)
}

// Launch opens an app.
func Launch(app string, _ []string) error { return detach("", environ(), opener, app) }

// stay leaves a prompt behind.
const stay = `exec "${SHELL:-/bin/zsh}" -l`

// window is one of the Terminal, or of whatever app is set to open .command
// files.
func window(dir string, env []string, note string, cmd []string, after string) error {
	if Dry {
		log.Println("terminal in", dir, prompt(note, cmd))
		return nil
	}
	p, err := writeScript(script(dir, env, note, cmd, after), ".command")
	if err != nil {
		return err
	}
	return Open(p)
}

// Recycle moves files and folders to the Trash.
func Recycle(paths ...string) error {
	if err := checked(paths); err != nil {
		return err
	}
	for _, p := range paths {
		if _, err := os.Lstat(p); err != nil {
			return errors.New("it is no longer there")
		}
		if trashItem(p) == nil {
			continue
		}
		// The Finder can ask for a password when something belongs to another
		// user of the Mac.
		if err := finderTrash(p); err != nil {
			return err
		}
	}
	return nil
}

func finderTrash(p string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", "on run argv", "-e", `tell application "Finder" to delete (POSIX file (item 1 of argv) as alias)`, "-e", "end run", p)
	out, err := c.CombinedOutput()
	if err == nil {
		return nil
	}
	if strings.Contains(string(out), "-128") {
		return errors.New("cancelled")
	}
	return errors.New("macOS did not let Ximium move it to the Trash")
}
