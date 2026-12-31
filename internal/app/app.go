// Package app ties the scanner, the services and the installers together and
// answers the window's questions.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ximium/internal/catalog"
	"ximium/internal/live"
	"ximium/internal/proc"
	"ximium/internal/scan"
	"ximium/internal/shell"
	"ximium/internal/sys"
	"ximium/internal/tasks"
)

// Version is set when building a release.
var Version = "dev"

// Settings are the person's choices.
type Settings struct {
	HoldGPU     bool              `json:"holdGpu"`
	Theme       string            `json:"theme"` // system, light, dark
	Updates     bool              `json:"updates"`
	Drives      bool              `json:"drives"`
	ShowDeps    bool              `json:"showDeps"`
	Folder      string            `json:"folder"`      // where terminals open
	SkipUpdates map[string]string `json:"skipUpdates"` // item -> version not wanted
}

func defaults() Settings {
	return Settings{HoldGPU: true, Theme: "system", Updates: true, Drives: true, SkipUpdates: map[string]string{}}
}

// Notice is a short message for the window.
type Notice struct {
	Kind  string `json:"kind"` // ok, error, info
	Title string `json:"title"`
	Text  string `json:"text,omitempty"`
	Item  string `json:"item,omitempty"`
}

// App is one running copy of Ximium.
type App struct {
	Sys   *sys.System
	Eng   *scan.Engine
	Tasks *tasks.Manager
	Emit  func(event string, data any)

	// PickFolder shows the folder chooser of the host window.
	PickFolder func(title, start string) string
	// Minimised reports whether the window is out of sight.
	Minimised func() bool
	// OnTheme changes the colours of the window frame.
	OnTheme func(theme string)

	ctx context.Context

	setMu sync.Mutex
	set   Settings

	liveMu   sync.Mutex
	table    proc.Table
	meter    live.Meter
	now      map[string]*live.State
	others   []live.Other
	pending  map[string]*pending
	mine     map[string]started
	lastOut  string
	poke     chan struct{}
	taskPoke chan struct{}
	sizeKick chan struct{}
	watched  atomic.Int32 // 0 hidden, 1 in the background, 2 in front

	upMu    sync.Mutex
	updates updateFile

	sizeMu sync.Mutex
	sizes  map[string]sizeEntry

	copyMu sync.Mutex
	copies copyFile

	driveMu   sync.Mutex
	driveStop context.CancelFunc // nil when no search is running
	driveIdle bool
	driveRun  int

	icons  sync.Map
	agreed sync.Map // item -> what else its removal would take along, as shown to the person
	gpus   []GPU
	saveT  *time.Timer
	saveM  sync.Mutex
}

// New prepares the app without starting any work.
func New(s *sys.System) *App {
	a := &App{Sys: s, Eng: scan.New(s), Tasks: &tasks.Manager{}, Emit: func(string, any) {}, ctx: context.Background(),
		pending: map[string]*pending{}, mine: map[string]started{}, poke: make(chan struct{}, 1), taskPoke: make(chan struct{}, 1), sizeKick: make(chan struct{}, 1), sizes: map[string]sizeEntry{},
		PickFolder: func(string, string) string { return "" }, Minimised: func() bool { return false }, OnTheme: func(string) {}}
	a.watched.Store(2)
	a.set = defaults()
	if b, err := os.ReadFile(a.file("settings.json")); err == nil {
		_ = json.Unmarshal(b, &a.set)
	}
	if a.set.SkipUpdates == nil {
		a.set.SkipUpdates = map[string]string{}
	}
	a.loadSizes()
	a.loadCopies()
	a.loadUpdates()
	a.loadStarted()
	a.Eng.Load(a.file("list.json"))
	a.gpus = findGPUs(s)
	a.Eng.Prepare = a.fillSizes
	a.Eng.OnDone = func(r scan.Result) {
		a.Emit("scan", r)
		a.saveSoon()
		nudge(a.sizeKick)
	}
	a.Tasks.Words = a.words
	a.Tasks.Emit = func(t tasks.Task) {
		a.Emit("task", t)
		nudge(a.taskPoke)
	}
	return a
}

// nudge wakes up whoever waits on the channel, once.
func nudge(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

func (a *App) file(name string) string { return filepath.Join(a.Sys.DataDir, name) }

// Start begins scanning and watching. It returns at once.
func (a *App) Start(ctx context.Context) {
	a.ctx = ctx
	go a.pollLoop(ctx)
	go func() {
		later := make(chan bool, 1)
		go func() { // asking the shell takes a while, so the first list does not wait for it
			before := a.Sys.Env("PATH")
			if a.Sys.Unix() {
				a.Sys.RefreshEnv()
			}
			later <- a.Sys.Env("PATH") != before
		}()
		a.Eng.Scan(ctx)
		a.wake()
		if <-later {
			a.Eng.Scan(ctx)
		}
		a.Eng.Scan(ctx, "files")
		go a.watchLoop(ctx)
		go a.sizeLoop(ctx)
		go a.probeVersions(ctx)
		a.daily(ctx)
	}()
}

// daily searches the drives and looks for updates once a day, for as long as
// Ximium is open.
func (a *App) daily(ctx context.Context) {
	for {
		if d := scan.LoadDrives(a.Sys); a.settings().Drives {
			if due, late := d.Due(); late || due && !sys.OnBattery() {
				a.scanDrives(false, !late, false)
			}
		}
		if age := time.Since(time.Unix(a.updatesAt(), 0)); a.settings().Updates && (age > 24*time.Hour || age < -time.Hour) {
			a.checkUpdates(ctx, true)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

// Close saves what is worth keeping.
func (a *App) Close() {
	a.saveM.Lock()
	if a.saveT != nil {
		a.saveT.Stop()
	}
	a.saveM.Unlock()
	_ = a.Eng.Save(a.file("list.json"))
	a.saveSizes()
}

func (a *App) saveSoon() {
	a.saveM.Lock()
	defer a.saveM.Unlock()
	if a.saveT != nil {
		a.saveT.Stop()
	}
	a.saveT = time.AfterFunc(1500*time.Millisecond, func() { _ = a.Eng.Save(a.file("list.json")) })
}

func (a *App) settings() Settings {
	a.setMu.Lock()
	defer a.setMu.Unlock()
	s := a.set
	s.SkipUpdates = map[string]string{}
	for k, v := range a.set.SkipUpdates {
		s.SkipUpdates[k] = v
	}
	return s
}

// hold reports whether the graphics card has to be kept out of things. On a Mac
// there is no way to do that, so nothing pretends to.
func (a *App) hold() bool { return a.settings().HoldGPU && !a.Sys.On("darwin") }

// Theme returns system, light or dark.
func (a *App) Theme() string { return a.settings().Theme }

// Unfinished describes the tasks that closing Ximium would cut short.
func (a *App) Unfinished() string {
	var out []string
	for _, t := range a.Tasks.List() {
		if t.Active() {
			verb := map[string]string{"install": "Installing", "update": "Updating", "uninstall": "Uninstalling", "pull": "Downloading", "delete": "Deleting", "backup": "Saving"}[t.Kind]
			out = append(out, verb+" "+t.Title)
		}
	}
	if len(out) > 3 {
		out = append(out[:3], "and "+strconv.Itoa(len(out)-3)+" more")
	}
	return strings.Join(out, "\n")
}

// change edits the settings, saves them and tells the window.
func (a *App) change(f func(*Settings)) Settings {
	a.setMu.Lock()
	f(&a.set)
	b, _ := json.MarshalIndent(a.set, "", "  ")
	err := scan.WriteFile(a.file("settings.json"), b)
	a.setMu.Unlock()
	if err != nil {
		a.notice("error", "Could not save the settings", err.Error(), "")
	}
	s := a.settings()
	a.Emit("settings", s)
	return s
}

func (a *App) notice(kind, title, text, item string) {
	a.Emit("notice", Notice{kind, a.words(title), a.words(text), item})
}

// rescan runs some sources again without making the caller wait.
func (a *App) rescan(ids ...string) {
	go func() {
		a.Eng.Scan(a.ctx, ids...)
		a.wake()
	}()
}

// sourceOf maps an item to the scanner source that lists it.
func sourceOf(it *scan.Item) []string {
	switch it.Source {
	case "npm", "pnpm", "bun", "yarn", "volta":
		return []string{"npm"}
	case "pip", "conda", "python.org", "pyenv", "uv-python", "system", "mise", "asdf":
		return []string{"python"}
	case "uv", "pipx":
		if it.Kind == catalog.Runtime {
			return []string{"python"}
		}
		return []string{"pytools"}
	case "windows":
		return []string{"programs", "commands", "runtimes"}
	case "store":
		return []string{"store"}
	case "ollama":
		return []string{"ollama"}
	case "lmstudio":
		return []string{"lmstudio"}
	case "huggingface":
		return []string{"hf"}
	case "file", "venv", "folder":
		return []string{"files"}
	case "extension":
		return []string{"extensions"}
	case "mcp":
		return []string{"mcp"}
	case "container", "image":
		return []string{"docker"}
	case "apt", "rpm", "pacman", "app", "appstore":
		return []string{"programs", "commands", "runtimes", "python"}
	case "flatpak", "snap":
		return []string{it.Source}
	case "appimage":
		return []string{"appimages"}
	case "brew", "cask":
		return []string{"brew", "programs", "commands", "runtimes", "python"}
	case "standalone", "ximium", "clt":
		return []string{"commands", "runtimes"}
	case "wsl":
		return []string{"wsl"}
	}
	return []string{"other"}
}

// GPU is a graphics card, as described in the registry or by its driver.
// Ximium never talks to the card itself.
type GPU struct {
	Name   string `json:"name"`
	VRAM   uint64 `json:"vram"`
	Shared bool   `json:"shared,omitempty"` // it uses the memory of the computer
}

func findGPUs(s *sys.System) []GPU {
	if s.Unix() {
		return unixGPUs(s)
	}
	const class = `SYSTEM\CurrentControlSet\Control\Class\{4d36e968-e325-11ce-bfc1-08002be10318}`
	out := []GPU{}
	for _, k := range s.Reg.Keys("HKLM", class, sys.View64) {
		if len(k) != 4 {
			continue
		}
		v := s.Reg.Values("HKLM", class+`\`+k, sys.View64)
		g := GPU{Name: sys.Str(v, "DriverDesc"), VRAM: sys.Num(v, "HardwareInformation.qwMemorySize")}
		if g.Name == "" || strings.Contains(g.Name, "Basic") || strings.Contains(g.Name, "Virtual") || strings.Contains(g.Name, "Remote") ||
			slices.ContainsFunc(out, func(o GPU) bool { return o == g }) {
			continue
		}
		out = append(out, g)
	}
	slices.SortStableFunc(out, func(a, b GPU) int {
		switch {
		case a.VRAM > b.VRAM:
			return -1
		case a.VRAM < b.VRAM:
			return 1
		}
		return 0
	})
	return out
}

var errGone = errors.New("that is no longer installed")

// find returns an item, which may have gone since the window last looked.
func (a *App) find(id string) (scan.Item, error) {
	if it, ok := a.Eng.Find(id); ok {
		return it, nil
	}
	return scan.Item{}, errGone
}

// scanDrives looks through every drive. With admin it reads the file tables,
// which is much faster but makes Windows ask for permission. An idle search is
// one nobody is waiting for, and asked says that the person started it.
func (a *App) scanDrives(admin, idle, asked bool) {
	a.driveMu.Lock()
	if a.driveStop != nil {
		if idle || !a.driveIdle {
			a.driveMu.Unlock()
			return // already at it
		}
		a.driveStop() // somebody is waiting now, so start again at full speed
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.driveRun++
	run := a.driveRun
	a.driveStop, a.driveIdle = cancel, idle
	a.driveMu.Unlock()
	go func() {
		a.Emit("drives", map[string]any{"busy": true})
		var d scan.DriveScan
		var err error
		if admin {
			d, err = a.readTables(ctx)
		} else {
			d = scan.WalkDrives(ctx, a.Sys, idle, asked)
		}
		stopped := ctx.Err() != nil
		cancel()
		if err == nil && !stopped {
			err = scan.SaveDrives(a.Sys, d)
			a.Eng.Scan(a.ctx, "files")
		}
		a.driveMu.Lock()
		if a.driveRun != run {
			a.driveMu.Unlock()
			return // another search took over
		}
		a.driveStop = nil
		a.driveMu.Unlock()
		a.Emit("drives", a.driveInfo())
		if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, shell.ErrDeclined) {
			a.notice("error", "The drives could not be read", err.Error(), "")
		}
	}()
}

func (a *App) stopDrives() {
	a.driveMu.Lock()
	defer a.driveMu.Unlock()
	if a.driveStop != nil {
		a.driveStop()
	}
}

func (a *App) driveInfo() map[string]any {
	a.driveMu.Lock()
	busy := a.driveStop != nil
	a.driveMu.Unlock()
	d := scan.LoadDrives(a.Sys)
	return map[string]any{"busy": busy, "files": d.Files, "ms": d.Ms, "at": d.At, "table": d.Table, "list": a.Sys.DriveList()}
}
