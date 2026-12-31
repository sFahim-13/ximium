package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAdopt(t *testing.T) {
	adoptPause = time.Millisecond
	put := func(p, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(p ...string) string {
		b, _ := os.ReadFile(filepath.Join(p...))
		return string(b)
	}
	there := func(p string) bool { _, err := os.Stat(p); return err == nil }

	t.Run("moves the folder", func(t *testing.T) {
		dir := t.TempDir()
		now, old := filepath.Join(dir, "New"), filepath.Join(dir, "Old")
		put(filepath.Join(old, "list.json"), "list")
		put(filepath.Join(old, "settings.json"), "mine")
		put(filepath.Join(old, "WebView", "x"), "cache")
		Adopt(now, old)
		if read(now, "settings.json") != "mine" || read(now, "WebView", "x") != "cache" || there(old) {
			t.Fatal("the folder was not moved as it is")
		}
		put(filepath.Join(old, "list.json"), "older")
		Adopt(now, old)
		if read(now, "list.json") != "list" {
			t.Fatal("a list under the new name was replaced")
		}
	})
	t.Run("copies when it cannot move", func(t *testing.T) {
		dir := t.TempDir()
		now, old := filepath.Join(dir, "New"), filepath.Join(dir, "Old")
		put(filepath.Join(old, "list.json"), "list")
		put(filepath.Join(old, "started.json"), "services")
		put(filepath.Join(old, "logs", "n8n.log"), "log")
		put(filepath.Join(now, "logs", "selftest.log"), "") // so there is nowhere to move to
		Adopt(now, old)
		if read(now, "list.json") != "list" || read(now, "started.json") != "services" || !there(filepath.Join(old, "logs", "n8n.log")) {
			t.Fatal("settings and lists were not copied")
		}
	})
	t.Run("leaves folders of others alone", func(t *testing.T) {
		dir := t.TempDir()
		now, old := filepath.Join(dir, "New"), filepath.Join(dir, "Old")
		put(filepath.Join(old, "settings.json"), "of another program")
		Adopt(now, old)
		if there(now) || !there(old) {
			t.Fatal("took a folder that is not ours")
		}
	})
}
