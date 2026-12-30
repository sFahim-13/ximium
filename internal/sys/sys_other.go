//go:build !windows

package sys

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// FakeReg is a registry read from a JSON file, for development and tests.
// Keys look like `HKLM\Software\Foo` or `HKLM32\Software\Foo`.
type FakeReg map[string]map[string]any

func fakeKey(h, path string, v int) string {
	if v == View32 && h == "HKLM" {
		h = "HKLM32"
	}
	return strings.ToLower(h + `\` + path)
}

func (f FakeReg) Keys(h, path string, v int) []string {
	pre := fakeKey(h, path, v) + `\`
	seen := map[string]bool{}
	var out []string
	for k := range f {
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

func (f FakeReg) Values(h, path string, v int) map[string]any {
	want := fakeKey(h, path, v)
	for k, vals := range f {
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
	s.DataDir = filepath.Join(s.Local, "Yapp")
	s.Drives = []Drive{{Root: root, Label: "Windows", FS: "NTFS", Fixed: true, Total: 1 << 40, Free: 300 << 30}}
	reg := FakeReg{}
	if b, err := os.ReadFile(filepath.Join(root, "registry.json")); err == nil {
		_ = json.Unmarshal(b, &reg)
		for _, vals := range reg {
			for n, x := range vals {
				if str, ok := x.(string); ok {
					vals[n] = strings.ReplaceAll(str, "{root}", root)
				}
			}
		}
	}
	s.Reg = reg
	// Real programs stay reachable, but nothing else from this computer shows.
	env := map[string]string{"HOME": home, "PATH": strings.Join([]string{
		filepath.Join(root, "Program Files", "nodejs"),
		filepath.Join(s.Roaming, "npm"),
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".bun", "bin"),
		filepath.Join(root, "tools"),
		os.Getenv("PATH"),
	}, string(os.PathListSeparator))}
	for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS", "LANG"} {
		if v := os.Getenv(k); v != "" {
			env[k] = v
		}
	}
	s.SetEnv(env)
	return s
}

// Current is only meaningful on Windows; elsewhere YAPP_ROOT names a fake one.
func Current() *System { return Fake(os.Getenv("YAPP_ROOT")) }

func (s *System) RefreshEnv()    {}
func (s *System) RefreshDrives() {}
