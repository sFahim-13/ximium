package app

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"yapp/internal/proc"
	"yapp/internal/scan"
	"yapp/internal/sys"
)

// Folder sizes and some version numbers take a while to work out, so they are
// filled in after the list is on screen and remembered until they change.
type sizeEntry struct {
	Stamp   int64  `json:"t"`
	Size    int64  `json:"s,omitempty"`
	Version string `json:"v,omitempty"`
}

func (a *App) loadSizes() {
	if b, err := os.ReadFile(a.file("sizes.json")); err == nil {
		_ = json.Unmarshal(b, &a.sizes)
	}
	if a.sizes == nil {
		a.sizes = map[string]sizeEntry{}
	}
}

func (a *App) saveSizes() {
	a.sizeMu.Lock()
	b, err := json.Marshal(a.sizes)
	a.sizeMu.Unlock()
	if err == nil {
		_ = scan.WriteFile(a.file("sizes.json"), b)
	}
}

func stamp(p string) int64 {
	st, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return st.ModTime().UnixMilli()
}

// sizeable reports whether an item's size is that of its own folder.
func (a *App) sizeable(it *scan.Item) bool {
	switch it.Source {
	case "npm", "pnpm", "bun", "yarn", "volta", "extension", "scoop", "folder", "nvm", "fnm", "rustup", "uv", "pyenv", "store", "choco":
		return it.Size == 0 && it.Path != ""
	case "windows":
		if it.Size != 0 || it.Path == "" {
			return false
		}
		for _, d := range []string{a.Sys.ProgramFiles, a.Sys.ProgramFiles86, filepath.Join(a.Sys.Local, "Programs"), a.Sys.Local} {
			if sys.Under(it.Path, d) && !sys.SamePath(it.Path, d) {
				return true
			}
		}
	}
	return false
}

// fillSizes puts remembered sizes and versions into fresh results.
func (a *App) fillSizes(items []scan.Item) {
	a.sizeMu.Lock()
	defer a.sizeMu.Unlock()
	for i := range items {
		it := &items[i]
		e, ok := a.sizes[it.ID]
		if !ok {
			continue
		}
		p := it.Path
		if it.X["exe"] != "" && it.X["probe"] != "" {
			p = it.X["exe"]
		}
		if e.Stamp != stamp(p) {
			continue
		}
		if it.Size == 0 {
			it.Size = e.Size
		}
		if it.Version == "" {
			it.Version = e.Version
		}
	}
}

// sizeLoop measures folders one at a time, slowly enough not to be noticed.
func (a *App) sizeLoop(ctx context.Context) {
	for {
		n := 0
		for _, it := range a.Eng.Items() {
			if ctx.Err() != nil {
				return
			}
			if !a.sizeable(&it) {
				continue
			}
			at := stamp(it.Path)
			a.sizeMu.Lock()
			e, ok := a.sizes[it.ID]
			a.sizeMu.Unlock()
			if at == 0 || ok && e.Stamp == at {
				continue
			}
			size := folderSize(ctx, it.Path)
			if ctx.Err() != nil {
				return
			}
			n++
			a.setSize(it.ID, sizeEntry{Stamp: at, Size: size})
		}
		if n > 0 {
			a.saveSizes()
			a.saveSoon()
		}
		select {
		case <-ctx.Done():
			return
		case <-a.sizeKick:
		}
		time.Sleep(300 * time.Millisecond) // several sources finish together
	}
}

func (a *App) setSize(id string, e sizeEntry) {
	a.sizeMu.Lock()
	a.sizes[id] = e
	a.sizeMu.Unlock()
	if e.Size > 0 {
		a.Eng.SetSize(id, e.Size)
	}
	if e.Version != "" {
		a.Eng.SetVersion(id, e.Version)
	}
	a.Emit("patch", map[string]any{"id": id, "size": e.Size, "version": e.Version})
}

func folderSize(ctx context.Context, dir string) (sum int64) {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	n := 0
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || d.IsDir() {
			return nil
		}
		if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
			sum += fi.Size()
		}
		if n++; n%2000 == 0 {
			time.Sleep(5 * time.Millisecond)
		}
		return nil
	})
	return
}

var reVersion = regexp.MustCompile(`\d+\.\d+(\.\d+)*([-+.][0-9A-Za-z.]+)?`)

// probeVersions asks a few well-known tools for their version when their file
// does not carry one.
func (a *App) probeVersions(ctx context.Context) {
	for _, it := range a.Eng.Items() {
		if it.Version != "" || it.X["probe"] == "" || it.X["exe"] == "" || ctx.Err() != nil {
			continue
		}
		v := a.askVersion(ctx, it.X["exe"], it.X["probe"])
		if v != "" {
			a.setSize(it.ID, sizeEntry{Stamp: stamp(it.X["exe"]), Size: it.Size, Version: v})
		}
	}
	a.saveSizes()
}

func (a *App) askVersion(ctx context.Context, exe, arg string) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	v := ""
	_ = proc.Run(ctx, proc.Job{Exe: exe, Args: strings.Fields(arg), Env: a.Sys.Environ(nil), Dir: a.Sys.Home, Line: func(s string, _ bool) {
		if v == "" {
			v = reVersion.FindString(s)
		}
	}})
	return v
}
