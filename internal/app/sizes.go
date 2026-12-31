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

	"ximium/internal/proc"
	"ximium/internal/scan"
	"ximium/internal/sys"
	"ximium/internal/walk"
)

// Folder sizes and some version numbers take a while to work out, so they are
// filled in after the list is on screen and remembered until they change.
type sizeEntry struct {
	Stamp   int64  `json:"t"`
	Size    int64  `json:"s,omitempty"`
	Version string `json:"v,omitempty"`
	Asked   int    `json:"a,omitempty"` // the program was asked for its version, in this way
}

// asking goes up when answers are understood differently from before.
const asking = 2

func (a *App) loadSizes() {
	if b, err := os.ReadFile(a.file("sizes.json")); err == nil {
		_ = json.Unmarshal(b, &a.sizes)
	}
	for id, e := range a.sizes {
		if e.Version != "" && e.Asked != asking {
			delete(a.sizes, id)
		}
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
	case "npm", "pnpm", "bun", "yarn", "volta", "extension", "scoop", "folder", "nvm", "fnm", "rustup", "uv", "pyenv", "store", "choco", "ximium", "brew", "flatpak", "mise", "asdf":
		return it.Size == 0 && it.Path != ""
	case "app", "appstore", "cask":
		return it.Size == 0 && (it.X["app"] != "" || it.Source == "cask" || a.ownFolder(it.Path) && sys.IsDir(it.Path))
	case "windows":
		if it.Size != 0 || it.Path == "" {
			return false
		}
		return a.ownFolder(it.Path)
	}
	return false
}

// ownFolder reports whether a folder can be taken for a program's own: not the
// top of a drive, nor a place where many things live side by side.
func (a *App) ownFolder(p string) bool {
	if a.Sys.Unix() {
		return a.safeToDelete(p) && !sys.SamePath(filepath.Dir(p), a.Sys.Home)
	}
	if len(filepath.Clean(p)) < 4 || filepath.Dir(p) == p || sys.Under(p, a.Sys.SystemRoot) || sys.Under(a.Sys.Home, p) || sys.Under(a.Sys.ProgramData, p) {
		return false
	}
	for _, d := range []string{a.Sys.ProgramFiles, a.Sys.ProgramFiles86, a.Sys.ProgramData, a.Sys.Local, a.Sys.Roaming, filepath.Join(a.Sys.Local, "Programs"),
		filepath.Join(a.Sys.ProgramFiles, "Common Files"), filepath.Join(a.Sys.ProgramFiles86, "Common Files"), filepath.Join(a.Sys.Home, "Desktop"), filepath.Join(a.Sys.Home, "Documents"), filepath.Join(a.Sys.Home, "Downloads")} {
		if sys.SamePath(p, d) {
			return false
		}
	}
	return true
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
		a.findCopies(ctx)
		n := 0
		items := a.Eng.Items()
		for i := range items {
			it := &items[i]
			if ctx.Err() != nil {
				return
			}
			if !a.sizeable(it) {
				continue
			}
			at := stamp(it.Path)
			a.sizeMu.Lock()
			e, ok := a.sizes[it.ID]
			a.sizeMu.Unlock()
			if at == 0 || ok && e.Stamp == at || it.Source == "windows" && crowded(items, i) {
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

// crowded reports whether other programs live in the folder of one, so that
// its size would say nothing about this one.
func crowded(items []scan.Item, i int) bool {
	for j := range items {
		if j != i && items[j].Source == "windows" && sys.Under(items[j].Path, items[i].Path) {
			return true
		}
	}
	return false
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

// quietly runs fn after everything else on the PC and waits for it.
func quietly[T any](fn func() T) T {
	out := make(chan T)
	go func() {
		walk.Quietly(false)
		out <- fn()
	}()
	return <-out
}

func folderSize(ctx context.Context, dir string) int64 {
	return quietly(func() int64 { return addUp(ctx, dir) })
}

func addUp(ctx context.Context, dir string) (sum int64) {
	n := 0
	_ = filepath.WalkDir(sys.Real(dir), func(_ string, d fs.DirEntry, err error) error {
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

// probeVersions asks a few well-known tools for their version when their file
// does not carry one. Each copy is asked once, whatever it answers.
func (a *App) probeVersions(ctx context.Context) {
	n := 0
	for _, it := range a.Eng.Items() {
		exe := it.X["exe"]
		if it.Version != "" || it.X["probe"] == "" || exe == "" || ctx.Err() != nil {
			continue
		}
		at := stamp(exe)
		a.sizeMu.Lock()
		e, ok := a.sizes[it.ID]
		a.sizeMu.Unlock()
		if ok && e.Stamp == at && e.Asked == asking || scan.PyLauncher(exe) {
			continue
		}
		v := a.askVersion(ctx, exe, it.X["probe"])
		if ctx.Err() == nil {
			a.setSize(it.ID, sizeEntry{Stamp: at, Size: it.Size, Version: v, Asked: asking})
			n++
		}
	}
	if n > 0 {
		a.saveSizes()
	}
}

// askVersion runs a program with --version or the like: out of sight, after
// everything else on the PC, and with no graphics card to be found.
func (a *App) askVersion(ctx context.Context, exe, arg string) (v string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	first := true
	_ = proc.Run(ctx, proc.Job{Exe: exe, Args: strings.Fields(arg), Env: a.Sys.Environ(gpuOff), Dir: a.Sys.Home, Low: true, Line: func(s string, _ bool) {
		if a.Sys.Unix() && strings.HasPrefix(s, "Warning: ") {
			return // Ollama says first that it could not reach its server
		}
		if first { // later lines name compilers and libraries
			first, v = false, versionIn(s)
		}
	}})
	return v
}

var (
	reVersion   = regexp.MustCompile(`\d+\.\d+(\.\d+)*([-+.][0-9A-Za-z.]+)?`)
	reAfterWord = regexp.MustCompile(`(?i)\bversion[ :]+"?v?([^\s",]+)`)
	reBuildDate = regexp.MustCompile(`^(\d{4}-\d\d-\d\d|N-\d+)\b`) // FFmpeg between releases
)

// versionIn finds the version in the line a program answers with.
func versionIn(line string) string {
	text := line
	if m := reAfterWord.FindStringSubmatch(line); m != nil {
		text = m[1]
		if d := reBuildDate.FindString(text); d != "" {
			return d
		}
	}
	v := reVersion.FindString(text)
	if v == "" && text != line && strings.Trim(text, "0123456789") == "" {
		v = text // Java says just 25
	}
	for _, build := range []string{".windows.", "-essentials", "-full"} { // Git, FFmpeg
		v, _, _ = strings.Cut(v, build)
	}
	return v
}
