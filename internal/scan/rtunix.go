package scan

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"ximium/internal/catalog"
	"ximium/internal/sys"
	"ximium/internal/ver"
)

// Receipt is what Ximium writes down when it unpacks a tool into a folder of
// its own on Linux or Mac.
type Receipt struct {
	Tool    string   `json:"tool"`
	Version string   `json:"version"`
	Exe     string   `json:"exe"`             // the main program, relative to the folder
	Links   []string `json:"links,omitempty"` // what was put elsewhere and goes with it
	Icon    string   `json:"icon,omitempty"`
	Args    []string `json:"args,omitempty"` // to open it with
	Env     []string `json:"env,omitempty"`
	When    int64    `json:"when"`
}

// ReceiptName is the file in the folder of the tool.
const ReceiptName = ".ximium.json"

// scanUnpacked lists what Ximium unpacked.
func scanUnpacked(s *sys.System) []Item {
	var out []Item
	for _, n := range subdirs(s.Opt()) {
		dir := filepath.Join(s.Opt(), n)
		var r Receipt
		if !readJSON(filepath.Join(dir, ReceiptName), &r) {
			continue
		}
		t := catalog.Get(r.Tool)
		if t == nil {
			continue
		}
		it := Item{ID: "ximium:" + r.Tool, Name: t.Name, Version: r.Version, Source: "ximium", Path: dir, When: r.When}
		it.use(t)
		it.x("exe", filepath.Join(dir, r.Exe))
		if r.Icon != "" {
			it.Icon = true
			it.x("icon", filepath.Join(dir, r.Icon))
		}
		if t.Run != nil && t.Run.App || t.Kind == catalog.Agent && t.Cmd == "" {
			b, _ := json.Marshal(append([]string{filepath.Join(dir, r.Exe)}, r.Args...))
			it.x("exec", string(b))
		}
		it.x("ximium", r.Tool)
		out = append(out, it)
	}
	return out
}

// claimed reports whether a program on PATH came with something that has a row
// of its own: a package, an app, or a tool of npm or uv.
func claimed(s *sys.System, p string) bool {
	real := sys.Real(p)
	for _, f := range []string{p, real} {
		if strings.Contains(f, "/node_modules/") || strings.Contains(f, ".app/Contents/") || isAppImage(f) || sys.Under(f, s.Opt()) || sys.Under(f, s.At("/snap")) || sys.Under(f, s.At("/var/lib/snapd")) {
			return true
		}
	}
	if filepath.Base(real) == "snap" || strings.Contains(real, "/flatpak/exports/") {
		return true
	}
	if b := BrewPrefix(s); b != "" && (sys.Under(real, filepath.Join(b, "Cellar")) || sys.Under(real, filepath.Join(b, "Caskroom"))) {
		return true
	}
	for _, d := range []string{"/usr/bin", "/usr/sbin", "/bin", "/sbin", "/usr/lib", "/usr/lib64", "/usr/share", "/usr/libexec"} {
		if sys.Under(real, s.At(d)) {
			return s.On("darwin") || distro(s).kind != ""
		}
	}
	for _, d := range append([]string{filepath.Join(s.Home, ".cargo", "bin"), filepath.Join(s.Home, "go", "bin"), UVTools(s), filepath.Join(s.Home, ".bun", "install"), filepath.Join(s.Home, ".volta"),
		filepath.Join(s.Local, "mise"), filepath.Join(s.Home, ".asdf")}, append(pipxDirs(s), pyScripts(s)...)...) {
		if sys.Under(p, d) || sys.Under(real, d) {
			return true
		}
	}
	if s.On("linux") && sys.Under(real, s.At("/opt")) { // /opt/cursor/... of a package
		for _, e := range menu(s) {
			if exe := e.program(s); exe != "" && sys.Under(real, first(ownFolder(s, exe), "/nowhere")) {
				return true
			}
		}
	}
	return false
}

// unixCommands finds tools of the catalogue that were installed by a script or
// by hand.
func unixCommands(s *sys.System) []Item {
	shims := map[string]bool{}
	for _, p := range uvShims(s) {
		shims[p] = true
	}
	envs := map[string]bool{}
	for _, e := range pythonEnvs(s) {
		envs[sys.Real(e.exe)] = true
	}
	var tools []*catalog.Tool
	for _, t := range catalog.Tools {
		if t.Kind != catalog.Runtime && len(t.Commands()) > 0 {
			tools = append(tools, t)
		}
	}
	return append(scanUnpacked(s), gather(tools, func(t *catalog.Tool) []Item {
		p := ""
		for _, c := range t.Commands() {
			if q := s.Which(c); q != "" && !shims[q] && !claimed(s, q) {
				p = q
				break
			}
		}
		if p == "" && t.ID == "claude-code" {
			if q := filepath.Join(s.Bin(), "claude"); sys.Exists(q) && s.Which("claude") == "" {
				p = q
			}
		}
		if p == "" {
			return nil
		}
		it := Item{ID: "cmd:" + t.ID, Name: t.Name, Source: "standalone", Path: p, When: modTime(p), Size: fileSize(p)}
		it.use(t)
		if py := pyScript(p); py != "" {
			if envs[sys.Real(py)] {
				return nil // a package of that Python has the row
			}
			it.Version, it.Size = packageVersion(s, sys.Real(p), t.Pip), 0
		} else {
			it.Version = FileVersion(p)
			it.x("probe", "--version")
		}
		if t.ID == "claude-code" {
			it.Version = first(claudeVersion(s), it.Version)
			it.x("selfupdate", "update")
			it.x("own", claudeOwn(s, p))
		}
		it.x("exe", p)
		if s.On("linux") {
			it.x("unit", unitOf(s, t))
			if t.ID == "ollama" { // its makers' own installer also brings it up to date
				it.x("script", "https://ollama.com/install.sh")
			}
		}
		return []Item{it}
	})...)
}

var reNodeVersion = regexp.MustCompile(`(?m)^#define NODE_(MAJOR|MINOR|PATCH)_VERSION (\d+)`)

// nodeVersion reads the version of a Node.js off its folder: the name, or the
// headers that come along.
func nodeVersion(dir string) string {
	for d, up := dir, 0; up < 2; d, up = filepath.Dir(d), up+1 {
		if v := reDigits.FindString(filepath.Base(d)); strings.Count(v, ".") == 2 {
			return v
		}
	}
	m := reNodeVersion.FindAllSubmatch(readSmall(filepath.Join(dir, "include", "node", "node_version.h"), 1<<20), 3)
	if len(m) == 3 {
		return string(m[0][2]) + "." + string(m[1][2]) + "." + string(m[2][2])
	}
	return ""
}

// How to bring tools up to date that can do so themselves.
var selfUpdates = map[string]string{"uv": "self update", "bun": "upgrade", "deno": "upgrade"}

// unixRuntimes finds languages and tools that no package manager lists.
func unixRuntimes(s *sys.System) []Item {
	var out []Item
	seen := map[string]bool{}
	node := func(exe, source string) {
		real := sys.Real(exe)
		if seen[real] || !sys.Exists(real) {
			return
		}
		seen[real] = true
		dir := filepath.Dir(filepath.Dir(real))
		it := Item{ID: "node:" + short(real), Name: "Node.js", Version: nodeVersion(dir), Source: source, Path: dir, When: modTime(real)}
		if source == "standalone" {
			it.Path = real
		}
		it.use(catalog.Get("node"))
		it.x("exe", real)
		it.x("probe", "--version")
		out = append(out, it)
	}
	for _, d := range nodeDirs(s) {
		for _, p := range glob(d.pattern, "bin", "node") {
			node(p, d.source)
		}
	}
	for _, d := range filepath.SplitList(s.Env("PATH")) {
		if p := filepath.Join(d, "node"); sys.Exists(p) && !claimed(s, p) {
			node(p, "standalone")
		}
	}
	out = append(out, rustup(s)...)

	// .NET SDKs share one folder. In /usr/lib they belong to the distribution.
	for _, root := range []string{s.At("/usr/local/share/dotnet"), s.At("/usr/share/dotnet"), filepath.Join(s.Home, ".dotnet")} {
		vs := subdirs(filepath.Join(root, "sdk"))
		sort.Slice(vs, func(i, j int) bool { return ver.Compare(vs[i], vs[j]) > 0 })
		for _, v := range vs {
			d := filepath.Join(root, "sdk", v)
			if v[0] < '0' || v[0] > '9' || root == s.At("/usr/share/dotnet") && distro(s).kind != "" {
				continue
			}
			out = append(out, Item{ID: "dotnet-sdk:" + v, Kind: catalog.Runtime, Name: ".NET SDK", Version: v, Source: "standalone", Brand: "dotnet", Path: d, When: modTime(d), Web: "https://dotnet.microsoft.com"})
		}
	}

	java := glob(s.Home, ".jdks", "*")
	java = append(java, glob(s.Home, ".sdkman/candidates/java", "*")...)
	java = append(java, glob(s.At("/Library/Java/JavaVirtualMachines"), "*", "Contents/Home")...)
	java = append(java, glob(s.Home, "Library/Java/JavaVirtualMachines", "*", "Contents/Home")...)
	for _, p := range java {
		if real := sys.Real(p); !seen[real] {
			seen[real] = true
			name := filepath.Base(p)
			if name == "Home" {
				name = filepath.Base(filepath.Dir(filepath.Dir(p)))
			}
			if name == "current" {
				name = filepath.Base(real)
			}
			if b := BrewPrefix(s); b == "" || !sys.Under(real, b) {
				out = append(out, jdk(s, real, name)...)
			}
		}
	}

	if s.On("darwin") {
		out = append(out, commandLineTools(s)...)
	}
	for _, x := range singles {
		p := s.Which(x.cmd)
		if p == "" || claimed(s, p) || x.cmd == "java" && len(java) > 0 {
			continue
		}
		p = sys.Real(p)
		it := Item{ID: "path:" + x.cmd, Kind: catalog.Runtime, Name: x.name, Version: FileVersion(p), Source: "standalone", Brand: x.brand, Path: p, When: modTime(p), Size: fileSize(p), Web: x.web, Tags: x.words}
		if t := catalog.Get(x.cmd); t != nil && t.Kind == catalog.Runtime {
			it.use(t)
		}
		if x.cmd == "go" {
			v, _, _ := strings.Cut(string(readSmall(filepath.Join(filepath.Dir(filepath.Dir(p)), "VERSION"), 4096)), "\n")
			it.Version = strings.TrimPrefix(strings.TrimSpace(v), "go")
			it.Path = filepath.Dir(filepath.Dir(p))
		}
		if x.cmd == "adb" { // its own number is that of the protocol
			headers2(filepath.Join(filepath.Dir(p), "source.properties"), func(k, v string) {
				if k == "Pkg.Revision" {
					it.Version = v
				}
			})
		}
		if u := selfUpdates[x.cmd]; u != "" {
			it.x("selfupdate", u)
		}
		it.x("exe", p)
		if x.ask != "" && !PyLauncher(p) {
			it.x("probe", x.ask)
		}
		out = append(out, it)
	}
	return out
}

// commandLineTools is what Apple offers when Git or a compiler is asked for the
// first time. Until then /usr/bin/git is only a stand-in.
func commandLineTools(s *sys.System) []Item {
	dir := s.At("/Library/Developer/CommandLineTools")
	git := filepath.Join(dir, "usr", "bin", "git")
	if !sys.Exists(git) {
		return nil
	}
	it := Item{ID: "clt:git", Name: "Git", Source: "clt", Path: git, When: modTime(git)}
	it.use(catalog.Get("git"))
	it.fact("Part of", "Apple's Command Line Tools")
	it.x("exe", git)
	it.x("probe", "--version")
	return []Item{it}
}
