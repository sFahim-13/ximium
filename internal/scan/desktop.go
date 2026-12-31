package scan

import (
	"io/fs"
	"path/filepath"
	"strings"

	"ximium/internal/sys"
)

// entry is a program in the menu of a Linux desktop, as described by a file:
// specifications.freedesktop.org/desktop-entry-spec
type entry struct {
	id   string // the name of the file, such as code.desktop
	file string
	keys map[string]string
}

func (e *entry) is(k string) bool { return strings.EqualFold(e.keys[k], "true") }

// shown reports whether the menu has it.
func (e *entry) shown() bool { return !e.is("NoDisplay") && !e.is("Hidden") && e.keys["Name"] != "" }

// menuDirs are the folders with menu entries. The first one that has an entry
// decides.
func menuDirs(s *sys.System) []string {
	out := []string{filepath.Join(s.Local, "applications")}
	list := s.Env("XDG_DATA_DIRS")
	if list == "" || s.Root != "" {
		list = "/usr/local/share:/usr/share"
	}
	for _, d := range strings.Split(list, ":") {
		if d != "" {
			out = append(out, s.At(d, "applications"))
		}
	}
	return append(out, filepath.Join(s.Local, "flatpak/exports/share/applications"), s.At("/var/lib/flatpak/exports/share/applications"), s.At("/var/lib/snapd/desktop/applications"))
}

// menu reads every entry.
func menu(s *sys.System) []entry {
	var files []entry
	seen := map[string]bool{}
	for _, dir := range menuDirs(s) {
		FilesIn(dir, func(p string, d fs.DirEntry) {
			rel, err := filepath.Rel(dir, p)
			if err != nil || filepath.Ext(p) != ".desktop" {
				return
			}
			id := strings.ReplaceAll(rel, "/", "-")
			if !seen[id] {
				seen[id] = true
				files = append(files, entry{id: id, file: p})
			}
		})
	}
	each(len(files), func(i int) { files[i].keys = desktopKeys(files[i].file) })
	out := files[:0]
	for _, e := range files {
		if e.keys["Type"] == "Application" && !e.is("Hidden") {
			out = append(out, e)
		}
	}
	return out
}

// desktopKeys reads the main part of an entry.
func desktopKeys(file string) map[string]string {
	m := map[string]string{}
	in := false
	for _, l := range strings.Split(string(readSmall(file, 1<<20)), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") {
			if in {
				break
			}
			in = l == "[Desktop Entry]"
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if k = strings.TrimSpace(k); !in || !ok || strings.HasPrefix(k, "#") || strings.HasSuffix(k, "]") {
			continue
		}
		if _, have := m[k]; !have {
			m[k] = strings.NewReplacer(`\s`, " ", `\n`, " ", `\t`, " ", `\\`, `\`).Replace(strings.TrimSpace(v))
		}
	}
	return m
}

// DesktopEntry reads a menu entry: its keys, and the words of its command.
func DesktopEntry(file string) (keys map[string]string, cmd []string) {
	e := entry{file: file, keys: desktopKeys(file)}
	return e.keys, e.command()
}

// command splits the Exec line into words, without the places for files.
func (e *entry) command() []string {
	line := e.keys["Exec"]
	var out []string
	var b strings.Builder
	quoted, any := false, false
	flush := func() {
		if any {
			out = append(out, b.String())
		}
		b.Reset()
		any = false
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == '"':
			quoted, any = !quoted, true
		case c == '\\' && quoted && i+1 < len(line):
			i++
			b.WriteByte(line[i])
		case c == ' ' && !quoted:
			flush()
		case c == '%' && i+1 < len(line):
			i++
			if line[i] == '%' {
				b.WriteByte('%')
				any = true
			}
		default:
			b.WriteByte(c)
			any = true
		}
	}
	flush()
	for i, w := range out { // Flatpak puts these around the place for files
		if w == "@@" || w == "@@u" {
			out = append(out[:i], out[i+1:]...)
			break
		}
	}
	if n := len(out); n > 0 && out[n-1] == "@@" {
		out = out[:n-1]
	}
	return out
}

// program is the file that an entry starts, with links followed, or "".
func (e *entry) program(s *sys.System) string {
	cmd := e.command()
	if len(cmd) > 0 && filepath.Base(cmd[0]) == "env" {
		cmd = cmd[1:]
		for len(cmd) > 0 && (strings.Contains(cmd[0], "=") || strings.HasPrefix(cmd[0], "-")) {
			cmd = cmd[1:]
		}
	}
	if len(cmd) == 0 {
		return ""
	}
	p := cmd[0]
	if filepath.IsAbs(p) {
		if !strings.HasPrefix(p, s.Home) {
			p = s.At(p)
		}
	} else {
		p = s.Which(p)
	}
	if !sys.Exists(p) {
		return ""
	}
	return sys.Real(p)
}

// ownFolder returns the folder that is a program's alone, or "" for one that
// lies among all the others.
func ownFolder(s *sys.System, exe string) string {
	for _, top := range []string{"/usr/share", "/usr/lib", "/usr/lib64", "/usr/libexec", "/usr/local/share", "/usr/local/lib", "/opt"} {
		at := s.At(top)
		rest, ok := strings.CutPrefix(exe, at+"/")
		if !ok {
			continue
		}
		part := strings.Split(rest, "/")
		if strings.Contains(part[0], "-linux-gnu") { // /usr/lib/x86_64-linux-gnu
			at, part = filepath.Join(at, part[0]), part[1:]
		}
		if len(part) < 2 {
			return ""
		}
		if top == "/opt" { // /opt/google/chrome/google-chrome
			dir := filepath.Dir(exe)
			if b := filepath.Base(dir); b == "bin" || b == "sbin" {
				dir = filepath.Dir(dir)
			}
			return dir
		}
		return filepath.Join(at, part[0])
	}
	return ""
}
