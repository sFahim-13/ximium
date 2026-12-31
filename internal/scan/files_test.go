//go:build !windows

package scan

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ximium/internal/sys"
)

// What is on a drive that is unplugged is not listed, but not forgotten either.
func TestUnpluggedDrive(t *testing.T) {
	s := machine(t)
	usb := sys.Drive{Root: t.TempDir(), Fixed: true}
	model := filepath.Join(usb.Root, "AI", "travel-7B-Q4_K_M.gguf")
	_ = os.MkdirAll(filepath.Dir(model), 0o755)
	if f, err := os.Create(model); err != nil || f.Truncate(60<<20) != nil || f.Close() != nil {
		t.Fatal("no model", err)
	}
	inside := s.Drives
	search := func(drives ...sys.Drive) (hits, listed int) {
		t.Helper()
		s.Drives = drives
		if err := SaveDrives(s, WalkDrives(context.Background(), s, false, false)); err != nil {
			t.Fatal(err)
		}
		for _, h := range LoadDrives(s).Hits {
			if h.Path == model {
				hits++
			}
		}
		items, _ := scanFiles(context.Background(), s)
		for _, it := range items {
			if it.Path == model {
				listed++
			}
		}
		return
	}
	both := append(slices.Clone(inside), usb)
	if h, l := search(both...); h != 1 || l != 1 {
		t.Fatalf("with the drive: %d found, %d listed", h, l)
	}
	away := usb.Root + "-away"
	if err := os.Rename(usb.Root, away); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if h, l := search(inside...); h != 1 || l != 0 {
			t.Fatalf("without the drive: %d found, %d listed", h, l)
		}
	}
	if err := os.Rename(away, usb.Root); err != nil {
		t.Fatal(err)
	}
	s.Drives = both
	if items, _ := scanFiles(context.Background(), s); !slices.ContainsFunc(items, func(it Item) bool { return it.Path == model }) {
		t.Fatal("not listed when the drive is back")
	}
	if h, l := search(both...); h != 1 || l != 1 {
		t.Fatalf("after the next search: %d found, %d listed", h, l)
	}
}

// The packages of an environment are read again only when one came or went.
func TestEnvironmentNotes(t *testing.T) {
	s := machine(t)
	dir := filepath.Join(s.Drives[0].Root, "Work", "paint", ".venv")
	site := filepath.Join(dir, "Lib", "site-packages")
	put := func(p, text string) {
		t.Helper()
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(dir, "pyvenv.cfg"), "version = 3.12.10\n")
	put(filepath.Join(dir, "Scripts", "python.exe"), "MZ")
	put(filepath.Join(site, "torch-2.9.0.dist-info", "RECORD"), "torch/a.py,sha256=x,1000\ntorch/b.py,sha256=x,24\n")
	if err := SaveDrives(s, WalkDrives(context.Background(), s, false, false)); err != nil {
		t.Fatal(err)
	}
	look := func() (size int64, facts string) {
		t.Helper()
		items, err := scanFiles(context.Background(), s)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			if it.Path == dir {
				for _, f := range it.Facts {
					facts += strings.Join(f[:], " ") + "; "
				}
				return it.Size, facts
			}
		}
		t.Fatal("the environment is not listed")
		return
	}
	if n, f := look(); n != 1024 || !strings.Contains(f, "Packages 1; Includes torch") {
		t.Fatal("first look: ", n, f)
	}
	put(filepath.Join(site, "torch-2.9.0.dist-info", "RECORD"), "torch/a.py,sha256=x,5\n") // its folder stays as it was
	if n, _ := look(); n != 1024 {
		t.Fatal("read again without need: ", n)
	}
	time.Sleep(20 * time.Millisecond)
	put(filepath.Join(site, "numpy-2.4.0.dist-info", "RECORD"), "numpy/a.py,sha256=x,95\n")
	if n, f := look(); n != 100 || !strings.Contains(f, "Packages 2") {
		t.Fatal("after a new package: ", n, f)
	}
}
