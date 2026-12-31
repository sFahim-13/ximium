package sys

import "path/filepath"

// noReg stands in for the registry where there is none.
type noReg struct{}

func (noReg) Keys(string, string, int) []string         { return nil }
func (noReg) Values(string, string, int) map[string]any { return nil }

// Unixlike describes a Linux computer or a Mac. root is empty for a real one,
// and a folder for one that was made up for tests.
func Unixlike(kind, root, home string) *System {
	s := &System{OS: kind, Root: root, Home: home, Reg: noReg{}, Local: filepath.Join(home, ".local", "share")}
	if kind == "darwin" {
		s.Roaming = filepath.Join(home, "Library", "Application Support")
		s.DataDir = filepath.Join(s.Roaming, "Ximium")
	} else {
		s.Roaming = filepath.Join(home, ".config")
		s.DataDir = filepath.Join(s.Local, "ximium")
	}
	s.SetEnv(nil)
	return s
}

// Opt is where Ximium puts tools that it unpacks itself on Linux and Mac, each
// in a folder of its own.
func (s *System) Opt() string { return filepath.Join(s.Home, ".local", "opt") }

// Bin is where their commands go. uv and pipx use the same folder.
func (s *System) Bin() string { return filepath.Join(s.Home, ".local", "bin") }

// Here reports whether this is the computer Ximium runs on, and not one that
// was made up for a test.
func (s *System) Here() bool { return s.Root == "" }

// Apart returns places on a drive that belong to something else, such as a
// network folder or another drive. A search of the drive leaves them out.
func (s *System) Apart() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.apart
}

// Writable reports whether the person may change what is in a folder.
func Writable(dir string) bool { return writable(dir) }
