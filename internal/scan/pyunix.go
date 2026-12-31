package scan

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"ximium/internal/catalog"
	"ximium/internal/sys"
)

var rePyExe = regexp.MustCompile(`^python(3\.\d+)$`)

// unixPythons lists the copies of Python on Linux and Mac. Several can share
// /usr/bin, so each goes by its program.
func unixPythons(s *sys.System) []pyEnv {
	type place struct{ origin, dir string }
	var places []place
	add := func(origin string, dirs ...string) {
		for _, d := range dirs {
			places = append(places, place{origin, d})
		}
	}
	uvp := first(s.Env("UV_PYTHON_INSTALL_DIR"), filepath.Join(s.Local, "uv", "python"))
	add("uv-python", uvPythons(uvp)...)
	add("pyenv", glob(first(s.Env("PYENV_ROOT"), filepath.Join(s.Home, ".pyenv")), "versions/*")...)
	add("mise", glob(first(s.Env("MISE_DATA_DIR"), filepath.Join(s.Local, "mise")), "installs/python/*")...)
	add("asdf", glob(first(s.Env("ASDF_DATA_DIR"), filepath.Join(s.Home, ".asdf")), "installs/python/*")...)
	for _, base := range []string{s.Home, s.At("/opt"), filepath.Join(s.Home, ".local", "share")} {
		for _, n := range []string{"miniconda3", "anaconda3", "miniforge3", "mambaforge", "micromamba"} {
			add("conda", filepath.Join(base, n))
		}
	}
	if f, err := os.Open(filepath.Join(s.Home, ".conda", "environments.txt")); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if d := strings.TrimSpace(sc.Text()); d != "" {
				add("conda", d)
			}
		}
		f.Close()
	}
	brew := BrewPrefix(s)
	if s.On("darwin") {
		add("python.org", glob(s.At("/Library/Frameworks/Python.framework/Versions"), "3.*")...)
		add("clt", glob(s.At("/Library/Developer/CommandLineTools/Library/Frameworks/Python3.framework/Versions"), "3.*")...)
	} else {
		add("system", s.At("/usr"))
	}
	if brew != "" {
		add("brew", brew)
	}
	add("standalone", s.At("/usr/local"))

	var out []pyEnv
	seen := map[string]bool{}
	for _, p := range places {
		ents, _ := os.ReadDir(filepath.Join(p.dir, "bin"))
		for _, e := range ents {
			m := rePyExe.FindStringSubmatch(e.Name())
			if m == nil {
				continue
			}
			exe := filepath.Join(p.dir, "bin", e.Name())
			real := sys.Real(exe)
			if seen[real] || !sys.Exists(real) {
				continue
			}
			seen[real] = true
			dir := filepath.Dir(filepath.Dir(real))
			if brew != "" && p.origin != "brew" && sys.Under(real, filepath.Join(brew, "Cellar")) {
				continue
			}
			env := pyEnv{dir: dir, origin: p.origin, exe: exe, version: m[1]}
			lib := "python" + m[1]
			switch p.origin {
			case "brew":
				env.sites = []string{filepath.Join(brew, "lib", lib, "site-packages")}
			case "system":
				// What lies in /usr/lib came with the distribution.
				env.sites = []string{s.At("/usr/local/lib", lib, "dist-packages"), s.At("/usr/local/lib", lib, "site-packages"), s.At("/usr/local/lib64", lib, "site-packages")}
			default:
				env.sites = []string{filepath.Join(dir, "lib", lib, "site-packages")}
			}
			if s.On("darwin") {
				env.sites = append(env.sites, filepath.Join(s.Home, "Library", "Python", m[1], "lib", "python", "site-packages"))
			}
			env.sites = append(env.sites, filepath.Join(s.Home, ".local", "lib", lib, "site-packages"))
			env.version = first(exactVersion(s, &env, m[1]), m[1])
			out = append(out, env)
		}
	}
	return out
}

var rePatch = regexp.MustCompile(`(?m)^#define\s+PY_VERSION\s+"([\d.]+)`)

// exactVersion finds the third number of a version without starting Python.
func exactVersion(s *sys.System, e *pyEnv, minor string) string {
	fits := func(v string) string {
		if strings.HasPrefix(v, minor+".") {
			return v
		}
		return ""
	}
	for d, up := e.dir, 0; up < 5 && d != "/"; d, up = filepath.Dir(d), up+1 { // .../versions/3.12.4
		if v := fits(reDigits.FindString(filepath.Base(d))); v != "" {
			return v
		}
	}
	for _, m := range glob(e.dir, "conda-meta", "python-3*.json") {
		if v := fits(reDigits.FindString(filepath.Base(m))); v != "" {
			return v
		}
	}
	if m := rePatch.FindSubmatch(readSmall(filepath.Join(e.dir, "include", "python"+minor, "patchlevel.h"), 1<<20)); m != nil {
		return fits(string(m[1]))
	}
	if v := fits(infoVersion(filepath.Join(e.dir, "Resources", "Info.plist"))); v != "" {
		return v
	}
	if e.origin == "system" {
		d := distro(s)
		for _, n := range []string{"python" + minor, "python3", "python", "python" + strings.ReplaceAll(minor, ".", "")} {
			if v := fits(d.version(n)); v != "" {
				return v
			}
		}
	}
	return ""
}

func infoVersion(file string) string {
	k := plist(readSmall(file, 1<<20))
	return first(k["CFBundleVersion"], k["CFBundleShortVersionString"])
}

// siteScripts is the folder with the commands of a site-packages folder.
func siteScripts(dir string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(dir))), "bin")
}

func scanUnixPython(s *sys.System) []Item {
	var items []Item
	seen := map[string]bool{}
	for _, e := range pythonEnvs(s) {
		n := 0
		var own []Item
		for i, dir := range e.sites {
			real := sys.Real(dir)
			if seen[real] || !sys.IsDir(dir) {
				continue
			}
			seen[real] = true
			scripts := siteScripts(dir)
			if e.origin == "brew" {
				scripts = filepath.Join(BrewPrefix(s), "bin")
			}
			user := i == len(e.sites)-1 || sys.Under(dir, filepath.Join(s.Home, "Library", "Python"))
			own = append(own, sitePackages(dir, func(it *Item) {
				it.x("python", e.exe)
				where := "Python " + e.version
				if user {
					where += ", for this user"
					it.x("user", "1")
				}
				it.fact("Installed in", where)
				if t := catalog.Get(it.Tool); t != nil && sys.Exists(filepath.Join(scripts, t.Bin())) {
					it.x("scripts", scripts)
				}
				if e.origin == "conda" && it.X["installer"] == "conda" {
					it.Source = "conda"
					it.x("condaenv", e.dir)
				}
				if !sys.Writable(dir) {
					it.x("root", "1")
				}
				if sys.Exists(filepath.Join(e.dir, "lib", "python"+majorMinor(e.version), "EXTERNALLY-MANAGED")) {
					it.x("managed", "1") // pip wants to be told that this is on purpose
				}
			})...)
		}
		n = len(own)
		items = append(items, own...)
		if e.origin == "brew" {
			continue // Homebrew has a row for it
		}
		it := Item{ID: "py:" + short(e.exe), Kind: catalog.Runtime, Name: "Python", Version: e.version, Source: e.origin, Path: e.dir, When: modTime(sys.Real(e.exe))}
		it.use(catalog.Get("python"))
		if e.origin == "system" || e.origin == "standalone" {
			it.Path = e.exe
		}
		if base := filepath.Base(filepath.Dir(e.dir)); base == "envs" {
			it.Name = "Python in " + filepath.Base(e.dir)
		}
		it.fact("Packages", strings.TrimPrefix(strconv.Itoa(n), "0"))
		it.x("python", e.exe)
		if e.origin == "uv-python" {
			it.x("pkg", filepath.Base(e.dir))
		}
		items = append(items, it)
	}
	return items
}

// pyScript returns the copy of Python that a script wants, as its first lines
// say, or "" for anything else.
func pyScript(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	b := make([]byte, 512)
	n, _ := f.Read(b)
	line, rest, _ := strings.Cut(string(b[:n]), "\n")
	if !strings.HasPrefix(line, "#!") {
		return ""
	}
	if strings.Contains(line, "python") {
		return strings.TrimSpace(line[2:])
	}
	// A path with a space or of great length goes through sh:
	// '''exec' "/a folder/bin/python" "$0" "$@"
	const by = "'''exec' "
	if _, cmd, ok := strings.Cut(rest, by); ok && strings.HasSuffix(line, "/sh") {
		cmd, _, _ = strings.Cut(cmd, ` "$0"`)
		return strings.Trim(cmd, `"' `)
	}
	return ""
}
