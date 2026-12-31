//go:build !windows

package main

import (
	"os"
	"path/filepath"

	"ximium/internal/docker"
	"ximium/internal/shell"
	"ximium/internal/sys"
)

func systemCommand(name string, _ []string) (code int, ok bool) {
	if name == "--env" { // the person's shell runs this, see sys.RefreshEnv
		sys.PrintEnv()
		return 0, true
	}
	return 0, false
}

// look lets Ximium see what belongs to this computer rather than to a test.
func look() {
	home, _ := os.UserHomeDir()
	docker.Sockets = docker.UsualSockets(home)
	shell.Scripts = filepath.Join(sys.Current().DataDir, "windows")
}
