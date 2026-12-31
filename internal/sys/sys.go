// Package sys describes the machine Ximium is looking at: well-known folders,
// the current environment, the registry and the drives. Everything that scans
// goes through it, so tests can point the scanner at a made-up machine.
package sys

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// Drive is one mounted volume.
type Drive struct {
	Root  string `json:"root"`
	Label string `json:"label"`
	FS    string `json:"fs"`
	Fixed bool   `json:"fixed"`
	Total uint64 `json:"total"`
	Free  uint64 `json:"free"`
}

// Registry views.
const (
	View64 = 0
	View32 = 1
)

// Registry is the small part of the Windows registry API the scanner needs.
// Hive is "HKLM" or "HKCU".
type Registry interface {
	Keys(hive, path string, view int) []string
	Values(hive, path string, view int) map[string]any
}

// System is the machine being scanned.
type System struct {
	OS             string // windows, linux or darwin: the kind of system looked at
	Windows        bool   // Ximium itself runs on Windows, not only its made-up PC
	Root           string // where the files of a made-up Linux or Mac begin
	Home           string
	Roaming        string // %APPDATA%, ~/.config or ~/Library/Application Support
	Local          string // %LOCALAPPDATA% or ~/.local/share
	ProgramData    string
	ProgramFiles   string
	ProgramFiles86 string
	SystemRoot     string
	DataDir        string // where Ximium keeps its own files
	Reg            Registry
	Drives         []Drive

	mu    sync.RWMutex
	env   map[string]string // name, in capitals on Windows -> value
	apart []string          // see Apart

	pathMu sync.Mutex
	path   []pathDir // what the folders on PATH hold, see pathFiles
	pathAt time.Time

	shell shellEnv
}

type pathDir struct {
	dir   string
	files map[string]bool // lower-case names; nil when the folder cannot be read
}

// DriveList returns the drives as last seen.
func (s *System) DriveList() []Drive {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Drives
}

// On reports whether the system looked at is Windows, linux or darwin.
func (s *System) On(name string) bool { return s.OS == name }

// Unix reports whether it is Linux or a Mac.
func (s *System) Unix() bool { return s.OS != "windows" }

// At is where a path such as /usr/share is on the system looked at.
func (s *System) At(parts ...string) string {
	return filepath.Join(append([]string{"/", s.Root}, parts...)...)
}

// Exe is the file name of a program.
func (s *System) Exe(name string) string {
	if s.Unix() {
		return name
	}
	return name + ".exe"
}

// PyBin is the folder with the programs of a copy of Python or an environment.
func (s *System) PyBin(dir string) string {
	if s.Unix() {
		return filepath.Join(dir, "bin")
	}
	return filepath.Join(dir, "Scripts")
}

// PySite is the folder with the packages of a copy of Python or an environment.
func (s *System) PySite(dir string) string {
	if !s.Unix() {
		return filepath.Join(dir, "Lib", "site-packages")
	}
	all, _ := filepath.Glob(filepath.Join(dir, "lib", "python3*", "site-packages"))
	if len(all) == 0 {
		return filepath.Join(dir, "lib", "python3", "site-packages")
	}
	return all[len(all)-1]
}

// name is how a variable is looked up: Windows does not care about case.
func (s *System) name(k string) string {
	if s.Unix() {
		return k
	}
	return strings.ToUpper(k)
}

// SetEnv replaces the environment snapshot.
func (s *System) SetEnv(m map[string]string) {
	up := make(map[string]string, len(m))
	for k, v := range m {
		up[s.name(k)] = v
	}
	s.mu.Lock()
	s.env = up
	s.mu.Unlock()
	s.pathMu.Lock()
	s.pathAt = time.Time{}
	s.pathMu.Unlock()
}

// Env returns one variable from the current environment snapshot.
func (s *System) Env(k string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.env[s.name(k)]
}

// Environ returns the snapshot as KEY=value pairs with overrides applied.
// An override with an empty value removes the variable.
func (s *System) Environ(over map[string]string) []string {
	s.mu.RLock()
	m := make(map[string]string, len(s.env)+len(over))
	for k, v := range s.env {
		m[k] = v
	}
	s.mu.RUnlock()
	for k, v := range over {
		k = s.name(k)
		if v == "" {
			delete(m, k)
		} else {
			m[k] = v
		}
	}
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// PathDirs returns the entries of PATH, cleaned, without duplicates.
func (s *System) PathDirs() []string {
	seen := map[string]bool{}
	var out []string
	sep := string(os.PathListSeparator)
	if s.Windows {
		sep = ";"
	}
	for _, d := range strings.Split(s.Env("PATH"), sep) {
		d = strings.Trim(strings.TrimSpace(d), `"`)
		if d == "" {
			continue
		}
		d = filepath.Clean(d)
		k := strings.ToLower(d)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, d)
	}
	return out
}

// pathFiles lists the folders on PATH, at most once a second. A scan looks for
// dozens of programs, most of which are not there, and asking Windows for each
// name in each folder takes far longer than reading the folders.
func (s *System) pathFiles() []pathDir {
	s.pathMu.Lock()
	defer s.pathMu.Unlock()
	if s.path != nil && time.Since(s.pathAt) < time.Second {
		return s.path
	}
	dirs := s.PathDirs()
	all := make([]pathDir, len(dirs))
	var wg sync.WaitGroup
	for i, d := range dirs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			all[i].dir = d
			f, err := os.Open(d)
			if err != nil {
				if os.IsNotExist(err) {
					all[i].files = map[string]bool{}
				}
				return
			}
			defer f.Close()
			names, err := f.Readdirnames(-1)
			if err != nil {
				return
			}
			m := make(map[string]bool, len(names))
			for _, n := range names {
				m[strings.ToLower(n)] = true
			}
			all[i].files = m
		}()
	}
	wg.Wait()
	s.path, s.pathAt = all, time.Now()
	return all
}

// Which finds a program on PATH. A name that already ends in .exe, .cmd or
// .bat is looked up as is; otherwise the usual extensions are tried in order.
func (s *System) Which(names ...string) string {
	dirs := s.pathFiles()
	for _, n := range names {
		for _, d := range dirs {
			for _, f := range s.candidates(n) {
				if d.files != nil && !d.files[strings.ToLower(f)] {
					continue
				}
				p := filepath.Join(d.dir, f)
				st, err := os.Stat(p)
				if err != nil || st.IsDir() || s.Unix() && st.Mode()&0o111 == 0 {
					continue
				}
				// The Store puts zero-byte stand-ins on PATH that open the
				// Store instead of running the tool.
				if st.Size() == 0 && IsStoreStub(p) {
					continue
				}
				return p
			}
		}
	}
	return ""
}

func (s *System) candidates(n string) []string {
	if s.Unix() {
		return []string{n}
	}
	switch strings.ToLower(filepath.Ext(n)) {
	case ".exe", ".cmd", ".bat":
		return []string{n}
	}
	if s.Windows {
		return []string{n + ".exe", n + ".cmd", n + ".bat"}
	}
	return []string{n + ".exe", n}
}

// ExpandVars replaces %NAME% using lookup, leaving unknown names alone.
func ExpandVars(v string, lookup func(string) (string, bool)) string {
	var b strings.Builder
	for {
		i := strings.IndexByte(v, '%')
		if i < 0 {
			break
		}
		j := strings.IndexByte(v[i+1:], '%')
		if j < 0 {
			break
		}
		name := v[i+1 : i+1+j]
		b.WriteString(v[:i])
		if r, ok := lookup(strings.ToUpper(name)); ok && name != "" {
			b.WriteString(r)
			v = v[i+j+2:]
		} else {
			b.WriteByte('%')
			v = v[i+1:]
		}
	}
	b.WriteString(v)
	return b.String()
}

// IsStoreStub reports whether a path is a Microsoft Store app-execution alias.
func IsStoreStub(p string) bool {
	return strings.Contains(strings.ToLower(filepath.ToSlash(p)), "/microsoft/windowsapps/")
}

// Exists reports whether a file or folder is there.
func Exists(p string) bool {
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

// IsDir reports whether p is a folder.
func IsDir(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// FirstDir returns the first folder that exists.
func FirstDir(ps ...string) string {
	for _, p := range ps {
		if IsDir(p) {
			return p
		}
	}
	return ""
}

// Str reads a string value from a registry value map.
func Str(m map[string]any, k string) string {
	if v, ok := m[strings.ToLower(k)]; ok {
		if s, ok := v.(string); ok {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// Num reads a number value from a registry value map.
func Num(m map[string]any, k string) uint64 {
	switch v := m[strings.ToLower(k)].(type) {
	case uint64:
		return v
	case int:
		return uint64(v)
	case float64:
		return uint64(v)
	}
	return 0
}

// SamePath compares two paths the way the file system does.
func SamePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// Under reports whether p is dir or inside it, ignoring case.
func Under(p, dir string) bool {
	if p == "" || dir == "" {
		return false
	}
	p = strings.ToLower(filepath.Clean(p))
	dir = strings.ToLower(filepath.Clean(dir))
	if p == dir {
		return true
	}
	if !strings.HasSuffix(dir, string(filepath.Separator)) {
		dir += string(filepath.Separator)
	}
	return strings.HasPrefix(p, dir)
}
