package shell

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestIcon(t *testing.T) {
	win := os.Getenv("SystemRoot")
	for _, x := range []struct {
		path  string
		index int
	}{{filepath.Join(win, "System32", "notepad.exe"), 0}, {filepath.Join(win, "System32", "shell32.dll"), 3}, {filepath.Join(win, "System32", "shell32.dll"), -4}} {
		b, err := Icon(x.path, x.index, 48)
		if err != nil {
			t.Errorf("%v: %v", x, err)
			continue
		}
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil || img.Bounds().Dx() != 48 || img.Bounds().Dy() != 48 {
			t.Errorf("%v: %v %v", x, err, img.Bounds())
			continue
		}
		seen := map[any]bool{}
		clear := 0
		for y := range 48 {
			for x := range 48 {
				c := img.At(x, y)
				seen[c] = true
				if _, _, _, a := c.RGBA(); a == 0 {
					clear++
				}
			}
		}
		if len(seen) < 8 || clear == 0 || clear == 48*48 {
			t.Errorf("%v: %d colours, %d clear dots", x, len(seen), clear)
		}
	}
	if _, err := Icon(`C:\nothing.exe`, 0, 48); err == nil {
		t.Error("an icon out of nothing")
	}
}

func TestRecycle(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a b.txt"), filepath.Join(dir, "folder")
	_ = os.WriteFile(a, []byte("x"), 0o600)
	_ = os.MkdirAll(filepath.Join(b, "in"), 0o700)
	if err := Recycle(a, b); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{a, b} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s is still there", p)
		}
	}
	if Recycle("relative") == nil {
		t.Error("took a relative path")
	}
}

func TestRun(t *testing.T) {
	code, err := Run(context.Background(), filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"), "/c exit 7", false, true)
	if err != nil || code != 7 {
		t.Errorf("%d %v", code, err)
	}
}
