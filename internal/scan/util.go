package scan

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"ximium/internal/catalog"
	"ximium/internal/sys"
)

// each runs fn for 0..n-1 on a few goroutines.
func each(n int, fn func(i int)) {
	workers := min(n, max(4, runtime.NumCPU()*2), 24)
	if workers < 1 {
		return
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	next := 0
	var failed any
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					mu.Lock()
					failed = r
					mu.Unlock()
				}
			}()
			for {
				mu.Lock()
				i := next
				next++
				mu.Unlock()
				if i >= n {
					return
				}
				fn(i)
			}
		}()
	}
	wg.Wait()
	if failed != nil {
		panic(failed)
	}
}

// gather runs fn for every input in parallel and keeps the items it returns.
func gather[T any](in []T, fn func(T) []Item) []Item {
	parts := make([][]Item, len(in))
	each(len(in), func(i int) { parts[i] = fn(in[i]) })
	var out []Item
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// readSmall reads a file unless it is suspiciously large.
func readSmall(path string, limit int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil
	}
	return b
}

func readJSON(path string, v any) bool {
	b := readSmall(path, 16<<20)
	if b == nil {
		return false
	}
	b = []byte(strings.TrimPrefix(string(b), "\ufeff"))
	return json.Unmarshal(b, v) == nil
}

func short(s string) string {
	h := sha256.Sum256([]byte(strings.ToLower(s)))
	return hex.EncodeToString(h[:4])
}

func modMilli(path string) int64 {
	if st, err := os.Stat(path); err == nil {
		return st.ModTime().UnixMilli()
	}
	return 0
}

func modTime(path string) int64 {
	if st, err := os.Stat(path); err == nil {
		if t := st.ModTime().Unix(); t > 946684800 { // archives without dates end up in 1980
			return t
		}
	}
	return 0
}

// subdirs lists folder names, following links and junctions.
func subdirs(dir string) []string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() || e.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 && sys.IsDir(filepath.Join(dir, e.Name())) {
			out = append(out, e.Name())
		}
	}
	return out
}

// FilesIn calls fn for every file below dir, also when dir itself is a link:
// people move their models to another drive and leave one behind. It is the
// separator at the end that makes the system follow that link.
func FilesIn(dir string, fn func(p string, d fs.DirEntry)) {
	_ = filepath.WalkDir(dir+string(filepath.Separator), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			fn(p, d)
		}
		return nil
	})
}

// uniqueDirs drops folders that do not exist or lead to the same place.
func uniqueDirs(dirs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, d := range dirs {
		if d == "" {
			continue
		}
		if !sys.IsDir(d) {
			continue
		}
		k := strings.ToLower(filepath.Clean(sys.Real(d)))
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, d)
	}
	return out
}

func glob(parts ...string) []string {
	m, _ := filepath.Glob(filepath.Join(parts...))
	return m
}

// headers reads "Key: value" lines up to the first blank line.
func headers(path string, fn func(k, v string)) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	r := bufio.NewScanner(io.LimitReader(f, 64<<10))
	r.Buffer(make([]byte, 4096), 64<<10)
	for r.Scan() {
		line := r.Text()
		if strings.TrimSpace(line) == "" {
			return
		}
		if line[0] == ' ' || line[0] == '\t' {
			continue
		}
		if k, v, ok := strings.Cut(line, ":"); ok {
			fn(strings.TrimSpace(k), strings.TrimSpace(v))
		}
	}
}

// oneLine tidies a description for a table row.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 240 {
		cut := 240
		for cut > 0 && s[cut]&0xc0 == 0x80 {
			cut--
		}
		s = strings.TrimSpace(s[:cut]) + "…"
	}
	return s
}

// capital starts a description the way the others start, unless it begins with
// a name such as "iPhone" or "x265".
func capital(s string) string {
	word, _, _ := strings.Cut(s, " ")
	for _, c := range word {
		if (c < 'a' || c > 'z') && c != '-' && c != ',' {
			return s
		}
	}
	return strings.ToUpper(s[:min(1, len(s))]) + s[min(1, len(s)):]
}

func webURL(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "git+")
	if strings.HasPrefix(s, "git://") {
		s = "https://" + s[6:]
	}
	if strings.HasPrefix(s, "github:") {
		s = "https://github.com/" + s[7:]
	}
	s = strings.TrimSuffix(s, ".git")
	if strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://") {
		return s
	}
	return ""
}

// use marks an item as a known tool from the catalogue.
func (it *Item) use(t *catalog.Tool) {
	if t == nil {
		return
	}
	it.Tool, it.Kind, it.Brand = t.ID, t.Kind, t.Brand
	it.Tags = strings.TrimSpace(it.Tags + " " + t.Words + " " + t.Name)
	if it.Blurb == "" || it.Source != "extension" {
		it.Blurb = t.Blurb // clearer than what most packages say about themselves
	}
	if it.Web == "" {
		it.Web = t.Home
	}
}
