//go:build !windows

package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"ximium/internal/catalog"
	"ximium/internal/docker"
	"ximium/internal/proc"
	"ximium/internal/scan"
	"ximium/internal/shell"
	"ximium/internal/sys"
	"ximium/internal/tasks"
)

// This file is what the rest of the app calls on Linux and Mac where Windows
// has ways of its own. windows.go holds the other side.

type work = func(ctx context.Context, r *tasks.Run) error

// unixPlan adds what has to happen besides the install itself.
func (a *App) unixPlan(t *catalog.Tool, m catalog.Method, p *Plan) {
	switch m.Via {
	case "brew":
		if a.brew() == "" {
			p.Steps, p.Ask = append(p.Steps, "Install Homebrew. Its own installer runs in the Terminal and asks for your password"), true
		}
	case "script":
		p.Steps, p.Ask = append(p.Steps, "Open Homebrew's own installer in the Terminal, where it asks for your password"), true
	case "clt":
		p.Steps, p.Ask = append(p.Steps, "Have macOS install its Command Line Tools, about 1 GB. A window of macOS asks you first"), true
	case "docker":
		if a.Sys.On("linux") {
			a.enginePlan(p)
		}
	case "system":
		if t.ID == "docker" {
			a.enginePlan(p)
		}
		_, exe := a.distroTool()
		if exe == "" {
			p.Stop = "Ximium does not know how to install packages on this distribution"
		} else if a.Sys.Here() && !isAdmin() && a.Sys.Which("pkexec") == "" {
			p.Stop = "This needs administrator rights, and pkexec is missing here. In a terminal it is: sudo " + filepath.Base(exe) + " install " + strings.Join(a.picked(m.Pkg), " ")
		}
	}
}

// enginePlan is honest about what it means to use Docker on Linux.
func (a *App) enginePlan(p *Plan) {
	if docker.Up(a.ctx) {
		return
	}
	if a.dockerd() == "" {
		p.Steps = append(p.Steps, "Install Docker from the packages of your system, which asks for your password")
	} else {
		p.Steps = append(p.Steps, "Start Docker, which asks for your password")
	}
	p.Steps = append(p.Steps, "Let your account use Docker. Whatever runs as you can then do anything on this computer, just like an administrator")
	p.Ask = true
}

func (a *App) dockerd() string {
	for _, d := range []string{"/usr/bin", "/usr/sbin", "/usr/local/bin", "/snap/bin"} {
		if p := a.Sys.At(d, "dockerd"); sys.Exists(p) {
			return p
		}
	}
	return a.Sys.Which("dockerd")
}

// unixInstall installs a tool in one of the ways that only Linux and Mac have.
func (a *App) unixInstall(ctx context.Context, r *tasks.Run, t *catalog.Tool, m catalog.Method) error {
	switch m.Via {
	case "cask", "github", "vscode":
		return a.putTool(ctx, r, t, m)
	case "node":
		return a.installNode(ctx, r, "")
	case "python":
		if err := a.needUV(ctx, r); err != nil {
			return err
		}
		r.Step("Installing Python %s", m.Pkg)
		return a.uvRun(ctx, r, "python", "install", m.Pkg)
	case "system":
		if t.ID == "docker" {
			err := a.dockerEngine(ctx, r)
			if err == errLogin {
				r.Note("Log out and in again once, so that your account may use Docker.", nil)
				return nil
			}
			return err
		}
		r.Step("Installing %s", t.Name)
		pkgs := a.picked(m.Pkg)
		if len(pkgs) == 0 {
			return errors.New("Ximium does not know how to install packages on this distribution")
		}
		return a.distroRun(ctx, r, "install", pkgs...)
	case "brew":
		if a.brew() == "" {
			if err := a.installBrew(ctx, r); err != nil {
				return err
			}
			a.Sys.RefreshEnv()
		}
		r.Step("Installing %s", t.Name)
		return a.brewRun(ctx, r, "install", "--formula", m.Pkg)
	case "script":
		return a.installBrew(ctx, r)
	case "clt":
		return a.commandLineTools(ctx, r)
	}
	return errors.New("Ximium cannot install this")
}

// newNode brings the Node.js that a tool wants.
func (a *App) newNode(ctx context.Context, r *tasks.Run, want string) error {
	return a.installNode(ctx, r, want)
}

// newUV brings uv.
func (a *App) newUV(ctx context.Context, r *tasks.Run) error {
	t := catalog.Get("uv")
	return a.putTool(ctx, r, t, t.Ways(a.Sys.OS)[0])
}

// newDocker brings Docker Desktop to a Mac.
func (a *App) newDocker(ctx context.Context, r *tasks.Run) error {
	t := catalog.Get("docker")
	return a.putTool(ctx, r, t, t.Ways("darwin")[0])
}

var reFlatpak = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+){2,}(//[A-Za-z0-9._-]+)?$`)

// tool runs a program from PATH that needs no watching.
func (a *App) tool(exe string, args ...string) work {
	return func(ctx context.Context, r *tasks.Run) error {
		p := a.Sys.Which(exe)
		if p == "" {
			return fmt.Errorf("%s is not on this PC any more", exe)
		}
		complaint := ""
		err := r.Exec(ctx, proc.Job{Exe: p, Args: args, Env: a.Sys.Environ(map[string]string{"NO_COLOR": "1"}), Dir: a.Sys.Home}, func(l string) bool {
			if m, ok := strings.CutPrefix(strings.TrimSpace(l), "error: "); ok {
				complaint = m
			}
			return false
		})
		if err != nil && complaint != "" && ctx.Err() == nil {
			return errors.New(complaint)
		}
		return err
	}
}

func scope(it *scan.Item) string {
	if it.X["scope"] == "--user" {
		return "--user"
	}
	return "--system"
}

// unixUpdate works out how to update an item that only Linux and Mac have.
// updateSystem updates several packages of the distribution together, so that it
// asks for the password only once.
func (a *App) updateSystem(ids []string) (tasks.Task, error) {
	var pkgs []string
	var src []string
	for _, id := range ids {
		it, err := a.find(id)
		if err != nil {
			return tasks.Task{}, err
		}
		if !distroSource[it.Source] || !slices.Contains(it.Can, "update") {
			return tasks.Task{}, fmt.Errorf("%s is not a package that the system can update", it.Name)
		}
		if err := check(reDistro, it.X["pkg"]); err != nil {
			return tasks.Task{}, err
		}
		pkgs, src = append(pkgs, it.X["pkg"]), sourceOf(&it)
	}
	if len(pkgs) == 0 {
		return tasks.Task{}, errors.New("there is nothing to update")
	}
	title := fmt.Sprintf("%d %s packages", len(pkgs), firstOf(a.distro(), "system"))
	return a.Tasks.Add(tasks.Spec{Kind: "update", Title: title, Items: ids, Lane: "install", Run: func(ctx context.Context, r *tasks.Run) error {
		r.Step("Updating %s", title)
		err := a.distroRun(ctx, r, "update", pkgs...)
		a.Eng.Scan(a.ctx, src...)
		a.wake()
		if err == nil {
			for _, id := range ids {
				a.recheck(id)
			}
		}
		return err
	}}), nil
}

func (a *App) unixUpdate(it *scan.Item) (work, error) {
	pkg := it.X["pkg"]
	switch it.Source {
	case "apt", "rpm":
		if err := check(reDistro, pkg); err != nil {
			return nil, err
		}
		return func(ctx context.Context, r *tasks.Run) error { return a.distroRun(ctx, r, "update", pkg) }, nil
	case "flatpak":
		if err := check(reFlatpak, pkg); err != nil {
			return nil, err
		}
		return a.tool("flatpak", "update", "-y", "--noninteractive", scope(it), pkg), nil
	case "snap":
		if err := check(reExtension, pkg); err != nil {
			return nil, err
		}
		return a.rootly("snap", "refresh", pkg), nil
	case "brew", "cask":
		if err := check(reBrewName, pkg); err != nil {
			return nil, err
		}
		kind := map[string]string{"brew": "--formula", "cask": "--cask"}[it.Source]
		return func(ctx context.Context, r *tasks.Run) error { return a.brewRun(ctx, r, "upgrade", kind, pkg) }, nil
	case "standalone":
		return func(ctx context.Context, r *tasks.Run) error { return a.makersScript(ctx, r, it.Name, it.X["script"]) }, nil
	case "ximium", "app":
		t := catalog.Get(it.Tool)
		if t == nil {
			break
		}
		if t.ID == "node" {
			return func(ctx context.Context, r *tasks.Run) error { return a.installNode(ctx, r, "") }, nil
		}
		if m, ok := t.Download(a.Sys.OS); ok {
			return func(ctx context.Context, r *tasks.Run) error { return a.putTool(ctx, r, t, m) }, nil
		}
	}
	return nil, errors.New("Ximium cannot update this kind of install")
}

var reCurl = regexp.MustCompile(`(\d+(?:\.\d+)?)%\s*$`)

// makersScript runs the installer that a tool's makers offer, for a tool that
// came through it in the first place.
func (a *App) makersScript(ctx context.Context, r *tasks.Run, name, url string) error {
	file, clean, err := a.getFile(ctx, r, "the installer of "+name, download{url: url, app: true})
	if err != nil {
		return err
	}
	defer clean()
	r.Step("Updating %s", name)
	return a.asRoot(ctx, r, "The installer of "+name+" changes system folders", func(l string) bool {
		m := reCurl.FindStringSubmatch(l)
		if m != nil {
			n, _ := strconv.ParseFloat(m[1], 64)
			r.Progress(n / 100)
		}
		return m != nil
	}, "/bin/sh", file)
}

// rootly runs a program from PATH with administrator rights.
func (a *App) rootly(exe string, args ...string) work {
	return func(ctx context.Context, r *tasks.Run) error {
		p := a.Sys.Which(exe)
		if p == "" {
			return fmt.Errorf("%s is not on this PC any more", exe)
		}
		complaint := ""
		err := a.asRoot(ctx, r, "The system asks for your password", func(l string) bool {
			if m, ok := strings.CutPrefix(strings.TrimSpace(l), "error: "); ok {
				complaint = m
			}
			return false
		}, append([]string{p}, args...)...)
		var e *proc.ExitError
		if errors.As(err, &e) && complaint != "" {
			return errors.New(complaint)
		}
		return err
	}
}

// Goes says what else a removal would take along, or why it cannot be done.
type Goes struct {
	Also []string `json:"also"`
	Stop string   `json:"stop,omitempty"`
}

// goes looks at that before the person is asked, and remembers what was shown.
func (a *App) goes(it *scan.Item) Goes {
	g := Goes{Also: []string{}}
	if it.Source != "apt" && it.Source != "rpm" && it.Source != "pacman" {
		return g
	}
	also, needs, err := a.alsoGone(a.ctx, it)
	switch {
	case err != nil:
		g.Stop = "The system could not say what else would go: " + err.Error()
	case len(needs) > 0:
		g.Stop = it.Name + " cannot go, because " + some(needs) + " " + map[bool]string{true: "needs", false: "need"}[len(needs) == 1] + " it"
	default:
		g.Also = append(g.Also, also...)
		a.agreed.Store(it.ID, also)
	}
	return g
}

// unixRemove works out how to remove an item that only Linux and Mac have.
func (a *App) unixRemove(it *scan.Item) (work, error) {
	pkg := it.X["pkg"]
	switch it.Source {
	case "apt", "rpm", "pacman":
		if err := check(reDistro, pkg); err != nil {
			return nil, err
		}
		return func(ctx context.Context, r *tasks.Run) error {
			also, needs, err := a.alsoGone(ctx, it)
			if err != nil {
				return err
			}
			shown, _ := a.agreed.Load(it.ID)
			known, _ := shown.([]string)
			fresh := needs
			for _, n := range also {
				if !slices.Contains(known, n) {
					fresh = append(fresh, n)
				}
			}
			if len(fresh) > 0 {
				return fmt.Errorf("this would also remove %s, so nothing was done", some(fresh))
			}
			if it.Source == "apt" {
				also = nil // apt-get takes them along by itself
			}
			return a.distroRun(ctx, r, "remove", append([]string{pkg}, also...)...)
		}, nil
	case "flatpak":
		if err := check(reFlatpak, pkg); err != nil {
			return nil, err
		}
		return a.tool("flatpak", "uninstall", "-y", "--noninteractive", scope(it), pkg), nil
	case "snap":
		if err := check(reExtension, pkg); err != nil {
			return nil, err
		}
		return a.rootly("snap", "remove", pkg), nil
	case "brew", "cask":
		if err := check(reBrewName, pkg); err != nil {
			return nil, err
		}
		kind := map[string]string{"brew": "--formula", "cask": "--cask"}[it.Source]
		return func(ctx context.Context, r *tasks.Run) error { return a.brewRun(ctx, r, "uninstall", kind, pkg) }, nil
	case "ximium":
		return func(ctx context.Context, r *tasks.Run) error { return a.removeTool(ctx, r, it) }, nil
	case "appimage", "app", "appstore":
		file := it.X["app"]
		if it.Source == "appimage" {
			file = it.X["exe"]
		}
		if !filepath.IsAbs(file) || !strings.HasSuffix(strings.ToLower(file), ".app") && !strings.HasSuffix(strings.ToLower(file), ".appimage") {
			break
		}
		return func(_ context.Context, r *tasks.Run) error {
			r.Line("Moving " + file + " to the Trash")
			if err := shell.Recycle(file); err != nil {
				return err
			}
			if d := it.X["desktop"]; filepath.Dir(d) == a.menuFolder() {
				_ = shell.Recycle(d)
				a.menuChanged()
			}
			for _, l := range linksInto(a.Sys.Bin(), file) {
				_ = os.Remove(l)
			}
			return nil
		}, nil
	}
	return nil, errors.New("Ximium cannot remove this kind of install")
}

// linksInto finds the commands that lead into an app.
func linksInto(bin, app string) []string {
	var out []string
	ents, _ := os.ReadDir(bin)
	for _, e := range ents {
		p := filepath.Join(bin, e.Name())
		if to, err := os.Readlink(p); err == nil && sys.Under(to, app) {
			out = append(out, p)
		}
	}
	return out
}

// unixPackage works out how to install something that was found by searching.
func (a *App) unixPackage(via, name string) (work, error) {
	switch via {
	case "brew", "cask":
		if err := check(reBrewName, name); err != nil {
			return nil, err
		}
		kind := map[string]string{"brew": "--formula", "cask": "--cask"}[via]
		return func(ctx context.Context, r *tasks.Run) error {
			r.Step("Installing %s", name)
			return a.brewRun(ctx, r, "install", kind, name)
		}, nil
	case "flatpak":
		if err := check(reFlatpak, name); err != nil {
			return nil, err
		}
		return func(ctx context.Context, r *tasks.Run) error {
			r.Step("Installing %s", name)
			where, err := a.flathub(ctx, r)
			if err != nil {
				return err
			}
			return a.tool("flatpak", "install", "-y", "--noninteractive", where, "flathub", name)(ctx, r)
		}, nil
	case "system":
		if err := check(reDistro, name); err != nil {
			return nil, err
		}
		return func(ctx context.Context, r *tasks.Run) error {
			r.Step("Installing %s", name)
			return a.distroRun(ctx, r, "install", name)
		}, nil
	}
	return nil, errors.New("Ximium cannot install this")
}

// lines runs a program and returns what it printed.
func (a *App) lines(ctx context.Context, exe string, args ...string) ([]string, error) {
	p := a.Sys.Which(exe)
	if p == "" {
		return nil, fmt.Errorf("%s is missing", exe)
	}
	var out []string
	err := proc.Run(ctx, proc.Job{Exe: p, Args: args, Env: a.Sys.Environ(map[string]string{"LC_ALL": "C.UTF-8", "LANGUAGE": "", "NO_COLOR": "1"}), Dir: a.Sys.Home, Low: true,
		Line: func(l string, _ bool) { out = append(out, l) }})
	return out, err
}

// flathub makes sure that Flatpak knows Flathub, and says for whom.
func (a *App) flathub(ctx context.Context, r *tasks.Run) (string, error) {
	ls, err := a.lines(ctx, "flatpak", "remotes", "--columns=name,options")
	if err != nil {
		return "", err
	}
	user := false
	for _, l := range ls {
		if f := strings.Fields(l); len(f) > 1 && f[0] == "flathub" {
			if strings.Contains(f[1], "system") {
				return "--system", nil
			}
			user = true
		}
	}
	if !user {
		if err := a.tool("flatpak", "remote-add", "--user", "--if-not-exists", "flathub", "https://dl.flathub.org/repo/flathub.flatpakrepo")(ctx, r); err != nil {
			return "", err
		}
	}
	return "--user", nil
}

// shops lists where the Search page can look besides npm, PyPI and models.
func (a *App) shops() []string {
	out := []string{}
	if a.brew() != "" {
		out = append(out, "brew")
	}
	if a.Sys.On("linux") {
		if a.Sys.Which("flatpak") != "" {
			out = append(out, "flatpak")
		}
		if _, exe := a.distroTool(); exe != "" && filepath.Base(exe) != "zypper" {
			out = append(out, "system")
		}
	}
	return out
}

// distro is what the Linux calls itself.
func (a *App) distro() string {
	if !a.Sys.On("linux") {
		return ""
	}
	f, err := os.Open(a.Sys.At("/etc/os-release"))
	if err != nil {
		return ""
	}
	defer f.Close()
	v := map[string]string{}
	for sc := bufio.NewScanner(f); sc.Scan(); {
		if k, x, ok := strings.Cut(sc.Text(), "="); ok {
			v[k] = strings.Trim(x, `"'`)
		}
	}
	return strings.TrimSuffix(v["NAME"], " GNU/Linux")
}

// tools is the catalogue, with the packages as this distribution names them.
func (a *App) tools() []*catalog.Tool {
	list := catalog.On(a.Sys.OS)
	for _, t := range list {
		if len(t.Install) > 0 && t.Install[0].Via == "system" {
			m := t.Install[0]
			m.Pkg = strings.Join(a.named(m.Pkg), ", ")
			t.Install = []catalog.Method{m}
		}
	}
	return list
}

func (a *App) unixSearch(ctx context.Context, via, q string) ([]Hit, error) {
	switch via {
	case "brew":
		return a.searchBrew(ctx, q)
	case "flatpak":
		ls, err := a.lines(ctx, "flatpak", "search", "--columns=application,name,version,description", q)
		if err != nil && len(ls) == 0 {
			return nil, err
		}
		return readFlathub(ls), nil
	case "system":
		return a.searchSystem(ctx, q)
	}
	return nil, errors.New("unknown source")
}

func readFlathub(lines []string) []Hit {
	out := []Hit{}
	for _, l := range lines {
		f := strings.Split(l, "\t")
		if len(f) < 4 || !reFlatpak.MatchString(f[0]) || slices.ContainsFunc(out, func(h Hit) bool { return h.Name == f[0] }) {
			continue
		}
		out = append(out, Hit{Via: "flatpak", Name: f[0], Title: f[1], Version: f[2], Blurb: f[3], Web: "https://flathub.org/apps/" + f[0]})
	}
	return out[:min(40, len(out))]
}

func (a *App) searchBrew(ctx context.Context, q string) ([]Hit, error) {
	exe := a.brew()
	if exe == "" {
		return nil, errors.New(needBrew)
	}
	names := func(kind string) []string {
		var out []string
		_ = proc.Run(ctx, proc.Job{Exe: exe, Args: []string{"search", kind, q}, Env: a.brewEnv(), Dir: a.Sys.Home, Line: func(l string, _ bool) {
			if reBrewName.MatchString(l) {
				out = append(out, l)
			}
		}})
		// What is called like the search comes first, then the shorter names.
		slices.SortStableFunc(out, func(x, y string) int {
			return (b2i(y == q)-b2i(x == q))*1000 + len(x) - len(y)
		})
		return out[:min(15, len(out))]
	}
	var hits []Hit
	for _, kind := range []string{"--formula", "--cask"} {
		list := names(kind)
		if len(list) == 0 {
			continue
		}
		var b strings.Builder
		if err := proc.Run(ctx, proc.Job{Exe: exe, Args: append([]string{"info", "--json=v2", kind}, list...), Env: a.brewEnv(), Dir: a.Sys.Home, Line: func(l string, _ bool) { b.WriteString(l + "\n") }}); err != nil {
			return hits, err
		}
		hits = append(hits, readBrewInfo(b.String())...)
	}
	if hits == nil {
		hits = []Hit{}
	}
	return hits, nil
}

func readBrewInfo(text string) []Hit {
	var v struct {
		Formulae []struct {
			Name, Desc, Homepage string
			Versions             struct{ Stable string }
		}
		Casks []struct {
			Token, Desc, Homepage, Version string
			Name                           []string
		}
	}
	at := strings.IndexByte(text, '{')
	if at < 0 || json.NewDecoder(strings.NewReader(text[at:])).Decode(&v) != nil {
		return nil
	}
	var out []Hit
	for _, f := range v.Formulae {
		out = append(out, Hit{Via: "brew", Name: f.Name, Title: f.Name, Version: f.Versions.Stable, Blurb: f.Desc, Web: f.Homepage})
	}
	for _, c := range v.Casks {
		ver, _, _ := strings.Cut(c.Version, ",")
		out = append(out, Hit{Via: "cask", Name: c.Token, Title: firstOf(strings.Join(c.Name[:min(1, len(c.Name))], ""), c.Token), Version: ver, Blurb: c.Desc, Web: c.Homepage})
	}
	return out
}

func (a *App) searchSystem(ctx context.Context, q string) ([]Hit, error) {
	_, exe := a.distroTool()
	q = strings.TrimSpace(strings.Map(func(r rune) rune {
		if strings.ContainsRune(`+.`, r) || r == '/' || r == '#' || r == '@' || r == ':' {
			return ' '
		}
		return r
	}, q))
	switch filepath.Base(exe) {
	case "apt-get":
		found, err := a.lines(ctx, "apt-cache", append([]string{"search", "--names-only"}, strings.Fields(q)...)...)
		if err != nil {
			return nil, err
		}
		var names []string
		for _, l := range found {
			if n, _, ok := strings.Cut(l, " - "); ok && reDistro.MatchString(n) {
				names = append(names, n)
			}
		}
		slices.SortStableFunc(names, func(x, y string) int { return len(x) - len(y) })
		if names = names[:min(40, len(names))]; len(names) == 0 {
			return []Hit{}, nil
		}
		about, _ := a.lines(ctx, "apt-cache", append([]string{"show", "--no-all-versions"}, names...)...)
		return readAptShow(about, names), nil
	case "dnf":
		found, err := a.lines(ctx, "dnf", append([]string{"-q", "search"}, strings.Fields(q)...)...)
		if err != nil && len(found) == 0 {
			return []Hit{}, nil // it calls that an error
		}
		return readDnf(found), nil
	case "pacman":
		found, _ := a.lines(ctx, "pacman", append([]string{"-Ss"}, strings.Fields(q)...)...)
		return readPacmanSearch(found), nil
	}
	return []Hit{}, nil
}

func readAptShow(lines, names []string) []Hit {
	by := map[string]*Hit{}
	var h *Hit
	for _, l := range lines {
		k, v, ok := strings.Cut(l, ": ")
		if !ok || l[0] == ' ' {
			continue
		}
		switch k {
		case "Package":
			h = &Hit{Via: "system", Name: v, Title: v}
			if by[v] == nil {
				by[v] = h
			}
		case "Version":
			if h != nil {
				h.Version = scan.PlainVersion(v)
			}
		case "Homepage":
			if h != nil && strings.HasPrefix(v, "http") {
				h.Web = v
			}
		case "Description", "Description-en":
			if h != nil {
				h.Blurb = v
			}
		}
	}
	out := []Hit{}
	for _, n := range names {
		if h := by[n]; h != nil {
			out = append(out, *h)
		}
	}
	return out
}

var reDnf = regexp.MustCompile(`^\s*([A-Za-z0-9][\w.+-]*)\.(?:x86_64|aarch64|noarch)\s*[:\t]\s*(.*)$`)

func readDnf(lines []string) []Hit {
	out := []Hit{}
	for _, l := range lines {
		m := reDnf.FindStringSubmatch(l)
		if m != nil && !slices.ContainsFunc(out, func(h Hit) bool { return h.Name == m[1] }) {
			out = append(out, Hit{Via: "system", Name: m[1], Title: m[1], Blurb: m[2]})
		}
	}
	return out[:min(40, len(out))]
}

func readPacmanSearch(lines []string) []Hit {
	out := []Hit{}
	for _, l := range lines {
		if strings.HasPrefix(l, " ") {
			if len(out) > 0 {
				out[len(out)-1].Blurb = strings.TrimSpace(l)
			}
			continue
		}
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		_, n, ok := strings.Cut(f[0], "/")
		if ok && reDistro.MatchString(n) {
			out = append(out, Hit{Via: "system", Name: n, Title: n, Version: scan.PlainVersion(f[1])})
		}
	}
	return out[:min(40, len(out))]
}

// systemUpdates asks the package managers of Linux and Mac what is newer.
func (a *App) systemUpdates(ctx context.Context, items []scan.Item) map[string]Update {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	newest := map[string]string{} // row -> version
	if a.brew() != "" {
		for id, v := range a.brewOutdated(ctx) {
			newest[id] = v
		}
	}
	if a.Sys.On("linux") {
		switch _, exe := a.distroTool(); filepath.Base(exe) {
		case "apt-get":
			ls, _ := a.lines(ctx, "apt", "list", "--upgradable")
			for n, v := range readUpgradable(ls) {
				newest["apt:"+n] = v
			}
		case "dnf":
			ls, _ := a.lines(ctx, "dnf", "-q", "-C", "check-update") // it ends with 100 when there are some
			for n, v := range readCheckUpdate(ls) {
				newest["rpm:"+n] = v
			}
		}
		if a.Sys.Which("flatpak") != "" {
			ls, _ := a.lines(ctx, "flatpak", "remote-ls", "--updates", "--app", "--columns=application,version")
			for _, l := range ls {
				f := strings.Split(l, "\t")
				if reFlatpak.MatchString(f[0]) {
					newest["flatpak:"+f[0]] = strings.Join(f[1:min(2, len(f))], "")
				}
			}
		}
	}
	out := map[string]Update{}
	for i := range items {
		it := &items[i]
		id := it.ID
		if it.Source == "cask" { // apps on a Mac go by their own names
			id = "cask:" + it.X["pkg"]
		}
		v, ok := newest[id]
		if ok && !it.Dep {
			out[it.ID] = Update{Latest: firstOf(v, "newer build")}
		}
	}
	return out
}

// readUpgradable reads "ffmpeg/noble-updates 7:6.1.1-3ubuntu5.1 amd64
// [upgradable from: 7:6.1.1-3ubuntu5]".
func readUpgradable(lines []string) map[string]string {
	out := map[string]string{}
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) < 4 || !strings.Contains(l, "[upgradable from: ") {
			continue
		}
		n, _, _ := strings.Cut(f[0], "/")
		out[n] = shownVersion(f[1], strings.TrimSuffix(f[len(f)-1], "]"))
	}
	return out
}

// shownVersion leaves out what the distribution adds, unless that is all that
// is new.
func shownVersion(next, now string) string {
	if p := scan.PlainVersion(next); p != scan.PlainVersion(now) {
		return p
	}
	return next
}

func readCheckUpdate(lines []string) map[string]string {
	out := map[string]string{}
	for _, l := range lines {
		if strings.HasPrefix(l, "Obsoleting") {
			break
		}
		f := strings.Fields(l)
		if len(f) != 3 || l[0] == ' ' {
			continue
		}
		if i := strings.LastIndexByte(f[0], '.'); i > 0 {
			out[f[0][:i]] = scan.PlainVersion(f[1])
		}
	}
	return out
}

// ownNewest looks up the newest version of something that Ximium downloads
// itself.
func (a *App) ownNewest(ctx context.Context, it *scan.Item) (string, error) {
	t := catalog.Get(it.Tool)
	if t == nil {
		return "", nil
	}
	if t.ID == "node" {
		d, err := a.fromNode(ctx, "")
		return d.version, err
	}
	m, ok := t.Download(a.Sys.OS)
	if !ok {
		return "", nil
	}
	d, err := a.lookUp(ctx, t, m)
	return d.version, err
}

// startUnit starts something that the system runs as a service.
func (a *App) startUnit(it *scan.Item, t *catalog.Tool, p *pending) {
	defer a.settle(it.ID, p)
	var err error
	if it.X["unit"] != "" {
		err = a.systemctl(false, "start", it.X["unit"])
	} else {
		err = a.brewService("run", it.X["pkg"])
	}
	if err != nil {
		a.notice("error", it.Name+" did not start", err.Error(), it.ID)
		return
	}
	if p.held && it.Tool == "ollama" {
		a.notice("info", it.Name+" runs as a service of the system", "GPU hold does not reach it there. Ximium still loads no model while the hold is on.", it.ID)
	}
	port := a.portOf(t)
	for start := time.Now(); port > 0 && time.Since(start) < 30*time.Second && a.ctx.Err() == nil; time.Sleep(250 * time.Millisecond) {
		if st := a.state(it.ID); st != nil && len(st.Ports) > 0 && time.Since(start) > 3*time.Second {
			break // it is set to another port
		}
		if t.Run.Health != "" && answers(a.ctx, port, t.Run.Health) || t.Run.Health == "" && slices.ContainsFunc(proc.Listeners(), func(l proc.Listener) bool { return l.Port == port }) {
			break
		}
	}
	if it.Tool == "docker" {
		a.Eng.Scan(a.ctx, "docker")
	}
}

func (a *App) brewService(what, name string) error {
	if err := check(reBrewName, name); err != nil {
		return err
	}
	exe := a.brew()
	if exe == "" {
		return errors.New(needBrew)
	}
	ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
	defer cancel()
	complaint := ""
	err := proc.Run(ctx, proc.Job{Exe: exe, Args: []string{"services", what, name}, Env: a.brewEnv(), Dir: a.Sys.Home, Line: func(l string, _ bool) {
		if m, ok := strings.CutPrefix(l, "Error: "); ok {
			complaint = m
		}
	}})
	if err != nil && complaint != "" {
		return errors.New(complaint)
	}
	return err
}

// isUnit reports whether the system or Homebrew starts an item, rather than
// Ximium itself.
func (a *App) isUnit(it *scan.Item) bool {
	t := catalog.Get(it.Tool)
	return it.X["unit"] != "" || it.X["service"] != "" && t != nil && t.Run != nil && len(t.Run.Args) == 0
}

// endUnits stops what a service manager runs, because that would only start it
// again. It returns the programs that are left to be ended in the usual way.
func (a *App) endUnits(it *scan.Item, ps []proc.Proc) ([]proc.Proc, error) {
	if !a.Sys.Unix() {
		return ps, nil
	}
	if it.X["service"] != "" && a.Sys.On("darwin") {
		// Homebrew has launchd keep it alive.
		label := "homebrew.mxcl." + it.X["pkg"]
		if a.runQuiet("/bin/launchctl", "print", "gui/"+strconv.Itoa(os.Getuid())+"/"+label) == nil {
			return a.left(ps), a.brewService("kill", it.X["pkg"])
		}
		return ps, nil
	}
	if !a.Sys.On("linux") {
		return ps, nil
	}
	units := map[bool][]string{}
	for _, p := range ps {
		if u, own := unitOfPID(p.PID); u != "" && !slices.Contains(units[own], u) {
			units[own] = append(units[own], u)
		}
	}
	for own, us := range units {
		if slices.Contains(us, "docker.service") {
			us = append(us, "docker.socket") // otherwise the next question starts it again
		}
		if err := a.systemctl(own, "stop", us...); err != nil {
			return ps, err
		}
	}
	if len(units) > 0 {
		return a.left(ps), nil
	}
	return ps, nil
}

// left returns those of the programs that still run.
func (a *App) left(ps []proc.Proc) []proc.Proc {
	now, err := a.table.List()
	if err != nil {
		return ps
	}
	var out []proc.Proc
	for _, p := range ps {
		if slices.ContainsFunc(now, func(n proc.Proc) bool { return n.PID == p.PID && n.Start == p.Start }) {
			out = append(out, p)
		}
	}
	return out
}

// unixLaunch opens a program the way the menu or the Finder would.
func (a *App) unixLaunch(it *scan.Item) error {
	if app := it.X["app"]; app != "" {
		return shell.Launch(app, nil)
	}
	var cmd []string
	if json.Unmarshal([]byte(it.X["exec"]), &cmd) != nil || len(cmd) == 0 {
		if it.X["exe"] == "" {
			return errGone
		}
		cmd = []string{it.X["exe"]}
	}
	if it.X["terminal"] != "" {
		env, note := a.quiet()
		return shell.Terminal(a.Sys.Home, env, note, cmd)
	}
	var env map[string]string
	if a.hold() && it.Kind == catalog.Service {
		env = gpuOff
	}
	exe := cmd[0]
	if !filepath.IsAbs(exe) {
		exe = a.Sys.Which(exe)
	}
	if !sys.Exists(exe) {
		return fmt.Errorf("%s is missing; reinstalling %s may help", filepath.Base(cmd[0]), it.Name)
	}
	return shell.Start(a.Sys.Home, a.Sys.Environ(env), exe, cmd[1:]...)
}

// commandOf finds the file behind a command of an item, for a terminal that
// may not have it on PATH.
func (a *App) commandOf(it *scan.Item, name string) string {
	tries := []string{}
	switch it.Source {
	case "npm", "pnpm", "bun", "yarn", "volta":
		tries = append(tries, filepath.Join(it.X["prefix"], "bin", name))
	case "uv", "pipx", "pip":
		tries = append(tries, filepath.Join(it.X["scripts"], name))
	case "ximium":
		if p := findProgram(it.Path, name); p != "" {
			tries = append(tries, filepath.Join(a.Sys.Bin(), name), filepath.Join(it.Path, p))
		}
	case "brew", "cask":
		tries = append(tries, filepath.Join(filepath.Dir(a.brew()), name))
	}
	if e := it.X["exe"]; filepath.Base(e) == name {
		tries = append(tries, e)
	}
	for _, p := range tries {
		if filepath.IsAbs(p) && sys.Exists(p) {
			return p
		}
	}
	return ""
}
