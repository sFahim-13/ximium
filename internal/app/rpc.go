package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"ximium/internal/catalog"
	"ximium/internal/docker"
	"ximium/internal/proc"
	"ximium/internal/scan"
	"ximium/internal/shell"
	"ximium/internal/sys"
)

// Boot is everything the window needs to draw itself the first time.
type Boot struct {
	Version  string            `json:"version"`
	Sources  []scan.Result     `json:"sources"`
	Live     json.RawMessage   `json:"live"`
	Settings Settings          `json:"settings"`
	Tasks    any               `json:"tasks"`
	Updates  any               `json:"updates"`
	Drives   any               `json:"drives"`
	GPUs     []GPU             `json:"gpus"`
	RAM      uint64            `json:"ram"`
	Tools    []*catalog.Tool   `json:"tools"`
	Groups   [][2]string       `json:"groups"`
	Models   []catalog.LLM     `json:"models"`
	Home     string            `json:"home"`
	OS       string            `json:"os"`
	Distro   string            `json:"distro"` // the name of the Linux
	Winget   bool              `json:"winget"`
	Shops    []string          `json:"shops"` // more places to search in
	Names    map[string]string `json:"names"` // source -> label
	Copies   [][]string        `json:"copies"`
}

type params struct {
	ID      string          `json:"id"`
	IDs     []string        `json:"ids"`
	Action  string          `json:"action"`
	Dir     string          `json:"dir"`
	Tool    string          `json:"tool"`
	Via     string          `json:"via"`
	Name    string          `json:"name"`
	Q       string          `json:"q"`
	From    int             `json:"from"`
	Admin   bool            `json:"admin"`
	Seen    int             `json:"seen"`
	Pkg     string          `json:"pkg"`
	Scripts []string        `json:"scripts"`
	URL     string          `json:"url"`
	Set     json.RawMessage `json:"set"`
	Item    string          `json:"item"`
	Version string          `json:"version"`
}

// Call answers one request from the window.
func (a *App) Call(method, args string) (out any, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("something went wrong inside Ximium: %v", r)
			a.crash(fmt.Sprintf("%s: %v\n%s", method, r, debug.Stack()))
		}
		if err != nil && a.Sys.Unix() {
			err = errors.New(a.words(err.Error()))
		}
	}()
	var p params
	if args != "" {
		if err := json.Unmarshal([]byte(args), &p); err != nil {
			return nil, err
		}
	}
	switch method {
	case "boot":
		return a.boot(), nil
	case "rescan":
		if len(p.IDs) == 0 {
			a.Sys.RefreshEnv()
			a.Sys.RefreshDrives()
		}
		a.Eng.Scan(a.ctx, p.IDs...)
		a.wake()
		return nil, nil
	case "seen": // 0 hidden, 1 in the background, 2 in front
		a.watched.Store(int32(max(0, min(2, p.Seen))))
		a.wake()
		return nil, nil
	case "act":
		return a.act(p.ID, p.Action, p.Dir)
	case "update.system":
		return a.updateSystem(p.IDs)
	case "goes":
		it, err := a.find(p.ID)
		if err != nil {
			return nil, err
		}
		if it.Source == "uv-python" {
			return a.pythonGoes(&it), nil
		}
		return a.goes(&it), nil
	case "plan":
		t := catalog.Get(p.Tool)
		if t == nil {
			return nil, errors.New("Ximium does not know that tool")
		}
		return a.plan(t), nil
	case "install":
		t := catalog.Get(p.Tool)
		if t == nil {
			return nil, errors.New("Ximium does not know that tool")
		}
		return a.install(t)
	case "install.package":
		return a.installPackage(p.Via, p.Name)
	case "install.scripts":
		return a.allowScripts(p.Pkg, p.Scripts)
	case "pull":
		return a.pull(p.Name)
	case "search":
		return a.search(a.ctx, p.Via, p.Q)
	case "quants":
		return quants(a.ctx, p.Name)
	case "updates.check":
		go a.checkUpdates(a.ctx, false)
		return nil, nil
	case "updates.skip":
		return a.change(func(s *Settings) {
			if p.Version == "" {
				delete(s.SkipUpdates, p.Item)
			} else {
				s.SkipUpdates[p.Item] = p.Version
			}
		}), nil
	case "task.cancel":
		a.Tasks.Cancel(p.ID)
		return nil, nil
	case "task.clear":
		a.Tasks.Clear()
		return a.Tasks.List(), nil
	case "task.log":
		lines, next := a.Tasks.Log(p.ID, p.From)
		return map[string]any{"lines": lines, "next": next}, nil
	case "log":
		return a.serviceLog(p.ID)
	case "login":
		return a.login(p.ID)
	case "workflows":
		return a.workflows()
	case "drives.scan":
		a.scanDrives(p.Admin, false, true)
		return nil, nil
	case "drives.stop":
		a.stopDrives()
		return nil, nil
	case "settings":
		before := a.Theme()
		s := a.change(func(s *Settings) {
			keep := *s
			if json.Unmarshal(p.Set, s) != nil {
				*s = keep
			}
			if s.Theme != "light" && s.Theme != "dark" {
				s.Theme = "system"
			}
			if s.SkipUpdates == nil {
				s.SkipUpdates = map[string]string{}
			}
		})
		if s.Theme != before {
			a.OnTheme(s.Theme)
		}
		a.wake()
		return s, nil
	case "folder.pick":
		d := a.PickFolder("Choose a folder to work in", a.settings().Folder)
		if d != "" {
			a.change(func(s *Settings) { s.Folder = d })
		}
		return d, nil
	case "open":
		return nil, a.openURL(p.URL)
	case "logs.folder":
		_ = os.MkdirAll(a.file("logs"), 0o755)
		return nil, shell.Reveal(a.file("logs"))
	}
	return nil, errors.New("unknown request " + method)
}

// openURL opens pages in the browser. Only web pages: the window shows text
// that comes from packages, and that must not be able to start programs.
func (a *App) openURL(u string) error {
	if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") || strings.ContainsAny(u, "\"<> \r\n") {
		return errors.New("that is not a web address")
	}
	return shell.Open(u)
}

func (a *App) boot() Boot {
	a.liveMu.Lock()
	now := a.lastOut
	a.liveMu.Unlock()
	if now == "" {
		now = `{"items":{},"others":[]}`
	}
	b := Boot{Version: Version, Sources: a.Eng.Results(), Live: json.RawMessage(now), Settings: a.settings(), Tasks: a.Tasks.List(),
		Updates: a.updateInfo(), Drives: a.driveInfo(), GPUs: a.gpus, RAM: sys.Memory(), Tools: a.tools(), Models: catalog.Models, Home: a.Sys.Home,
		OS: a.Sys.OS, Distro: a.distro(), Winget: !a.Sys.Unix() && a.winget() != "", Shops: a.shops(), Names: map[string]string{}, Copies: a.copyGroups()}
	for _, g := range catalog.Groups {
		b.Groups = append(b.Groups, [2]string{g.ID, a.words(g.Name)})
	}
	for _, s := range a.Eng.Sources {
		b.Names[s.ID] = s.Label
	}
	return b
}

// serviceLog returns the end of what a service printed.
func (a *App) serviceLog(id string) (any, error) {
	it, err := a.find(id)
	if err != nil {
		return nil, err
	}
	if it.Source == "container" {
		s, err := docker.Logs(a.ctx, it.X["container"], 400)
		if err != nil {
			return nil, dockerErr(err)
		}
		return map[string]any{"text": proc.Plain(strings.ToValidUTF8(s, "?")), "mine": true}, nil
	}
	path := a.logPath(&it)
	mine := false
	if st := a.state(id); st != nil {
		mine = st.Mine || st.State == "starting"
	}
	at := int64(0)
	if st, err := os.Stat(path); err == nil {
		at = st.ModTime().Unix()
	}
	return map[string]any{"text": tail(path, 256<<10), "mine": mine, "path": path, "at": at}, nil
}

func (a *App) crash(text string) {
	f, err := os.OpenFile(a.file("errors.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s Ximium %s\n%s\n\n", time.Now().Format(time.RFC3339), Version, text)
}

func jobOf(s proc.Spec, args []string) proc.Job {
	return proc.Job{Exe: s.Exe, Args: args, Dir: s.Dir, Env: s.Env}
}

func (a *App) documents() string {
	home := a.Sys.Home
	if a.Sys.On("linux") { // it goes by another name in every language
		b, _ := os.ReadFile(filepath.Join(a.Sys.Roaming, "user-dirs.dirs"))
		for _, l := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(l), "XDG_DOCUMENTS_DIR="); ok {
				if d := strings.Replace(strings.Trim(v, `"`), "$HOME", home, 1); sys.IsDir(d) {
					return d
				}
			}
		}
	}
	for _, d := range []string{filepath.Join(home, "OneDrive", "Documents"), filepath.Join(home, "Documents")} {
		if sys.IsDir(d) {
			return d
		}
	}
	return home
}
