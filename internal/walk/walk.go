// Package walk goes through whole drives looking for the few files Ximium cares
// about. It needs no special rights: many folders are read at once and the
// ones that cannot hold anything of interest are never opened.
package walk

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// Hit is a file of interest.
type Hit struct {
	Path string `json:"p"`
	Size int64  `json:"s"`
	When int64  `json:"t"`
}

// Smallest sizes worth listing: test fixtures and tiny networks inside
// libraries use the same extensions as real models.
const (
	minWeights = 40 << 20
	minGGUF    = 1 << 20
)

// Wanted decides by name and size alone.
func Wanted(name []byte, size int64) bool {
	dot := -1
	for i := len(name) - 1; i >= 0; i-- {
		if name[i] == '.' {
			dot = i
			break
		}
	}
	if dot < 0 {
		return false
	}
	switch string(lower(name[dot:])) {
	case ".gguf", ".ggml":
		return size >= minGGUF
	case ".safetensors":
		return size >= 8<<20
	case ".ckpt", ".pt", ".pth", ".onnx":
		return size >= minWeights
	case ".cfg":
		return strings.EqualFold(string(name), "pyvenv.cfg")
	case ".py":
		return string(name) == "comfyui_version.py"
	}
	return false
}

func lower(b []byte) []byte {
	if len(b) > 12 {
		return nil
	}
	var a [12]byte
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			c += 32
		}
		a[i] = c
	}
	return a[:len(b)]
}

// skipAnywhere are folder names that never hold anything worth listing:
// Windows itself, version control, caches, what package managers and browsers
// unpack by the ten thousand, and what a Mac keeps for itself.
var skipAnywhere = set(`$recycle.bin|system volume information|$winreagent|$windows.~bt|$windows.~ws|windowsapps|winsxs|recovery|package cache|
	windows kits|microsoft visual studio|reference assemblies|inetcache|steamapps|
	.git|.svn|.hg|node_modules|bower_components|site-packages|__pycache__|.tox|.mypy_cache|.pytest_cache|.ruff_cache|.ipynb_checkpoints|
	.gradle|.m2|.ivy2|.konan|.nuget|.cargo|.rustup|.bun|.npm|npm-cache|_cacache|.pnpm-store|.yarn|.pub-cache|.next|.nuxt|.turbo|.parcel-cache|.angular|.terraform|
	cache_data|code cache|gpucache|shadercache|cachestorage|indexeddb|service worker|blob_storage|
	.linuxbrew|.trash|.trashes|.spotlight-v100|.fseventsd|.documentrevisions-v100|mobilesync|clouddocs|callhistorydb|callhistorytransactions|addressbook|fileprovider`)

// skipInside are names that only say something together with the folder above.
var skipInside = set(`android/sdk|uv/cache|pip/cache|go/pkg|microsoft/windows|microsoft/edge|google/chrome|mozilla/firefox|bravesoftware/brave-browser|
	share/trash|share/flatpak|share/containers|share/docker|drive_c/windows|.cache/mozilla|.config/google-chrome|.config/chromium`)

// skipEndings are folders that a Mac shows as one file. Opening the first ones
// makes it ask whether Ximium may see the photos or the music.
var skipEndings = []string{".photoslibrary", ".musiclibrary", ".tvlibrary", ".imovielibrary", ".fcpbundle", ".framework"}

func set(names string) map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Split(names, "|") {
		m[strings.TrimSpace(n)] = true
	}
	return m
}

// Skip reports whether a folder should not be entered. parent is the name of
// the one above it, or "" for folders at the top of a drive.
func Skip(parent, name string) bool {
	n, up := strings.ToLower(name), strings.ToLower(parent)
	switch {
	case skipAnywhere[n] || skipInside[up+"/"+n]:
		return true
	case up == "":
		return n == "windows" || n == "windows.old" || n == "perflogs" || n == "msocache"
	case strings.HasPrefix(n, "com.apple."), strings.HasPrefix(n, ".trash-"):
		return true
	case n == "extensions":
		return up[0] == '.' // .vscode and its relatives
	case n == "pkgs":
		return strings.Contains(up, "conda") || strings.Contains(up, "mamba") || strings.Contains(up, "miniforge")
	}
	for _, e := range skipEndings {
		if strings.HasSuffix(n, e) {
			return true
		}
	}
	return false
}

// SkipPath applies the same rules to a path from the file table. rel is
// relative to the drive.
func SkipPath(rel string) bool {
	parts := strings.FieldsFunc(rel, func(r rune) bool { return r == '\\' || r == '/' })
	up := ""
	for _, p := range parts[:max(0, len(parts)-1)] {
		if Skip(up, p) {
			return true
		}
		up = p
	}
	return false
}

// Stats counts what a walk saw.
type Stats struct {
	Files, Dirs atomic.Int64
}

// Walk looks through the roots. exclude names folders other sources cover. An
// idle walk takes several times as long but only uses what others leave.
func Walk(ctx context.Context, roots, exclude []string, idle bool, st *Stats) []Hit {
	ex := map[string]bool{}
	for _, e := range exclude {
		ex[strings.ToLower(filepath.Clean(e))] = true
	}
	type dir struct{ path, name string } // the name is empty for a root
	var (
		mu    sync.Mutex
		cond  = sync.NewCond(&mu)
		stack []dir
		busy  int
		hits  []Hit
	)
	for _, r := range roots {
		stack = append(stack, dir{r, ""})
	}
	stop := context.AfterFunc(ctx, func() {
		mu.Lock()
		stack = nil
		mu.Unlock()
		cond.Broadcast()
	})
	defer stop()
	work := func() {
		var found []Hit
		var next []dir
		for {
			mu.Lock()
			busy--
			hits = append(hits, found...)
			if ctx.Err() == nil {
				stack = append(stack, next...)
			}
			if len(next) > 1 || busy == 0 {
				cond.Broadcast()
			} else if len(next) == 1 {
				cond.Signal()
			}
			for len(stack) == 0 && busy > 0 {
				cond.Wait()
			}
			if len(stack) == 0 {
				mu.Unlock()
				cond.Broadcast()
				return
			}
			d := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			busy++
			mu.Unlock()

			found, next = found[:0], next[:0]
			f, err := os.Open(d.path)
			if err != nil {
				continue
			}
			ents, _ := f.ReadDir(-1)
			f.Close()
			st.Dirs.Add(1)
			st.Files.Add(int64(len(ents)))
			if strings.HasSuffix(d.name, ".app") && slices.ContainsFunc(ents, func(e fs.DirEntry) bool { return e.Name() == "Contents" }) {
				continue // a program on a Mac
			}
			venv := false
			for _, e := range ents {
				name := e.Name()
				if e.IsDir() {
					if Skip(d.name, name) {
						continue
					}
					p := filepath.Join(d.path, name)
					if len(ex) > 0 && ex[strings.ToLower(p)] {
						continue
					}
					next = append(next, dir{p, name})
					continue
				}
				if e.Type()&fs.ModeType != 0 || !Wanted([]byte(name), 1<<62) {
					continue
				}
				fi, err := e.Info()
				if err != nil || !Wanted([]byte(name), fi.Size()) {
					continue
				}
				if name == "pyvenv.cfg" {
					venv = true
				}
				found = append(found, Hit{filepath.Join(d.path, name), fi.Size(), fi.ModTime().Unix()})
			}
			if venv {
				next = next[:0] // an environment is one thing; its insides are not
			}
		}
	}
	n := min(max(4, runtime.NumCPU()), 16)
	if idle {
		n = 2
	}
	busy = n
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() { defer wg.Done(); Quietly(idle); work() }()
	}
	wg.Wait()
	return hits
}
