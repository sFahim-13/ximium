package scan

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"ximium/internal/sys"
)

// distroPkg is a package of the Linux distribution.
type distroPkg struct {
	Name, Version, Full string // Full has what the distribution adds to the version
	About, Web, Maker   string
	Size, When          int64
	Dep                 bool // came along with something else, or is part of the system
	Core                bool // the system does not work without it
	Arch                string
}

// distroPkgs is all of them, and who the menu entries belong to.
type distroPkgs struct {
	kind  string // apt, rpm, pacman, or "" when there is nothing Ximium can read
	pkgs  []distroPkg
	owner map[string]string // menu entry -> package
}

// version looks up one package.
func (d *distroPkgs) version(name string) string {
	for i := range d.pkgs {
		if d.pkgs[i].Name == name {
			return d.pkgs[i].Version
		}
	}
	return ""
}

var lastDistro struct {
	sync.Mutex
	sys   *sys.System
	stamp string
	v     *distroPkgs
}

// distro reads the packages of the distribution, again only when something was
// installed, updated or removed.
func distro(s *sys.System) *distroPkgs {
	c := &lastDistro
	c.Lock()
	defer c.Unlock()
	kinds := []struct {
		kind, mark string
		read       func(*sys.System) *distroPkgs
	}{
		{"apt", "/var/lib/dpkg/status", readDpkg},
		{"pacman", "/var/lib/pacman/local", readPacman},
		{"rpm", "/usr/lib/sysimage/rpm/rpmdb.sqlite", readRPM},
		{"rpm", "/var/lib/rpm/rpmdb.sqlite", readRPM},
		{"rpm", "/var/lib/rpm/Packages", readRPM},
	}
	for _, k := range kinds {
		at := modMilli(s.At(k.mark)) + modMilli(s.At(k.mark)+"-wal")
		if at == 0 || !s.On("linux") {
			continue
		}
		stamp := k.mark + strconv.FormatInt(at, 10)
		if c.sys != s || c.stamp != stamp {
			c.v = k.read(s)
			c.v.kind = k.kind
			c.sys, c.stamp = s, stamp
		}
		return c.v
	}
	return &distroPkgs{}
}

// stanzas calls fn for each block of "Key: value" lines of a file.
func stanzas(path string, fn func(m map[string]string)) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	m := map[string]string{}
	for sc.Scan() {
		l := sc.Text()
		if l == "" {
			if len(m) > 0 {
				fn(m)
				m = make(map[string]string, 16)
			}
			continue
		}
		if l[0] == ' ' || l[0] == '\t' {
			continue
		}
		if k, v, ok := strings.Cut(l, ":"); ok {
			switch k {
			case "Depends", "Recommends", "Suggests", "Breaks", "Conflicts", "Replaces", "Provides", "Conffiles", "Enhances", "Pre-Depends":
			default:
				m[k] = strings.TrimSpace(v)
			}
		}
	}
	if len(m) > 0 {
		fn(m)
	}
}

var reRevision = regexp.MustCompile(`([+~]?(dfsg|ds|repack|really)[\d.+~]*|\+git.*|~.*)$`)

// PlainVersion leaves out what a distribution adds: 1:2.43.0-1ubuntu7.5 is Git
// 2.43.0.
func PlainVersion(v string) string {
	if i := strings.IndexByte(v, ':'); i > 0 && i < 4 {
		v = v[i+1:]
	}
	if i := strings.LastIndexByte(v, '-'); i > 0 {
		v = v[:i]
	}
	if p := reRevision.ReplaceAllString(v, ""); p != "" {
		return p
	}
	return v
}

// Sections of Debian that hold parts, not things to use.
var partSections = map[string]bool{"libs": true, "oldlibs": true, "libdevel": true, "kernel": true, "metapackages": true, "introspection": true, "localization": true,
	"translations": true, "debug": true, "fonts": true, "perl": true, "python": true, "javascript": true, "ruby": true, "doc": true, "devel": false}

var reMail = regexp.MustCompile(`\s*<[^>]*>`)

func readDpkg(s *sys.System) *distroPkgs {
	auto := map[string]bool{}
	stanzas(s.At("/var/lib/apt/extended_states"), func(m map[string]string) {
		if m["Auto-Installed"] == "1" {
			auto[m["Package"]+":"+m["Architecture"]] = true
		}
	})
	d := &distroPkgs{}
	stanzas(s.At("/var/lib/dpkg/status"), func(m map[string]string) {
		if !strings.HasSuffix(m["Status"], " installed") {
			return
		}
		kb, _ := strconv.ParseInt(m["Installed-Size"], 10, 64)
		section := m["Section"]
		section = section[strings.LastIndexByte(section, '/')+1:]
		p := distroPkg{Name: m["Package"], Full: m["Version"], Version: PlainVersion(m["Version"]), About: m["Description"], Web: webURL(m["Homepage"]),
			Maker: reMail.ReplaceAllString(m["Maintainer"], ""), Size: kb << 10, Arch: m["Architecture"]}
		p.Dep = auto[p.Name+":"+p.Arch] || p.Arch == "all" && auto[p.Name+":amd64"] || m["Essential"] == "yes" || partSections[section] ||
			m["Priority"] == "required" || m["Priority"] == "important" || m["Priority"] == "standard"
		p.Core = m["Essential"] == "yes" || m["Protected"] == "yes" || m["Priority"] == "required"
		d.pkgs = append(d.pkgs, p)
	})
	info := s.At("/var/lib/dpkg/info")
	// The list of files is written anew with every install and update.
	lists := make([]string, len(d.pkgs))
	times := make([]time.Time, len(d.pkgs))
	each(len(d.pkgs), func(i int) {
		p := &d.pkgs[i]
		for _, n := range []string{p.Name + ".list", p.Name + ":" + p.Arch + ".list"} {
			if st, err := os.Stat(filepath.Join(info, n)); err == nil {
				lists[i], times[i] = filepath.Join(info, n), st.ModTime()
				p.When = st.ModTime().Unix()
				return
			}
		}
	})
	d.owner = owners(s, "apt", len(d.pkgs), func(i int) (string, time.Time) { return d.pkgs[i].Name, times[i] }, func(i int) []string {
		var out []string
		for _, l := range strings.Split(string(readSmall(lists[i], 32<<20)), "\n") {
			if isEntry(l) {
				out = append(out, l)
			}
		}
		return out
	})
	return d
}

func isEntry(path string) bool {
	return strings.HasSuffix(path, ".desktop") && strings.Contains(path, "/applications/")
}

// owners finds out which package brought which menu entry. That means reading
// the list of files of every package, so the answer is kept and only looked at
// again for packages that changed.
func owners(s *sys.System, kind string, n int, pkg func(i int) (string, time.Time), files func(i int) []string) map[string]string {
	type note struct {
		At      int64    `json:"at"`
		Entries []string `json:"e,omitempty"`
	}
	var had struct {
		Kind string          `json:"kind"`
		Pkgs map[string]note `json:"pkgs"`
	}
	file := filepath.Join(s.DataDir, "packages.json")
	if readJSON(file, &had); had.Kind != kind {
		had.Pkgs = nil
	}
	notes := make([]note, n)
	var changed sync.Once
	fresh := false
	each(n, func(i int) {
		name, at := pkg(i)
		if o, ok := had.Pkgs[name]; ok && o.At == at.UnixNano() {
			notes[i] = o
			return
		}
		changed.Do(func() { fresh = true })
		notes[i] = note{at.UnixNano(), files(i)}
	})
	out := map[string]string{}
	now := make(map[string]note, n)
	for i := range n {
		name, _ := pkg(i)
		now[name] = notes[i]
		for _, e := range notes[i].Entries {
			out[e] = name
		}
	}
	if fresh || len(now) != len(had.Pkgs) {
		had.Kind, had.Pkgs = kind, now
		if b, err := json.Marshal(had); err == nil {
			_ = WriteFile(file, b)
		}
	}
	return out
}

func readPacman(s *sys.System) *distroPkgs {
	root := s.At("/var/lib/pacman/local")
	dirs := subdirs(root)
	d := &distroPkgs{pkgs: make([]distroPkg, len(dirs))}
	times := make([]time.Time, len(dirs))
	each(len(dirs), func(i int) {
		m := pacmanKeys(filepath.Join(root, dirs[i], "desc"))
		size, _ := strconv.ParseInt(m["SIZE"], 10, 64)
		when, _ := strconv.ParseInt(m["INSTALLDATE"], 10, 64)
		times[i] = time.Unix(when, 0)
		d.pkgs[i] = distroPkg{Name: m["NAME"], Full: m["VERSION"], Version: PlainVersion(m["VERSION"]), About: m["DESC"], Web: webURL(m["URL"]),
			Maker: reMail.ReplaceAllString(m["PACKAGER"], ""), Size: size, When: when, Dep: m["REASON"] == "1", Arch: m["ARCH"]}
	})
	d.owner = owners(s, "pacman", len(dirs), func(i int) (string, time.Time) { return d.pkgs[i].Name, times[i] }, func(i int) []string {
		var out []string
		for _, l := range strings.Split(string(readSmall(filepath.Join(root, dirs[i], "files"), 64<<20)), "\n") {
			if isEntry(l) {
				out = append(out, "/"+l)
			}
		}
		return out
	})
	return d
}

// pacmanKeys reads %NAME% followed by its value.
func pacmanKeys(path string) map[string]string {
	m := map[string]string{}
	key := ""
	for _, l := range strings.Split(string(readSmall(path, 4<<20)), "\n") {
		switch {
		case len(l) > 2 && l[0] == '%' && l[len(l)-1] == '%':
			key = l[1 : len(l)-1]
		case l == "":
			key = ""
		case key != "" && m[key] == "":
			m[key] = l
		}
	}
	return m
}

// rpmFields is what rpm is asked for about each package.
const rpmFields = `%{NAME}\t%{VERSION}\t%{RELEASE}\t%{ARCH}\t%{SIZE}\t%{INSTALLTIME}\t%{URL}\t%{VENDOR}\t%{SUMMARY}\n`

// RunRPM is replaced by tests.
var RunRPM = func(args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	b, _ := exec.CommandContext(ctx, "rpm", args...).Output()
	return string(b)
}

// readRPM asks rpm itself: its records are hundreds of megabytes in a form of
// its own. That takes half a second and happens only after a change.
func readRPM(s *sys.System) *distroPkgs {
	d := &distroPkgs{owner: map[string]string{}}
	asked, known := dnfReasons(s)
	for _, l := range strings.Split(RunRPM("-qa", "--qf", rpmFields), "\n") {
		f := strings.SplitN(l, "\t", 9)
		if len(f) < 9 || f[0] == "gpg-pubkey" {
			continue
		}
		size, _ := strconv.ParseInt(f[4], 10, 64)
		when, _ := strconv.ParseInt(f[5], 10, 64)
		p := distroPkg{Name: f[0], Version: f[1], Full: f[1] + "-" + f[2], Arch: f[3], Size: size, When: when, Web: webURL(f[6]), Maker: strings.TrimPrefix(f[7], "(none)"), About: f[8]}
		// Without a note on why it is there, only programs with a menu entry
		// and well-known tools are taken for something one asked for.
		p.Dep = !known || !asked[p.Name+"."+p.Arch]
		d.pkgs = append(d.pkgs, p)
	}
	var files []string
	for _, dir := range []string{"/usr/share/applications", "/usr/local/share/applications"} {
		for _, f := range glob(s.At(dir), "*.desktop") {
			files = append(files, "/"+strings.TrimPrefix(strings.TrimPrefix(f, s.Root), "/"))
		}
	}
	if len(files) > 0 {
		out := strings.Split(strings.TrimSpace(RunRPM(append([]string{"-qf", "--qf", `%{NAME}\n`}, files...)...)), "\n")
		if len(out) == len(files) {
			for i, f := range files {
				if !strings.Contains(out[i], " ") { // "file ... is not owned by any package"
					d.owner[f] = out[i]
				}
			}
		}
	}
	return d
}

// dnfReasons reads which packages were asked for by name, where dnf keeps that
// in the open.
func dnfReasons(s *sys.System) (asked map[string]bool, known bool) {
	b := readSmall(s.At("/usr/lib/sysimage/libdnf5/packages.toml"), 16<<20)
	asked = map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(l, "=")
		if !ok || !strings.Contains(v, "reason") {
			continue
		}
		known = true
		asked[strings.Trim(strings.TrimSpace(k), `"'`)] = strings.Contains(v, "User")
	}
	return asked, known
}
