//go:build !windows

package shell

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"strings"
)

// During development these only say what they would do.

var ErrDeclined = errors.New("the Windows permission prompt was declined")

func Open(target string) error { log.Println("open", target); return nil }

func Reveal(path string) error {
	if _, err := os.Stat(path); err != nil {
		return errors.New("it is no longer there")
	}
	log.Println("reveal", path)
	return nil
}

func Launch(exe string, _ []string) error { log.Println("launch", exe); return nil }

func Terminal(dir string, _ []string, note string, cmd []string) error {
	log.Println("terminal in", dir, prompt(note, cmd))
	return nil
}

func Run(ctx context.Context, exe, args string, _, _ bool) (uint32, error) {
	err := exec.CommandContext(ctx, "/bin/sh", "-c", strings.TrimSpace(`"`+exe+`" `+args)).Run()
	return 0, err
}

func Recycle(paths ...string) error {
	for _, p := range paths {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	return nil
}

func Icon(string, int, int) ([]byte, error) { return nil, errors.New("no icons here") }

func IsAdmin() bool { return false }
