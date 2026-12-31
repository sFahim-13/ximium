package app

import (
	"os"
	"path/filepath"
	"time"

	"ximium/internal/scan"
)

// Adopt takes over the settings and lists from the folder the app used while
// it had another name. Once there is a list under the new name it does nothing.
func Adopt(dir, old string) {
	has := func(d string) bool {
		_, err := os.Stat(filepath.Join(d, "list.json"))
		return err == nil
	}
	if has(dir) || !has(old) {
		return
	}
	// The browser part of a window that was open until just now lets go of its
	// files a moment later.
	if _, err := os.Stat(dir); err != nil {
		for range 20 {
			if os.Rename(old, dir) == nil {
				return
			}
			time.Sleep(adoptPause)
		}
	}
	// Something in there stays in use, such as the log of a service that keeps
	// running. The settings and lists can still be copied.
	files, _ := filepath.Glob(filepath.Join(old, "*.json"))
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil {
			_ = scan.WriteFile(filepath.Join(dir, filepath.Base(f)), b)
		}
	}
}

var adoptPause = 150 * time.Millisecond
