package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"ximium/internal/catalog"
	"ximium/internal/sys"
)

// Packages that are a language or a toolkit rather than a program.
var pkgRuntimes = []struct {
	re    *regexp.Regexp
	brand string
}{
	{regexp.MustCompile(`^(openjdk|java|jdk|jre|temurin|zulu|corretto|default-jdk|default-jre)[-\d.]`), "openjdk"},
	{regexp.MustCompile(`^(dotnet|aspnetcore)-`), "dotnet"},
	{regexp.MustCompile(`^(golang|golang-go|golang-[\d.]+-go|go)$`), "go"},
	{regexp.MustCompile(`^(rust|rustc|rustup|cargo)$`), "rust"},
	{regexp.MustCompile(`^(cuda|cuda-toolkit|nvidia-cuda-toolkit|nvidia-driver-[\w-]+|nvidia-utils|nvidia|nvidia-open|akmod-nvidia|rocm|rocm-hip-runtime)$`), "nvidia"},
	{regexp.MustCompile(`^(podman|podman-desktop)$`), "podman"},
	{regexp.MustCompile(`^python3?(\.\d+)?$`), "python"},
	{regexp.MustCompile(`^(gcc|g\+\+|clang|llvm|cmake|make|ruby|php|php-cli|perl|lua5\.\d|deno|base-devel|build-essential)$`), ""},
}

// scanLinuxPrograms lists what is in the menu and what the distribution
// installed, as one row where both speak of the same thing.
func scanLinuxPrograms(_ context.Context, s *sys.System) ([]Item, error) {
	d := distro(s)
	byPkg := map[string][]entry{}
	var alone []entry
	for _, e := range menu(s) {
		if strings.Contains(e.file, "/flatpak/exports/") || strings.Contains(e.file, "/snapd/desktop/") {
			continue // these have sources of their own
		}
		where := "/" + strings.TrimPrefix(strings.TrimPrefix(e.file, s.Root), "/")
		if p := d.owner[where]; p != "" {
			byPkg[p] = append(byPkg[p], e)
		} else if e.shown() {
			alone = append(alone, e)
		}
	}
	items := gather(d.pkgs, func(p distroPkg) []Item {
		if p.Name == "ximium" {
			return nil // it cannot remove itself while it runs
		}
		it := Item{ID: d.kind + ":" + p.Name, Kind: catalog.Package, Name: p.Name, Version: p.Version, Blurb: capital(oneLine(p.About)), Source: d.kind,
			Publisher: p.Maker, Size: p.Size, When: p.When, Web: p.Web, Dep: p.Dep}
		if p.Arch == "i386" || p.Arch == "i686" {
			it.ID += ":" + p.Arch
		}
		if p.Full != p.Version {
			it.fact("Package version", p.Full)
		}
		it.x("pkg", p.Name)
		it.x("full", p.Full)
		if p.Core {
			it.x("core", "1")
		}
		if e := bestEntry(byPkg[p.Name], p.Name); e != nil {
			it.Kind, it.Dep = catalog.Program, false
			it.Tags = p.Name
			it.menu(s, e)
		}
		for _, r := range pkgRuntimes {
			if r.re.MatchString(p.Name) {
				it.Kind, it.Brand = catalog.Runtime, r.brand
				break
			}
		}
		if p.Name == "git-core" && d.version("git") != "" {
			// Fedora splits Git up, and the other half is the one that can go.
		} else if t := catalog.Named(p.Name); t != nil {
			it.tool(s, t, p.Name)
		} else if t := catalog.Prog(it.Name); t != nil && it.X["desktop"] != "" {
			it.tool(s, t, p.Name)
		}
		return []Item{it}
	})
	for i := range alone {
		e := &alone[i]
		exe := e.program(s)
		if exe == "" || isAppImage(exe) || strings.HasPrefix(e.id, "userapp-") || sys.Under(exe, s.Opt()) {
			continue // something that is gone, or listed as an AppImage or a tool that Ximium unpacked
		}
		it := Item{ID: "app:" + strings.TrimSuffix(e.id, ".desktop"), Kind: catalog.Program, Source: "app", When: modTime(e.file)}
		it.menu(s, e)
		if t := catalog.Prog(it.Name); t != nil {
			it.tool(s, t, "")
		}
		items = append(items, it)
	}
	return items, nil
}

// bestEntry picks the menu entry that stands for a package: the one called
// like it, or the first.
func bestEntry(all []entry, pkg string) *entry {
	var best *entry
	for i := range all {
		e := &all[i]
		if !e.shown() || len(e.command()) == 0 {
			continue
		}
		if best == nil || strings.TrimSuffix(e.id, ".desktop") == pkg || letters(e.keys["Name"]) == letters(pkg) {
			best = e
		}
	}
	return best
}

// menu fills in what the menu says about a program.
func (it *Item) menu(s *sys.System, e *entry) {
	it.Name = strings.Join(strings.Fields(e.keys["Name"]), " ")
	if c := first(e.keys["Comment"], e.keys["GenericName"]); c != "" {
		it.Blurb = oneLine(c)
	}
	it.Tags = strings.TrimSpace(it.Tags + " " + e.keys["GenericName"] + " " + strings.ReplaceAll(e.keys["Keywords"], ";", " "))
	if cmd := e.command(); len(cmd) > 0 {
		b, _ := json.Marshal(cmd)
		it.x("exec", string(b))
	}
	if e.is("Terminal") {
		it.x("terminal", "1")
	}
	it.x("desktop", e.file)
	if icon := e.keys["Icon"]; icon != "" {
		it.Icon = true
		it.x("icon", icon)
	}
	if exe := e.program(s); exe != "" {
		it.x("exe", exe)
		it.Path = first(ownFolder(s, exe), exe)
	}
}

// tool marks an item as one of the catalogue, and finds its command.
func (it *Item) tool(s *sys.System, t *catalog.Tool, pkg string) {
	was := it.Name
	it.use(t)
	it.Name = t.Name
	if t.ID == "docker" && pkg != "docker-desktop" {
		it.Name = "Docker"
	}
	if was != it.Name {
		it.Tags += " " + was
	}
	it.Dep = false
	if t.ID == "docker" && pkg != "docker-desktop" { // the engine rather than the command that talks to it
		for _, dir := range []string{"/usr/bin", "/usr/sbin", "/usr/local/bin"} {
			if p := s.At(dir, "dockerd"); it.X["exe"] == "" && sys.Exists(p) {
				it.x("exe", p)
			}
		}
	}
	if it.X["exe"] == "" {
		for _, n := range t.Commands() {
			for _, dir := range []string{"/usr/bin", "/usr/local/bin", "/usr/sbin", "/bin"} {
				if p := s.At(dir, n); sys.Exists(p) && it.X["exe"] == "" {
					it.x("exe", sys.Real(p))
					it.Path = first(ownFolder(s, sys.Real(p)), p)
				}
			}
		}
	}
	if u := unitOf(s, t); u != "" && pkg != "docker-desktop" {
		it.x("unit", u)
	}
}

// Services of the system that run a tool.
var units = map[string][]string{
	"ollama": {"ollama.service"}, "docker": {"docker.service"}, "redis": {"redis-server.service", "redis.service", "valkey.service"}, "qdrant": {"qdrant.service"},
}

func unitOf(s *sys.System, t *catalog.Tool) string {
	for _, u := range units[t.ID] {
		for _, d := range []string{"/etc/systemd/system", "/usr/lib/systemd/system", "/lib/systemd/system"} {
			if sys.Exists(s.At(d, u)) {
				return u
			}
		}
	}
	return ""
}

// ini reads the keys of one group of a file such as Flatpak's metadata.
func ini(path, group string) map[string]string {
	m := map[string]string{}
	in := false
	for _, l := range strings.Split(string(readSmall(path, 1<<20)), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") {
			in = l == "["+group+"]"
		} else if k, v, ok := strings.Cut(l, "="); ok && in {
			m[k] = v
		}
	}
	return m
}

func flatpakRoots(s *sys.System) []string {
	return []string{s.At("/var/lib/flatpak"), filepath.Join(s.Local, "flatpak")}
}

// scanFlatpak lists apps from Flathub and the like, and what they build on.
func scanFlatpak(_ context.Context, s *sys.System) ([]Item, error) {
	type app struct{ root, scope, id string }
	var apps []app
	var out []Item
	for i, root := range flatpakRoots(s) {
		scope := []string{"--system", "--user"}[i]
		for _, id := range subdirs(filepath.Join(root, "app")) {
			apps = append(apps, app{root, scope, id})
		}
		for _, id := range subdirs(filepath.Join(root, "runtime")) {
			for _, dir := range glob(filepath.Join(root, "runtime", id), "*", "*", "active") {
				branch := filepath.Base(filepath.Dir(dir))
				it := Item{ID: "flatpak-runtime:" + id + ":" + branch, Kind: catalog.Runtime, Name: id, Version: branch, Source: "flatpak", Path: dir, When: modTime(dir), Dep: true, Blurb: "Used by apps from Flatpak"}
				it.x("pkg", id+"//"+branch)
				it.x("scope", scope)
				it.x("runtime", "1")
				out = append(out, it)
			}
		}
	}
	return append(out, gather(apps, func(a app) []Item {
		dir := filepath.Join(a.root, "app", a.id, "current", "active")
		if !sys.IsDir(dir) {
			return nil
		}
		it := Item{ID: "flatpak:" + a.id, Kind: catalog.Program, Name: a.id, Source: "flatpak", Path: filepath.Join(a.root, "app", a.id), When: modTime(dir)}
		for _, f := range glob(a.root, "exports/share/applications", a.id+"*.desktop") {
			e := entry{id: filepath.Base(f), file: f, keys: desktopKeys(f)}
			if e.shown() && (it.X["exec"] == "" || e.id == a.id+".desktop") {
				path := it.Path
				it.X = nil
				it.menu(s, &e)
				it.Path = path
				delete(it.X, "exe") // that would be flatpak itself
			}
		}
		if it.X["exec"] == "" {
			it.x("exec", `["flatpak","run","`+a.id+`"]`)
		}
		for _, f := range append(glob(dir, "files/share/metainfo", "*.xml"), glob(dir, "files/share/appdata", "*.xml")...) {
			if b := filepath.Base(f); strings.HasPrefix(strings.ToLower(b), strings.ToLower(a.id)) {
				it.metainfo(f)
				break
			}
		}
		if rt := ini(filepath.Join(dir, "metadata"), "Application")["runtime"]; rt != "" {
			p := strings.Split(rt, "/")
			it.fact("Runtime", strings.TrimSpace(p[0]+" "+p[len(p)-1]))
		}
		it.Tags += " " + a.id
		if t := catalog.Named(a.id); t != nil {
			it.tool(s, t, a.id)
		}
		it.x("pkg", a.id)
		it.x("scope", a.scope)
		return []Item{it}
	})...), nil
}

// metainfo reads what a program says about itself to app stores.
func (it *Item) metainfo(file string) {
	var c struct {
		URL []struct {
			Type string `xml:"type,attr"`
			Text string `xml:",chardata"`
		} `xml:"url"`
		Developer []struct {
			Name string `xml:"name"`
		} `xml:"developer"`
		DeveloperName []string `xml:"developer_name"`
		Releases      struct {
			Release []struct {
				Version string `xml:"version,attr"`
			} `xml:"release"`
		} `xml:"releases"`
	}
	dec := xml.NewDecoder(bytes.NewReader(readSmall(file, 8<<20)))
	dec.Strict = false
	if dec.Decode(&c) != nil && len(c.Releases.Release) == 0 {
		return
	}
	if len(c.Releases.Release) > 0 && it.Version == "" {
		it.Version = c.Releases.Release[0].Version
	}
	for _, u := range c.URL {
		if u.Type == "homepage" {
			it.Web = webURL(u.Text)
		}
	}
	if len(c.Developer) > 0 {
		it.Publisher = c.Developer[0].Name
	} else if len(c.DeveloperName) > 0 {
		it.Publisher = c.DeveloperName[0]
	}
}

// yamlTop reads the simple values at the left edge of a YAML file, which is
// all that a snap's description needs.
func yamlTop(path string) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(string(readSmall(path, 1<<20)), "\n") {
		if l == "" || l[0] == ' ' || l[0] == '#' || l[0] == '-' {
			continue
		}
		if k, v, ok := strings.Cut(l, ":"); ok {
			if v = strings.TrimSpace(v); len(v) > 1 && (v[0] == '\'' || v[0] == '"') && v[len(v)-1] == v[0] {
				v = strings.ReplaceAll(v[1:len(v)-1], "''", "'")
			}
			m[k] = v
		}
	}
	return m
}

func snapRoot(s *sys.System) string {
	return first(sys.FirstDir(s.At("/snap"), s.At("/var/lib/snapd/snap")), s.At("/snap"))
}

func scanSnap(_ context.Context, s *sys.System) ([]Item, error) {
	root := snapRoot(s)
	var entries []entry
	for _, f := range glob(s.At("/var/lib/snapd/desktop/applications"), "*.desktop") {
		entries = append(entries, entry{id: filepath.Base(f), file: f, keys: desktopKeys(f)})
	}
	return gather(subdirs(root), func(n string) []Item {
		dir := filepath.Join(root, n, "current")
		m := yamlTop(filepath.Join(dir, "meta", "snap.yaml"))
		if n == "bin" || m["name"] == "" {
			return nil
		}
		it := Item{ID: "snap:" + n, Kind: catalog.Package, Name: first(m["title"], n), Version: m["version"], Blurb: oneLine(m["summary"]), Source: "snap", Path: filepath.Join(root, n), When: modTime(filepath.Join(root, n))}
		switch m["type"] {
		case "", "app":
		default: // base, gadget, kernel, snapd
			it.Dep = true
		}
		if n == "bare" || n == "snapd" || strings.HasPrefix(n, "core") || strings.HasPrefix(n, "gtk-common-themes") || strings.HasPrefix(n, "gnome-") && strings.HasSuffix(n, "-sdk") {
			it.Dep = true
		}
		var own []entry
		for _, e := range entries {
			if strings.HasPrefix(e.id, n+"_") {
				own = append(own, e)
			}
		}
		if e := bestEntry(own, n+"_"+n); e != nil {
			path := it.Path
			it.Kind = catalog.Program
			it.menu(s, e)
			it.Path = path
			delete(it.X, "exe")
		}
		if rev := filepath.Base(sys.Real(dir)); rev != "current" {
			it.Size = fileSize(s.At("/var/lib/snapd/snaps", n+"_"+rev+".snap"))
		}
		if t := catalog.Named(n); t != nil {
			it.tool(s, t, n)
			it.Path = filepath.Join(root, n)
		}
		it.Tags += " " + n
		it.x("pkg", n)
		return []Item{it}
	}), nil
}

func isAppImage(p string) bool { return strings.EqualFold(filepath.Ext(p), ".appimage") }

var reImageName = regexp.MustCompile(`(?i)[-_ .]*(x86_64|x64|amd64|aarch64|arm64|linux|appimage|latest|setup|v?\d+(\.\d+)+([-+.][\w.]+)?)`)

// imageTitle reads name and version off a file such as
// LM-Studio-0.4.32-3-x64.AppImage.
func imageTitle(p string) (name, version string) {
	stem := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	if m := regexp.MustCompile(`\d+(\.\d+)+(-\d+)?`).FindString(stem); m != "" {
		version = m
	}
	name = reImageName.ReplaceAllString(stem, "")
	name = strings.Join(strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' || r == ' ' }), " ")
	return first(name, stem), version
}

func imageDirs(s *sys.System) []string {
	return []string{filepath.Join(s.Home, "Applications"), filepath.Join(s.Home, "AppImages"), filepath.Join(s.Home, "bin"), s.Bin(), filepath.Join(s.Home, "Downloads"), filepath.Join(s.Home, "Desktop"), s.At("/opt")}
}

// scanAppImages finds programs that are one file each, by the usual folders
// and by what the menu starts.
func scanAppImages(_ context.Context, s *sys.System) ([]Item, error) {
	byFile := map[string]*entry{}
	var files []string
	for _, d := range imageDirs(s) {
		for _, f := range glob(d, "*") {
			if isAppImage(f) {
				files = append(files, sys.Real(f))
			}
		}
	}
	for _, e := range menu(s) {
		if p := e.program(s); isAppImage(p) {
			if byFile[p] == nil || e.shown() {
				byFile[p] = &e
			}
			files = append(files, p)
		}
	}
	sort.Strings(files)
	return gather(slices.Compact(files), func(p string) []Item {
		if sys.IsDir(p) || !sys.Exists(p) {
			return nil
		}
		it := Item{ID: "appimage:" + short(p), Kind: catalog.Program, Source: "appimage", Path: p, Size: fileSize(p), When: modTime(p)}
		it.Name, it.Version = imageTitle(p)
		t := catalog.Prog(it.Name)
		if e := byFile[p]; e != nil {
			it.menu(s, e)
			it.Path = p
			it.Version = first(e.keys["X-AppImage-Version"], it.Version)
			if t == nil {
				t = catalog.Prog(it.Name)
			}
		} else {
			b, _ := json.Marshal([]string{p})
			it.x("exec", string(b))
		}
		it.x("exe", p)
		if t != nil {
			it.tool(s, t, "")
		}
		it.Tags += " " + filepath.Base(p)
		return []Item{it}
	}), nil
}
