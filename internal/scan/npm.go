package scan

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"ximium/internal/catalog"
	"ximium/internal/sys"
)

type npmRoot struct {
	dir     string // a node_modules folder
	manager string // npm, pnpm, bun, yarn, volta
	listed  bool   // package.json next to it names what the user asked for
}

type packageJSON struct {
	Name         string            `json:"name"`
	Version      string            `json:"version"`
	Description  string            `json:"description"`
	Homepage     any               `json:"homepage"`
	Repository   any               `json:"repository"`
	License      any               `json:"license"`
	Bin          any               `json:"bin"`
	Dependencies map[string]string `json:"dependencies"`
}

func (p *packageJSON) web() string {
	if s, ok := p.Homepage.(string); ok {
		if u := webURL(s); u != "" {
			return strings.TrimSuffix(u, "#readme")
		}
	}
	switch r := p.Repository.(type) {
	case string:
		return webURL(r)
	case map[string]any:
		s, _ := r["url"].(string)
		return webURL(s)
	}
	return ""
}

// bins maps command names to scripts inside the package.
func (p *packageJSON) bins() map[string]string {
	switch b := p.Bin.(type) {
	case string:
		n := p.Name
		if i := strings.LastIndexByte(n, '/'); i >= 0 {
			n = n[i+1:]
		}
		return map[string]string{n: b}
	case map[string]any:
		out := map[string]string{}
		for k, v := range b {
			if s, ok := v.(string); ok {
				out[k] = s
			}
		}
		return out
	}
	return nil
}

// NpmPrefix returns the folder npm installs global packages under, going by
// the same places in the same order as npm itself.
func NpmPrefix(s *sys.System) string {
	if p := first(s.Env("NPM_CONFIG_PREFIX"), s.Env("npm_config_prefix")); p != "" {
		return filepath.Clean(p)
	}
	if p := npmrcPrefix(s, filepath.Join(s.Home, ".npmrc")); p != "" {
		return p
	}
	if s.Unix() {
		return unixNpmPrefix(s)
	}
	usual := filepath.Join(s.Roaming, "npm")
	if node := s.Which("node"); node != "" {
		// The Node.js installer points npm at the usual folder. Copies from a
		// version manager say nothing, and npm then uses its own folder.
		dir := filepath.Dir(node)
		if npm := filepath.Join(dir, "node_modules", "npm"); sys.IsDir(npm) {
			if p := npmrcPrefix(s, filepath.Join(npm, "npmrc")); p != "" {
				return p
			}
			return dir
		}
	}
	return usual
}

// unixNpmPrefix is the folder above bin/node, unless whoever packed npm says
// otherwise.
func unixNpmPrefix(s *sys.System) string {
	node := s.Which("node")
	if node == "" {
		return s.At("/usr/local")
	}
	at, real := filepath.Dir(filepath.Dir(node)), filepath.Dir(filepath.Dir(sys.Real(node)))
	for _, d := range []string{at, real} {
		if p := npmrcPrefix(s, filepath.Join(d, "lib", "node_modules", "npm", "npmrc")); p != "" {
			return p // Homebrew
		}
	}
	if real == s.At("/usr") && sys.IsDir(s.At("/usr/share/nodejs/npm")) {
		return s.At("/usr/local") // the npm of Debian leaves /usr alone
	}
	return real
}

// GlobalModules is where npm keeps global packages below its prefix.
func GlobalModules(s *sys.System, prefix string) string {
	if s.Unix() {
		return filepath.Join(prefix, "lib", "node_modules")
	}
	return filepath.Join(prefix, "node_modules")
}

func npmrcPrefix(s *sys.System, file string) string {
	for _, line := range strings.Split(string(readSmall(file, 1<<20)), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) != "prefix" {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		v = strings.NewReplacer("${APPDATA}", s.Roaming, "${LOCALAPPDATA}", s.Local, "${USERPROFILE}", s.Home, "${HOME}", s.Home).Replace(v)
		if strings.HasPrefix(v, "~") {
			v = s.Home + v[1:]
		}
		if v != "" {
			return filepath.Clean(filepath.FromSlash(v))
		}
	}
	return ""
}

func npmRoots(s *sys.System) []npmRoot {
	var roots []npmRoot
	add := func(manager string, listed bool, dirs ...string) {
		for _, d := range dirs {
			roots = append(roots, npmRoot{d, manager, listed})
		}
	}
	if s.Unix() {
		unixNpmRoots(s, add)
		return sortRoots(roots)
	}
	add("npm", false, filepath.Join(NpmPrefix(s), "node_modules"), filepath.Join(s.Roaming, "npm", "node_modules"))
	if n := s.Which("node"); n != "" {
		add("npm", false, filepath.Join(filepath.Dir(n), "node_modules"))
	}
	add("npm", false, filepath.Join(s.ProgramFiles, "nodejs", "node_modules"))
	for _, h := range []string{s.Env("NVM_HOME"), filepath.Join(s.Roaming, "nvm"), filepath.Join(s.Local, "nvm")} {
		if h != "" {
			add("npm", false, glob(h, "v*", "node_modules")...)
		}
	}
	for _, h := range []string{s.Env("FNM_DIR"), filepath.Join(s.Roaming, "fnm"), filepath.Join(s.Local, "fnm")} {
		if h != "" {
			add("npm", false, glob(h, "node-versions", "*", "installation", "node_modules")...)
		}
	}
	add("volta", false, glob(s.Local, "Volta", "tools", "image", "packages", "*", "node_modules")...)
	add("volta", false, glob(s.Local, "Volta", "tools", "image", "packages", "@*", "*", "node_modules")...)
	ph := s.Env("PNPM_HOME")
	if ph == "" {
		ph = filepath.Join(s.Local, "pnpm")
	}
	add("pnpm", false, glob(ph, "global", "*", "node_modules")...)
	bh := s.Env("BUN_INSTALL")
	if bh == "" {
		bh = filepath.Join(s.Home, ".bun")
	}
	add("bun", true, filepath.Join(bh, "install", "global", "node_modules"))
	add("yarn", true, filepath.Join(s.Local, "Yarn", "Data", "global", "node_modules"))
	return sortRoots(roots)
}

// unixNpmRoots adds the folders with global packages on Linux and Mac.
func unixNpmRoots(s *sys.System, add func(manager string, listed bool, dirs ...string)) {
	const lib = "lib/node_modules"
	add("npm", false, GlobalModules(s, NpmPrefix(s)))
	for _, d := range nodeDirs(s) {
		add(d.packages, false, glob(d.pattern, lib)...)
	}
	for _, d := range []string{s.At("/usr/local"), s.At("/usr"), s.At("/opt/homebrew"), s.At("/home/linuxbrew/.linuxbrew"), filepath.Join(s.Home, ".npm-global"), filepath.Join(s.Home, ".local")} {
		add("npm", false, filepath.Join(d, lib))
	}
	volta := first(s.Env("VOLTA_HOME"), filepath.Join(s.Home, ".volta"))
	add("volta", false, glob(volta, "tools/image/packages/*", lib)...)
	add("volta", false, glob(volta, "tools/image/packages/@*/*", lib)...)
	pnpm := filepath.Join(s.Local, "pnpm")
	if s.On("darwin") {
		pnpm = filepath.Join(s.Home, "Library", "pnpm")
	}
	add("pnpm", false, glob(first(s.Env("PNPM_HOME"), pnpm), "global/*/node_modules")...)
	add("bun", true, filepath.Join(first(s.Env("BUN_INSTALL"), filepath.Join(s.Home, ".bun")), "install/global/node_modules"))
	add("yarn", true, filepath.Join(s.Home, ".config/yarn/global/node_modules"))
}

// nodeDir is where a version manager keeps copies of Node.js.
type nodeDir struct {
	source   string
	pattern  string // of the folders that hold bin and lib
	packages string // who to ask for updates of what is installed there
}

func nodeDirs(s *sys.System) []nodeDir {
	fnm := filepath.Join(s.Local, "fnm")
	if s.On("darwin") && sys.IsDir(filepath.Join(s.Roaming, "fnm")) {
		fnm = filepath.Join(s.Roaming, "fnm")
	}
	return []nodeDir{
		{"nvm", filepath.Join(first(s.Env("NVM_DIR"), filepath.Join(s.Home, ".nvm")), "versions/node/*"), "npm"},
		{"fnm", filepath.Join(first(s.Env("FNM_DIR"), fnm), "node-versions/*/installation"), "npm"},
		{"volta", filepath.Join(first(s.Env("VOLTA_HOME"), filepath.Join(s.Home, ".volta")), "tools/image/node/*"), "volta"},
		{"mise", filepath.Join(first(s.Env("MISE_DATA_DIR"), filepath.Join(s.Local, "mise")), "installs/node/*"), "npm"},
		{"asdf", filepath.Join(first(s.Env("ASDF_DATA_DIR"), filepath.Join(s.Home, ".asdf")), "installs/nodejs/*"), "npm"},
	}
}

func sortRoots(roots []npmRoot) []npmRoot {
	byDir := map[string]npmRoot{}
	var dirs []string
	for _, r := range roots {
		if _, ok := byDir[r.dir]; !ok {
			byDir[r.dir] = r
			dirs = append(dirs, r.dir)
		}
	}
	var out []npmRoot
	for _, d := range uniqueDirs(dirs) {
		out = append(out, byDir[d])
	}
	return out
}

func scanNpm(_ context.Context, s *sys.System) ([]Item, error) {
	type job struct {
		root npmRoot
		name string
	}
	var jobs []job
	for _, r := range npmRoots(s) {
		var names []string
		if r.listed {
			var p packageJSON
			if readJSON(filepath.Join(filepath.Dir(r.dir), "package.json"), &p) {
				for n := range p.Dependencies {
					names = append(names, n)
				}
			}
		} else {
			for _, n := range subdirs(r.dir) {
				if strings.HasPrefix(n, ".") {
					continue
				}
				if strings.HasPrefix(n, "@") {
					for _, m := range subdirs(filepath.Join(r.dir, n)) {
						if !strings.HasPrefix(m, ".") {
							names = append(names, n+"/"+m)
						}
					}
					continue
				}
				names = append(names, n)
			}
		}
		for _, n := range names {
			jobs = append(jobs, job{r, n})
		}
	}
	return gather(jobs, func(j job) []Item {
		dir := filepath.Join(j.root.dir, filepath.FromSlash(j.name))
		var p packageJSON
		if !readJSON(filepath.Join(dir, "package.json"), &p) || p.Version == "" {
			return nil
		}
		it := Item{
			ID: "npm:" + short(j.root.dir) + ":" + j.name, Kind: catalog.Package, Name: j.name, Version: p.Version,
			Blurb: oneLine(p.Description), Source: j.root.manager, Path: dir, When: modTime(dir), Web: p.web(),
			Dep: j.name == "npm" || j.name == "corepack",
		}
		if t := catalog.Npm(j.name); t != nil {
			it.use(t)
			it.Name = t.Name
			it.Tags += " " + j.name
		}
		it.x("pkg", j.name)
		it.x("prefix", filepath.Dir(j.root.dir))
		if s.Unix() && j.root.manager == "npm" { // below lib
			it.x("prefix", filepath.Dir(filepath.Dir(j.root.dir)))
			if !sys.Writable(j.root.dir) {
				it.x("root", "1")
			}
		}
		if to, err := os.Readlink(dir); err == nil && j.root.manager == "npm" {
			it.x("pinned", "link") // "npm link": an update would replace the link
			it.fact("Linked to", to)
		}
		if b, err := json.Marshal(p.bins()); err == nil && len(p.bins()) > 0 {
			it.x("bins", string(b))
			var cmds []string
			for k := range p.bins() {
				cmds = append(cmds, k)
			}
			it.fact("Commands", joinSome(cmds, 4))
		}
		if l, ok := p.License.(string); ok {
			it.fact("Licence", l)
		}
		return []Item{it}
	}), nil
}

func watchNpm(s *sys.System) []string {
	var out []string
	for _, r := range npmRoots(s) {
		out = append(out, r.dir)
	}
	// The folder may not exist until the first global install.
	if s.Unix() {
		return append(out, filepath.Join(NpmPrefix(s), "lib"))
	}
	return append(out, NpmPrefix(s))
}
