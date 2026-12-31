//go:build !windows

package sys

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// fakeReg is a registry read from a JSON file, for development and tests.
// Keys look like `HKLM\Software\Foo` or `HKLM32\Software\Foo`.
type fakeReg struct {
	root string
	mu   sync.Mutex
	at   time.Time
	keys map[string]map[string]any
}

// load reads the file again when it has changed.
func (f *fakeReg) load() map[string]map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	file := filepath.Join(f.root, "registry.json")
	st, err := os.Stat(file)
	if err != nil || st.ModTime().Equal(f.at) {
		return f.keys
	}
	b, _ := os.ReadFile(file)
	keys := map[string]map[string]any{}
	if json.Unmarshal(b, &keys) != nil {
		return f.keys
	}
	for _, vals := range keys {
		for n, x := range vals {
			if s, ok := x.(string); ok {
				vals[n] = strings.ReplaceAll(s, "{root}", f.root)
			}
		}
	}
	f.keys, f.at = keys, st.ModTime()
	return keys
}

func fakeKey(h, path string, v int) string {
	if v == View32 && h == "HKLM" {
		h = "HKLM32"
	}
	return strings.ToLower(h + `\` + path)
}

func (f *fakeReg) Keys(h, path string, v int) []string {
	pre := fakeKey(h, path, v) + `\`
	seen := map[string]bool{}
	var out []string
	for k := range f.load() {
		if !strings.HasPrefix(strings.ToLower(k), pre) {
			continue
		}
		rest := k[len(pre):]
		if i := strings.IndexByte(rest, '\\'); i >= 0 {
			rest = rest[:i]
		}
		if !seen[rest] {
			seen[rest] = true
			out = append(out, rest)
		}
	}
	return out
}

func (f *fakeReg) Values(h, path string, v int) map[string]any {
	want := fakeKey(h, path, v)
	for k, vals := range f.load() {
		if strings.ToLower(k) == want {
			out := map[string]any{}
			for n, x := range vals {
				if n64, ok := x.(float64); ok {
					x = uint64(n64)
				}
				out[strings.ToLower(n)] = x
			}
			return out
		}
	}
	return nil
}

// Fake builds a System rooted in a folder laid out like a Windows drive.
func Fake(root string) *System {
	home := filepath.Join(root, "Users", "dev")
	s := &System{
		Home:           home,
		Roaming:        filepath.Join(home, "AppData", "Roaming"),
		Local:          filepath.Join(home, "AppData", "Local"),
		ProgramData:    filepath.Join(root, "ProgramData"),
		ProgramFiles:   filepath.Join(root, "Program Files"),
		ProgramFiles86: filepath.Join(root, "Program Files (x86)"),
		SystemRoot:     filepath.Join(root, "Windows"),
	}
	s.DataDir = filepath.Join(s.Local, "Ximium")
	s.Drives = []Drive{{Root: root, Label: "Windows", FS: "NTFS", Fixed: true, Total: 1 << 40, Free: 300 << 30}}
	s.Reg = &fakeReg{root: root}
	// Real programs stay reachable, but nothing else from this computer shows.
	env := map[string]string{"HOME": home, "PATH": strings.Join([]string{
		filepath.Join(root, "Program Files", "nodejs"),
		filepath.Join(s.Roaming, "npm"),
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".bun", "bin"),
		filepath.Join(root, "tools"),
		filepath.Join(s.Local, "Programs", "Python", "Python311", "Scripts"),
		filepath.Join(s.Local, "Android", "Sdk", "platform-tools"),
		os.Getenv("PATH"),
	}, string(os.PathListSeparator))}
	for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS", "LANG", "XIMIUM_FAKE_PACE", "OLLAMA_HOST"} {
		if v := os.Getenv(k); v != "" {
			env[k] = v
		}
	}
	s.SetEnv(env)
	return s
}

// Current is only meaningful on Windows; elsewhere XIMIUM_ROOT names a fake one.
func Current() *System { return Fake(os.Getenv("XIMIUM_ROOT")) }

func (s *System) RefreshEnv()    {}
func (s *System) RefreshDrives() {}

// Real returns where a file or folder is once every link on the way to it is
// followed.
func Real(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return p
}
