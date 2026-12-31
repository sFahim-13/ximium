package scan

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"ximium/internal/catalog"
	"ximium/internal/sys"
	"ximium/internal/ver"
)

// BrewPrefix returns the folder of Homebrew, or "" where there is none.
func BrewPrefix(s *sys.System) string {
	if !s.Unix() {
		return ""
	}
	for _, d := range []string{s.Env("HOMEBREW_PREFIX"), s.At("/opt/homebrew"), s.At("/usr/local"), s.At("/home/linuxbrew/.linuxbrew"), filepath.Join(s.Home, ".linuxbrew")} {
		if d != "" && sys.Exists(filepath.Join(d, "bin", "brew")) {
			return d
		}
	}
	return ""
}

var (
	reRubyDesc = regexp.MustCompile(`(?m)^\s*desc\s+"((?:[^"\\]|\\.)*)"`)
	reRubyHome = regexp.MustCompile(`(?m)^\s*homepage\s+"([^"]+)"`)
	reRubyName = regexp.MustCompile(`(?m)^\s*name\s+"([^"]+)"`)
)

func rubyText(re *regexp.Regexp, b []byte) string {
	if m := re.FindSubmatch(b); m != nil {
		return strings.ReplaceAll(string(m[1]), `\"`, `"`)
	}
	return ""
}

// scanBrew lists what Homebrew installed. An app on a Mac that came through it
// is left to the source for apps, which shows its picture.
func scanBrew(_ context.Context, s *sys.System) ([]Item, error) {
	root := BrewPrefix(s)
	if root == "" {
		return nil, nil
	}
	cellar := filepath.Join(root, "Cellar")
	out := gather(subdirs(cellar), func(n string) []Item {
		dir := filepath.Join(cellar, n)
		v := ""
		if to, err := os.Readlink(filepath.Join(root, "opt", n)); err == nil {
			v = filepath.Base(to) // ../Cellar/git/2.52.0
		}
		if v == "" || !sys.IsDir(filepath.Join(dir, v)) {
			vs := subdirs(dir)
			if len(vs) == 0 {
				return nil
			}
			sort.Slice(vs, func(i, j int) bool { return ver.Compare(vs[i], vs[j]) > 0 })
			v = vs[0]
		}
		keg := filepath.Join(dir, v)
		var got struct {
			Asked  *bool   `json:"installed_on_request"`
			Time   float64 `json:"time"`
			Source struct {
				Tap string `json:"tap"`
			} `json:"source"`
		}
		readJSON(filepath.Join(keg, "INSTALL_RECEIPT.json"), &got)
		plain, _, _ := strings.Cut(v, "_") // 8.0_1 is the second build of 8.0
		it := Item{ID: "brew:" + n, Kind: catalog.Package, Name: n, Version: plain, Source: "brew", Path: keg, When: int64(got.Time), Dep: got.Asked != nil && !*got.Asked}
		if it.When == 0 {
			it.When = modTime(keg)
		}
		if b := readSmall(filepath.Join(keg, ".brew", n+".rb"), 1<<20); b != nil {
			it.Blurb, it.Web = oneLine(rubyText(reRubyDesc, b)), webURL(rubyText(reRubyHome, b))
		}
		if t := got.Source.Tap; t != "" && t != "homebrew/core" {
			it.fact("From", t)
			it.x("tap", t)
		}
		it.x("pkg", n)
		it.x("full", v)
		for _, r := range pkgRuntimes {
			if name, _, _ := strings.Cut(n, "@"); r.re.MatchString(name) {
				it.Kind, it.Brand = catalog.Runtime, r.brand
				break
			}
		}
		t := catalog.Named(n)
		if strings.HasPrefix(n, "python@") {
			t = catalog.Get("python")
			if exe := filepath.Join(keg, "bin", "python"+n[len("python@"):]); sys.Exists(exe) {
				it.x("exe", exe)
				it.x("python", exe)
			}
		}
		if t != nil {
			dep := it.Dep && t.Kind == catalog.Runtime // Node.js that another formula wanted
			it.use(t)
			it.Name, it.Dep = t.Name, dep
			if t.ID == "docker" {
				it.Name = "Docker CLI"
				it.Tool, it.Kind = "", catalog.Runtime // the program that runs containers is another
			}
			it.Tags += " " + n
			for _, c := range t.Commands() {
				if p := filepath.Join(keg, "bin", c); it.X["exe"] == "" && sys.Exists(p) {
					it.x("exe", p)
				}
			}
		}
		if sys.Exists(filepath.Join(keg, "homebrew.mxcl."+n+".plist")) || sys.Exists(filepath.Join(keg, "homebrew."+n+".service")) {
			it.x("service", "1")
		}
		return []Item{it}
	})
	apps := caskApps(s)
	for _, n := range subdirs(filepath.Join(root, "Caskroom")) {
		c := readCask(root, n)
		if c == nil || len(apps[n]) > 0 {
			continue
		}
		it := Item{ID: "cask:" + n, Kind: catalog.Package, Name: first(c.name, n), Version: c.version, Blurb: c.about, Web: c.web, Source: "cask", Path: filepath.Join(root, "Caskroom", n), When: modTime(filepath.Join(root, "Caskroom", n))}
		it.x("pkg", n)
		if t := catalog.Named(n); t != nil {
			it.use(t)
			it.Name = t.Name
			it.Tags += " " + n
			for _, cmd := range t.Commands() {
				if p := filepath.Join(root, "bin", cmd); it.X["exe"] == "" && sys.Exists(p) {
					it.x("exe", sys.Real(p))
				}
			}
		}
		out = append(out, it)
	}
	return out, nil
}

type cask struct{ name, version, about, web string }

// readCask reads what Homebrew noted when it installed a cask.
func readCask(root, token string) *cask {
	dir := filepath.Join(root, "Caskroom", token)
	c := &cask{}
	for _, v := range subdirs(dir) {
		if v != ".metadata" && (c.version == "" || ver.Compare(v, c.version) > 0) {
			c.version = v
		}
	}
	if c.version == "" || c.version[0] == '.' {
		return nil
	}
	notes := glob(dir, ".metadata", c.version, "*", "Casks", token+".*")
	c.version, _, _ = strings.Cut(c.version, ",") // 0.4.32,3 says which build it is
	if len(notes) == 0 {
		return c
	}
	sort.Strings(notes)
	b := readSmall(notes[len(notes)-1], 4<<20)
	if strings.HasSuffix(notes[len(notes)-1], ".json") {
		var j struct {
			Name []string `json:"name"`
			Desc string   `json:"desc"`
			Home string   `json:"homepage"`
		}
		if json.Unmarshal(b, &j) == nil {
			c.about, c.web = oneLine(j.Desc), webURL(j.Home)
			if len(j.Name) > 0 {
				c.name = j.Name[0]
			}
		}
		return c
	}
	c.name, c.about, c.web = rubyText(reRubyName, b), oneLine(rubyText(reRubyDesc, b)), webURL(rubyText(reRubyHome, b))
	return c
}

// caskApps finds the apps that casks brought. Homebrew moves an app to its
// place and leaves a link to it behind.
func caskApps(s *sys.System) map[string][]string {
	root := BrewPrefix(s)
	out := map[string][]string{}
	if root == "" || !s.On("darwin") {
		return out
	}
	for _, l := range glob(root, "Caskroom", "*", "*", "*.app") {
		if to, err := os.Readlink(l); err == nil && sys.IsDir(to) {
			token := filepath.Base(filepath.Dir(filepath.Dir(l)))
			out[token] = append(out[token], filepath.Clean(to))
		}
	}
	return out
}
