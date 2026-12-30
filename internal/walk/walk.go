// Package walk goes through whole drives looking for the few files Yapp cares
// about. It needs no special rights: many folders are read at once and the
// ones that cannot hold anything of interest are never opened.
package walk

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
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

// skipAnywhere are folder names that never hold anything worth listing.
var skipAnywhere = map[string]bool{
	"node_modules": true, ".git": true, "__pycache__": true, "site-packages": true, "$recycle.bin": true,
	"system volume information": true, "$winreagent": true, "$windows.~bt": true, "$windows.~ws": true,
	"windowsapps": true, "winsxs": true, ".svn": true, ".hg": true, ".tox": true, ".mypy_cache": true, ".pytest_cache": true,
	".gradle": true, "package cache": true, "recovery": true, ".cargo": true, ".rustup": true,
}

// Skip reports whether a folder should not be entered. depth is 0 for folders
// at the top of a drive.
func Skip(name string, depth int) bool {
	n := strings.ToLower(name)
	return skipAnywhere[n] || depth == 0 && (n == "windows" || n == "windows.old" || n == "perflogs" || n == "msocache")
}

// SkipPath applies the same rules to a path from the file table. rel is
// relative to the drive.
func SkipPath(rel string) bool {
	parts := strings.FieldsFunc(rel, func(r rune) bool { return r == '\\' || r == '/' })
	for i := 0; i < len(parts)-1; i++ {
		if Skip(parts[i], i) {
			return true
		}
	}
	return false
}

// Stats counts what a walk saw.
type Stats struct {
	Files, Dirs atomic.Int64
}

// Walk looks through the roots. exclude names folders other sources cover.
func Walk(ctx context.Context, roots, exclude []string, st *Stats) []Hit {
	ex := map[string]bool{}
	for _, e := range exclude {
		ex[strings.ToLower(filepath.Clean(e))] = true
	}
	type dir struct {
		path  string
		depth int
	}
	var (
		mu    sync.Mutex
		cond  = sync.NewCond(&mu)
		stack []dir
		busy  int
		hits  []Hit
	)
	for _, r := range roots {
		stack = append(stack, dir{r, 0})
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
			venv := false
			for _, e := range ents {
				name := e.Name()
				if e.IsDir() {
					if Skip(name, d.depth) {
						continue
					}
					p := filepath.Join(d.path, name)
					if len(ex) > 0 && ex[strings.ToLower(p)] {
						continue
					}
					next = append(next, dir{p, d.depth + 1})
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
	busy = n
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() { defer wg.Done(); quietly(); work() }()
	}
	wg.Wait()
	return hits
}
