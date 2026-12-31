package scan

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"ximium/internal/catalog"
	"ximium/internal/sys"
)

type pyEnv struct {
	dir     string
	origin  string
	version string
	exe     string   // on Linux and Mac, where one folder can hold several
	sites   []string // and where the packages lie in more than one place
}

// pythonEnvs lists every copy of Python, wherever it came from.
func pythonEnvs(s *sys.System) []pyEnv { return lastPythons.get(s, readPythons) }

func readPythons(s *sys.System) []pyEnv {
	if s.Unix() {
		return unixPythons(s)
	}
	var found []pyEnv
	add := func(origin, version string, dirs ...string) {
		for _, d := range dirs {
			if d != "" {
				found = append(found, pyEnv{dir: filepath.Clean(d), origin: origin, version: version})
			}
		}
	}
	for _, root := range []struct {
		hive string
		view int
	}{{"HKCU", sys.View64}, {"HKLM", sys.View64}, {"HKLM", sys.View32}} {
		for _, company := range s.Reg.Keys(root.hive, `Software\Python`, root.view) {
			if strings.EqualFold(company, "PyLauncher") {
				continue
			}
			for _, tag := range s.Reg.Keys(root.hive, `Software\Python\`+company, root.view) {
				base := `Software\Python\` + company + `\` + tag
				dir := sys.Str(s.Reg.Values(root.hive, base+`\InstallPath`, root.view), "")
				v := sys.Str(s.Reg.Values(root.hive, base, root.view), "Version")
				origin := "python.org"
				switch strings.ToLower(company) {
				case "astral":
					origin = "uv"
				case "continuumanalytics":
					origin = "conda"
				}
				add(origin, v, dir)
			}
		}
	}
	add("python.org", "", glob(s.Local, "Programs", "Python", "Python3*")...)
	add("python.org", "", glob(s.Local, "Python", "pythoncore-*")...)
	add("python.org", "", glob(s.ProgramFiles, "Python3*")...)
	for _, d := range s.DriveList() {
		add("python.org", "", glob(d.Root, "Python3*")...)
	}
	uvp := s.Env("UV_PYTHON_INSTALL_DIR")
	if uvp == "" {
		uvp = filepath.Join(s.Roaming, "uv", "python")
	}
	add("uv-python", "", uvPythons(uvp)...)
	add("pyenv", "", glob(s.Home, ".pyenv", "pyenv-win", "versions", "*")...)
	for _, base := range []string{s.Home, s.ProgramData, s.Local} {
		for _, n := range []string{"miniconda3", "anaconda3", "miniforge3", "mambaforge", "Miniconda3", "Anaconda3"} {
			add("conda", "", filepath.Join(base, n))
		}
	}
	if f, err := os.Open(filepath.Join(s.Home, ".conda", "environments.txt")); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			add("conda", "", strings.TrimSpace(sc.Text()))
		}
		f.Close()
	}
	byDir := map[string]pyEnv{}
	var dirs []string
	for _, e := range found {
		if !sys.Exists(filepath.Join(e.dir, "python.exe")) {
			continue
		}
		if _, ok := byDir[e.dir]; !ok {
			byDir[e.dir] = e
			dirs = append(dirs, e.dir)
		}
	}
	var out []pyEnv
	for _, d := range uniqueDirs(dirs) {
		out = append(out, byDir[d])
	}
	return out
}

// pyScripts are the folders pip puts commands in. What lies there belongs to
// a package that is in the list already.
func pyScripts(s *sys.System) []string {
	var out []string
	if s.Unix() { // where these folders are shared with everything else
		for _, e := range pythonEnvs(s) {
			if e.origin != "system" && e.origin != "standalone" && e.origin != "brew" {
				out = append(out, filepath.Join(e.dir, "bin"))
			}
		}
		return out
	}
	for _, e := range pythonEnvs(s) {
		out = append(out, filepath.Join(e.dir, "Scripts"))
	}
	out = append(out, glob(s.Roaming, "Python", "Python3*", "Scripts")...)
	return append(out, glob(s.Local, "Packages", "PythonSoftwareFoundation.Python.*", "LocalCache", "local-packages", "Python3*", "Scripts")...)
}

// PyLauncher reports whether a program is one of the small files pip and uv
// make for a command written in Python. Starting one, even to ask for its
// version, loads Python and all that the command imports.
func PyLauncher(exe string) bool {
	if pyScript(exe) != "" {
		return true
	}
	if st, err := os.Stat(exe); err != nil || st.Size() > 2<<20 {
		return false
	}
	if bytes.Contains(readSmall(exe, 2<<20), []byte("__main__.py")) {
		return true
	}
	stem := strings.TrimSuffix(exe, filepath.Ext(exe))
	return sys.Exists(stem + "-script.py")
}

// packageVersion reads the version of the package that a command in a Scripts
// folder belongs to.
func packageVersion(s *sys.System, exe string, names []string) string {
	for _, d := range subdirs(s.PySite(filepath.Dir(filepath.Dir(exe)))) {
		stem, ok := strings.CutSuffix(d, ".dist-info")
		n, v, _ := strings.Cut(stem, "-")
		if ok && slices.Contains(names, catalog.NormPip(n)) {
			return v
		}
	}
	return ""
}

var reDigits = regexp.MustCompile(`\d+(\.\d+)+`)

func (e pyEnv) guessVersion() string {
	// conda and uv keep the exact version in a file; python.org only in the
	// name of the runtime DLL, so fall back to major.minor.
	for _, m := range glob(e.dir, "conda-meta", "python-3*.json") {
		if v := reDigits.FindString(filepath.Base(m)); v != "" {
			return v
		}
	}
	if v := reDigits.FindString(filepath.Base(e.dir)); strings.Count(v, ".") == 2 {
		return v
	}
	if e.version != "" {
		return e.version
	}
	best := ""
	for _, m := range glob(e.dir, "python3*.dll") {
		d := strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(filepath.Base(m)), "python3"), ".dll")
		if _, err := strconv.Atoi(d); err == nil && len(d) > 0 {
			best = "3." + d
		}
	}
	return best
}

func scanPython(_ context.Context, s *sys.System) ([]Item, error) {
	if s.Unix() {
		return scanUnixPython(s), nil
	}
	envs := pythonEnvs(s)
	uninst := map[string]regEntry{}
	for _, e := range uninstallEntries(s) {
		if m := rePyBundle.FindStringSubmatch(e.name); m != nil {
			uninst[m[1]] = e
		}
	}
	type site struct{ dir, exe, env, origin string }
	var sites []site
	var items []Item
	for _, e := range envs {
		exe := filepath.Join(e.dir, "python.exe")
		v := e.guessVersion()
		sites = append(sites, site{filepath.Join(e.dir, "Lib", "site-packages"), exe, "Python " + v, e.origin})
		if mm := majorMinor(v); mm != "" {
			tag := "Python" + strings.ReplaceAll(mm, ".", "")
			sites = append(sites, site{filepath.Join(s.Roaming, "Python", tag, "site-packages"), exe, "Python " + v, e.origin})
		}
		it := Item{ID: "py:" + short(e.dir), Kind: catalog.Runtime, Name: "Python", Version: v, Source: e.origin, Path: e.dir, When: modTime(exe)}
		it.use(catalog.Get("python"))
		if base := filepath.Base(filepath.Dir(e.dir)); base == "envs" {
			it.Name = "Python in " + filepath.Base(e.dir)
		}
		n := 0
		for _, d := range subdirs(filepath.Join(e.dir, "Lib", "site-packages")) {
			if strings.HasSuffix(d, ".dist-info") {
				n++
			}
		}
		it.fact("Packages", strings.TrimPrefix(strconv.Itoa(n), "0"))
		it.x("python", exe)
		if e.origin == "uv-python" {
			it.x("pkg", filepath.Base(e.dir))
		}
		if u, ok := uninst[v]; ok && e.origin == "python.org" {
			it.x("uninstall", u.uninstall)
			it.x("quiet", u.quiet)
			it.Size = u.size
		}
		items = append(items, it)
	}
	// Python from the Microsoft Store keeps packages in its own data folder.
	for _, d := range glob(s.Local, "Packages", "PythonSoftwareFoundation.Python.*", "LocalCache", "local-packages", "Python3*", "site-packages") {
		mm := reDigits.FindString(d[strings.Index(d, "PythonSoftwareFoundation"):])
		exe := filepath.Join(s.Local, "Microsoft", "WindowsApps", "python"+mm+".exe")
		sites = append(sites, site{d, exe, "Python " + mm + " (Store)", "store"})
	}
	seen := map[string]bool{}
	var uniq []site
	for _, st := range sites {
		k := strings.ToLower(st.dir)
		if !seen[k] && sys.IsDir(st.dir) {
			seen[k] = true
			uniq = append(uniq, st)
		}
	}
	for _, st := range uniq {
		scripts := filepath.Join(filepath.Dir(st.dir), "Scripts")
		if strings.EqualFold(filepath.Base(filepath.Dir(st.dir)), "Lib") {
			scripts = filepath.Join(filepath.Dir(filepath.Dir(st.dir)), "Scripts")
		}
		items = append(items, sitePackages(st.dir, func(it *Item) {
			it.x("python", st.exe)
			it.fact("Installed in", st.env)
			if t := catalog.Get(it.Tool); t != nil && sys.Exists(filepath.Join(scripts, t.Bin()+".exe")) {
				it.x("scripts", scripts)
			}
			if st.origin == "conda" && it.X["installer"] == "conda" {
				it.Source = "conda"
				it.x("condaenv", filepath.Dir(st.exe))
			}
		})...)
	}
	return items, nil
}

func majorMinor(v string) string {
	p := strings.SplitN(v, ".", 3)
	if len(p) < 2 {
		return ""
	}
	return p[0] + "." + p[1]
}

// sitePackages lists the packages in one site-packages folder.
func sitePackages(dir string, finish func(*Item)) []Item {
	var infos []string
	for _, d := range subdirs(dir) {
		if strings.HasSuffix(d, ".dist-info") || strings.HasSuffix(d, ".egg-info") {
			infos = append(infos, d)
		}
	}
	root := short(dir)
	return gather(infos, func(d string) []Item {
		info := filepath.Join(dir, d)
		stem := strings.TrimSuffix(strings.TrimSuffix(d, ".dist-info"), ".egg-info")
		name, version, _ := strings.Cut(stem, "-")
		it := Item{Kind: catalog.Package, Name: name, Version: version, Source: "pip", When: modTime(info), Path: info}
		meta := filepath.Join(info, "METADATA")
		if strings.HasSuffix(d, ".egg-info") {
			meta = filepath.Join(info, "PKG-INFO")
		}
		headers(meta, func(k, v string) {
			switch k {
			case "Name":
				it.Name = v
			case "Version":
				it.Version = v
			case "Summary":
				if v != "UNKNOWN" {
					it.Blurb = oneLine(v)
				}
			case "Home-page":
				if it.Web == "" {
					it.Web = webURL(v)
				}
			case "Project-URL":
				label, u, _ := strings.Cut(v, ",")
				l := strings.ToLower(label)
				if it.Web == "" || strings.Contains(l, "home") {
					if w := webURL(u); w != "" {
						it.Web = w
					}
				}
			case "License-Expression":
				it.fact("Licence", v)
			}
		})
		if it.Version == "" {
			return nil
		}
		it.ID = "pip:" + root + ":" + catalog.NormPip(it.Name)
		it.x("pkg", it.Name)
		if b := readSmall(filepath.Join(info, "INSTALLER"), 200); b != nil {
			it.x("installer", strings.TrimSpace(string(b)))
		}
		// pip and uv leave this marker only for what was asked for by name.
		if in := it.X["installer"]; in == "pip" || in == "uv" {
			it.Dep = !sys.Exists(filepath.Join(info, "REQUESTED"))
		}
		if n := catalog.NormPip(it.Name); n == "pip" || n == "setuptools" || n == "wheel" {
			it.Dep = true
		}
		// PyPI does not have these builds: an update would swap a CUDA torch for
		// the plain one, or somebody's own project for a stranger's.
		if _, build, ok := strings.Cut(it.Version, "+"); ok {
			it.x("pinned", "build")
			it.fact("Build", build)
		}
		var from struct{ URL string }
		if b := readSmall(filepath.Join(info, "direct_url.json"), 1<<16); b != nil && json.Unmarshal(b, &from) == nil && from.URL != "" {
			it.x("pinned", "url")
			it.fact("Installed from", strings.TrimPrefix(strings.TrimPrefix(from.URL, "file:///"), "git+"))
		}
		it.Size = recordSize(filepath.Join(info, "RECORD"))
		if t := catalog.Pip(it.Name); t != nil && !it.Dep {
			it.use(t)
			it.Tags += " " + it.Name
			it.Name = t.Name
		}
		if finish != nil {
			finish(&it)
		}
		return []Item{it}
	})
}

// recordSize adds up the file sizes pip wrote down when it installed.
func recordSize(path string) int64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	var sum int64
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if i := strings.LastIndexByte(line, ','); i >= 0 {
			if n, err := strconv.ParseInt(line[i+1:], 10, 64); err == nil {
				sum += n
			}
		}
	}
	return sum
}

// uvPythons lists the copies of Python uv has fetched. "cpython-3.13-..." is
// only a link to the newest one of them.
func uvPythons(dir string) []string {
	return slices.DeleteFunc(glob(dir, "cpython-*"), func(d string) bool {
		return !sys.SamePath(filepath.Base(sys.Real(d)), filepath.Base(d))
	})
}

// UVTools is where uv keeps the tools it installed.
func UVTools(s *sys.System) string {
	if d := s.Env("UV_TOOL_DIR"); d != "" {
		return d
	}
	if s.Unix() {
		return filepath.Join(s.Local, "uv", "tools")
	}
	return filepath.Join(s.Roaming, "uv", "tools")
}

func pipxDirs(s *sys.System) []string {
	if d := s.Env("PIPX_HOME"); d != "" {
		return []string{filepath.Join(d, "venvs")}
	}
	if s.Unix() {
		return []string{filepath.Join(s.Local, "pipx", "venvs"), filepath.Join(s.Home, ".local", "pipx", "venvs"), filepath.Join(s.Roaming, "pipx", "venvs")}
	}
	return []string{filepath.Join(s.Home, "pipx", "venvs"), filepath.Join(s.Local, "pipx", "pipx", "venvs"), filepath.Join(s.Local, "pipx", "venvs")}
}

// scanPyTools finds command-line tools that uv and pipx keep in their own
// environments.
func scanPyTools(_ context.Context, s *sys.System) ([]Item, error) {
	type job struct{ dir, name, manager string }
	var jobs []job
	td := UVTools(s)
	for _, n := range subdirs(td) {
		if sys.Exists(filepath.Join(td, n, "uv-receipt.toml")) {
			jobs = append(jobs, job{filepath.Join(td, n), n, "uv"})
		}
	}
	for _, pd := range uniqueDirs(pipxDirs(s)) {
		for _, n := range subdirs(pd) {
			jobs = append(jobs, job{filepath.Join(pd, n), n, "pipx"})
		}
	}
	return gather(jobs, func(j job) []Item {
		norm := catalog.NormPip(j.name)
		it := Item{ID: j.manager + ":" + norm, Kind: catalog.Package, Name: j.name, Source: j.manager, Path: j.dir, When: modTime(j.dir)}
		var size int64
		for _, p := range sitePackages(s.PySite(j.dir), nil) {
			size += p.Size
			if catalog.NormPip(p.X["pkg"]) == norm {
				it.Name, it.Version, it.Blurb, it.Web = p.X["pkg"], p.Version, p.Blurb, p.Web
			}
		}
		if it.Version == "" {
			return nil // a half-finished install
		}
		it.Size = size
		if t := catalog.Pip(j.name); t != nil {
			it.use(t)
			it.Name = t.Name
			it.Tags += " " + j.name
		}
		it.x("pkg", j.name)
		it.x("python", filepath.Join(s.PyBin(j.dir), s.Exe("python")))
		it.x("scripts", s.PyBin(j.dir))
		if v := venvVersion(j.dir); v != "" {
			it.fact("Python", v)
		}
		return []Item{it}
	}), nil
}

// venvVersion reads the Python version out of pyvenv.cfg.
func venvVersion(dir string) string {
	return reDigits.FindString(venvSays(dir, "version", "version_info"))
}

// VenvHome is the folder with the Python that an environment was made from.
func VenvHome(dir string) string { return venvSays(dir, "home") }

func venvSays(dir string, keys ...string) string {
	for _, line := range strings.Split(string(readSmall(filepath.Join(dir, "pyvenv.cfg"), 64<<10)), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok && slices.Contains(keys, strings.TrimSpace(k)) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func joinSome(ss []string, n int) string {
	sort.Strings(ss)
	if len(ss) > n {
		return strings.Join(ss[:n], ", ") + " and " + strconv.Itoa(len(ss)-n) + " more"
	}
	return strings.Join(ss, ", ")
}
