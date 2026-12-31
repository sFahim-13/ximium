package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"ximium/internal/catalog"
	"ximium/internal/docker"
	"ximium/internal/live"
	"ximium/internal/proc"
	"ximium/internal/scan"
	"ximium/internal/shell"
	"ximium/internal/sys"
	"ximium/internal/ver"
)

// pending is a service on its way up or down.
type pending struct {
	state string // starting, stopping
	pid   int
	since time.Time
	held  bool
}

// started remembers what Ximium started, across restarts of Ximium.
type started struct {
	PID   int   `json:"pid"`
	Start int64 `json:"start"`
	Held  bool  `json:"held"`
}

func (a *App) loadStarted() {
	if b, err := os.ReadFile(a.file("started.json")); err == nil {
		_ = json.Unmarshal(b, &a.mine)
	}
	if a.mine == nil {
		a.mine = map[string]started{}
	}
}

func (a *App) saveStarted() { // liveMu held
	b, _ := json.Marshal(a.mine)
	_ = scan.WriteFile(a.file("started.json"), b)
}

func (a *App) wake() { nudge(a.poke) }

// pollLoop keeps the picture of what is running up to date while somebody can
// see it.
func (a *App) pollLoop(ctx context.Context) {
	for {
		if w := a.watched.Load(); w == 2 || w == 1 && !a.Minimised() || a.busyServices() {
			a.look(ctx)
		}
		pause := 1500 * time.Millisecond
		switch {
		case a.busyServices():
			pause = 500 * time.Millisecond
		case a.watched.Load() < 2:
			pause = 5 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-a.poke:
		case <-time.After(pause):
		}
	}
}

func (a *App) busyServices() bool {
	a.liveMu.Lock()
	defer a.liveMu.Unlock()
	return len(a.pending) > 0
}

type liveOut struct {
	Items  map[string]*live.State `json:"items"`
	Others []live.Other           `json:"others"`
}

// look takes one reading and tells the window when something changed.
func (a *App) look(ctx context.Context) {
	ps, err := a.table.List()
	if err != nil {
		return
	}
	items := a.Eng.Items()
	own := map[int]string{}
	a.liveMu.Lock()
	cpu := a.meter.Read(ps)
	for id, p := range a.pending {
		if p.state == "starting" && p.pid > 0 {
			own[p.pid] = id
		}
	}
	for id, m := range a.mine {
		if slices.ContainsFunc(ps, func(p proc.Proc) bool { return p.PID == m.PID && p.Start == m.Start }) {
			own[m.PID] = id
		}
	}
	a.liveMu.Unlock()
	now, others := live.Match(items, ps, proc.Listeners(), cpu, a.Sys.SystemRoot, a.setPorts(), own)
	for i := range items {
		it := &items[i]
		if it.Source == "container" && it.X["state"] == "running" {
			st := &live.State{State: "running"}
			if p, _ := strconv.Atoi(it.X["port"]); p > 0 {
				st.Ports = []int{p}
				if t := catalog.Get(it.Tool); t == nil || t.Run != nil && !t.Run.NoUI {
					st.URL = "http://localhost:" + it.X["port"]
					if t != nil {
						st.URL += t.Run.Path
					}
				}
			}
			now[it.ID] = st
		}
		if st := now[it.ID]; st != nil && it.Tool == "ollama" && len(st.Ports) > 0 {
			st.Loaded = ollamaLoaded(ctx, a.ollamaURL())
			if had := a.state(it.ID); (had == nil || len(had.Ports) == 0) && scan.OllamaLocked(a.Sys) {
				a.rescan("ollama") // only now can it be asked for its models
			}
		}
	}

	a.liveMu.Lock()
	for id, st := range now {
		if m, ok := a.mine[id]; ok && slices.ContainsFunc(st.Procs, func(p proc.Proc) bool { return p.PID == m.PID && p.Start == m.Start }) {
			st.Mine, st.Held = true, m.Held
		}
	}
	for id := range a.mine {
		if now[id] == nil && a.pending[id] == nil {
			delete(a.mine, id)
			a.saveStarted()
		}
	}
	for id, p := range a.pending {
		st := now[id]
		if st == nil {
			st = &live.State{}
			now[id] = st
		}
		st.State, st.URL = p.state, ""
	}
	a.now, a.others = now, others
	b, _ := json.Marshal(liveOut{now, others})
	same := string(b) == a.lastOut
	a.lastOut = string(b)
	a.liveMu.Unlock()
	if !same {
		a.Emit("live", json.RawMessage(b))
	}
}

func (a *App) state(id string) *live.State {
	a.liveMu.Lock()
	defer a.liveMu.Unlock()
	return a.now[id]
}

func (a *App) setPending(id string, p *pending) {
	a.liveMu.Lock()
	if p == nil {
		delete(a.pending, id)
	} else {
		a.pending[id] = p
	}
	a.liveMu.Unlock()
	a.wake()
}

// settle ends a pending state, unless another one has taken its place.
func (a *App) settle(id string, p *pending) {
	a.liveMu.Lock()
	if a.pending[id] == p {
		delete(a.pending, id)
	}
	a.liveMu.Unlock()
	a.wake()
}

var reUnsafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func (a *App) logPath(it *scan.Item) string {
	n := it.Tool
	if n == "" {
		n = it.Name
	}
	return filepath.Join(a.Sys.DataDir, "logs", reUnsafe.ReplaceAllString(n, "_")+".log")
}

// gpuOff hides every graphics card from a program and what it starts.
var gpuOff = map[string]string{
	"CUDA_VISIBLE_DEVICES": "-1", "HIP_VISIBLE_DEVICES": "-1", "ROCR_VISIBLE_DEVICES": "-1",
	"GGML_VK_VISIBLE_DEVICES": "-1", "OLLAMA_VULKAN": "0", "ONEAPI_DEVICE_SELECTOR": "*:cpu",
}

// startSpec works out how to start an item.
func (a *App) startSpec(it *scan.Item, hold bool) (proc.Spec, error) {
	t := catalog.Get(it.Tool)
	if t == nil || t.Run == nil {
		return proc.Spec{}, errors.New("Ximium does not know how to start this")
	}
	env := map[string]string{}
	for k, v := range t.Run.Env {
		if a.Sys.Env(k) == "" {
			env[k] = v
		}
	}
	if hold {
		for k, v := range gpuOff {
			env[k] = v
		}
	}
	s := proc.Spec{Args: append([]string{}, t.Run.Args...), Dir: a.Sys.Home, Log: a.logPath(it)}
	switch it.Source {
	case "npm", "pnpm", "bun", "yarn", "volta":
		var bins map[string]string
		_ = json.Unmarshal([]byte(it.X["bins"]), &bins)
		script := bins[t.Run.Bin]
		if script == "" {
			return s, fmt.Errorf("%s has no %q command; reinstalling it may help", it.Name, t.Run.Bin)
		}
		node := filepath.Join(it.X["prefix"], "node.exe")
		if a.Sys.Unix() {
			node = filepath.Join(it.X["prefix"], "bin", "node")
		}
		if !sys.Exists(node) {
			node = a.Sys.Which("node")
		}
		if node == "" {
			return s, errors.New("Node.js is not installed")
		}
		if want := engineOf(it.Path); want != "" {
			if have := a.nodeVersion(node); have != "" && !ver.Satisfies(have, want) {
				return s, fmt.Errorf("%s %s needs Node.js %s, and this PC has %s", it.Name, it.Version, plainRange(want), have)
			}
		}
		s.Exe = node
		s.Args = append([]string{filepath.Join(it.Path, filepath.FromSlash(script))}, s.Args...)
		env["PATH"] = filepath.Dir(node) + string(os.PathListSeparator) + a.Sys.Env("PATH")
	case "uv", "pipx", "pip":
		s.Exe = filepath.Join(it.X["scripts"], a.Sys.Exe(t.Run.Bin))
		a.outside(it, env)
		if err := a.account(t, env); err != nil {
			return s, err
		}
	case "folder":
		s.Exe, s.Dir = it.X["python"], it.Path
		s.Args = append([]string{"-s", it.X["main"]}, s.Args...)
		if hold {
			s.Args = append(s.Args, t.Run.CPU...)
		}
	case "windows", "standalone", "ximium", "apt", "rpm", "pacman", "brew", "cask", "app":
		s.Exe = it.X["exe"]
	default:
		return s, errors.New("Ximium cannot start this kind of install")
	}
	if !sys.Exists(s.Exe) {
		return s, fmt.Errorf("%s is missing; reinstalling %s may help", filepath.Base(s.Exe), it.Name)
	}
	s.Env = a.Sys.Environ(env)
	return s, nil
}

// engineOf reads which Node.js versions a package supports.
func engineOf(dir string) string {
	var p struct {
		Engines struct {
			Node string `json:"node"`
		} `json:"engines"`
	}
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil || json.Unmarshal(b, &p) != nil {
		return ""
	}
	return p.Engines.Node
}

var reLower = regexp.MustCompile(`^>=\s*v?(\d+(?:\.\d+)*)$`)

// plainRange turns ">=24" into words, leaving anything harder as it is.
func plainRange(r string) string {
	if m := reLower.FindStringSubmatch(strings.TrimSpace(r)); m != nil {
		return strings.TrimSuffix(strings.TrimSuffix(m[1], ".0"), ".0") + " or newer"
	}
	return r
}

func (a *App) startItem(it *scan.Item) error {
	if it.Source == "container" {
		if err := docker.Start(a.ctx, it.X["container"]); err != nil {
			return dockerErr(err)
		}
		a.rescan("docker")
		return nil
	}
	if st := a.state(it.ID); st != nil && len(st.Procs) > 0 && !(it.Tool == "ollama" && len(st.Ports) == 0) {
		return nil // already running, or on its way
	}
	hold := a.hold()
	p := &pending{state: "starting", since: time.Now(), held: hold}
	a.liveMu.Lock()
	if q := a.pending[it.ID]; q != nil && q.state == "starting" {
		a.liveMu.Unlock()
		return nil // asked twice
	}
	a.pending[it.ID] = p
	a.liveMu.Unlock()
	a.wake()
	if t := catalog.Get(it.Tool); t != nil && a.isUnit(it) {
		item := *it
		go a.startUnit(&item, t, p)
		return nil
	}
	if err := a.launchService(it, p); err != nil {
		a.settle(it.ID, p)
		return err
	}
	return nil
}

func (a *App) launchService(it *scan.Item, p *pending) error {
	a.Sys.RefreshEnv()
	spec, err := a.startSpec(it, p.held)
	if err != nil {
		return err
	}
	t := catalog.Get(it.Tool)
	if n := a.portOf(t); n > 0 {
		who := a.portUser(n)
		for end := time.Now().Add(2 * time.Second); who != "" && time.Now().Before(end); who = a.portUser(n) {
			time.Sleep(100 * time.Millisecond) // it may have stopped only just now
		}
		if who != "" {
			return fmt.Errorf("port %d is already used by %s", n, who)
		}
	}
	pid, err := proc.Start(spec)
	if err != nil {
		return fmt.Errorf("%s could not start: %w", it.Name, err)
	}
	a.liveMu.Lock()
	p.pid, p.since = pid, time.Now()
	a.liveMu.Unlock()
	item := *it
	go a.awaitStart(&item, t, p, spec)
	return nil
}

// setPorts lists tools that are told to use another port than usual.
func (a *App) setPorts() map[string]int {
	out := map[string]int{}
	for tool, name := range map[string]string{"n8n": "N8N_PORT", "open-webui": "PORT", "langflow": "LANGFLOW_PORT", "openclaw": "OPENCLAW_GATEWAY_PORT"} {
		if n, err := strconv.Atoi(a.Sys.Env(name)); err == nil && n > 0 {
			out[tool] = n
		}
	}
	if u, err := url.Parse(a.ollamaURL()); err == nil {
		if n, err := strconv.Atoi(u.Port()); err == nil {
			out["ollama"] = n
		}
	}
	return out
}

func (a *App) portOf(t *catalog.Tool) int {
	if p := a.setPorts()[t.ID]; p > 0 {
		return p
	}
	return t.Run.Port
}

// portUser names the program that listens on a port already.
func (a *App) portUser(port int) string {
	for _, l := range proc.Listeners() {
		if l.Port != port {
			continue
		}
		ps, _ := a.table.List()
		for _, p := range ps {
			if p.PID == l.PID {
				return p.Name
			}
		}
		return "another program"
	}
	return ""
}

// awaitStart follows a service until it answers, gives up, or ends.
func (a *App) awaitStart(it *scan.Item, t *catalog.Tool, p *pending, spec proc.Spec) {
	defer a.settle(it.ID, p)
	const patience = 5 * time.Minute
	saved := false
	want := a.portOf(t)
	var heard time.Time // when its port opened
	for time.Since(p.since) < patience {
		select {
		case <-a.ctx.Done():
			return
		case <-time.After(300 * time.Millisecond):
		}
		a.liveMu.Lock()
		current := a.pending[it.ID] == p
		a.liveMu.Unlock()
		if !current {
			return // stopped meanwhile
		}
		ps, err := a.table.List()
		if err != nil {
			continue
		}
		tree := proc.Tree(ps, p.pid)
		if len(tree) == 0 {
			// Some launchers hand over to another program and leave.
			if now, _ := live.Match([]scan.Item{*it}, ps, nil, nil, a.Sys.SystemRoot, nil, nil); now[it.ID] != nil {
				tree = now[it.ID].Procs
			} else {
				a.notice("error", it.Name+" stopped right after starting", lastWords(spec.Log), it.ID)
				return
			}
		}
		if !saved {
			root := tree[len(tree)-1]
			a.liveMu.Lock()
			a.mine[it.ID] = started{root.PID, root.Start, p.held}
			a.saveStarted()
			a.liveMu.Unlock()
			saved = true
		}
		var ports []int
		for _, l := range proc.Listeners() {
			if slices.ContainsFunc(tree, func(x proc.Proc) bool { return x.PID == l.PID }) {
				ports = append(ports, l.Port)
			}
		}
		st := live.State{Ports: proc.SortPorts(ports)}
		port := st.Main(t, want)
		if want > 0 && port != want && time.Since(p.since) < 20*time.Second {
			port = 0 // a helper opened its port first
		}
		if port == 0 {
			if want == 0 && len(ports) == 0 && time.Since(p.since) > 2*time.Second {
				return // it has no port to wait for
			}
			continue
		}
		if heard.IsZero() {
			heard = time.Now()
		}
		if t.Run.Health == "" || time.Since(heard) > 45*time.Second || answers(a.ctx, port, t.Run.Health) {
			return
		}
	}
}

func answers(ctx context.Context, port int, path string) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1:"+strconv.Itoa(port)+path, nil)
	if err != nil {
		return false
	}
	res, err := local.Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode < 400
}

// local never goes through a proxy; it only talks to this PC.
var local = &http.Client{Transport: &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext, DisableKeepAlives: true}}

// tail returns the end of a file.
func tail(path string, limit int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	if st.Size() > limit {
		_, _ = f.Seek(st.Size()-limit, io.SeekStart)
	}
	b, _ := io.ReadAll(io.LimitReader(f, limit))
	s := strings.ToValidUTF8(string(b), "?")
	if st.Size() > limit {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
	}
	return proc.Plain(s)
}

// lastWords picks the lines of a log that most likely say what went wrong.
func lastWords(log string) string {
	lines := strings.Split(strings.TrimSpace(tail(log, 16<<10)), "\n")
	var out []string
	for i := len(lines) - 1; i >= 0 && len(out) < 4; i-- {
		l := strings.TrimSpace(lines[i])
		if l == "" || strings.HasPrefix(l, "at ") || strings.HasPrefix(l, "Node.js v") {
			continue
		}
		out = append(out, l)
	}
	slices.Reverse(out)
	for _, l := range lines { // an "Error: …" line beats whatever came last
		l = strings.TrimSpace(l)
		if strings.Contains(l, "Error: ") && len(l) < 300 {
			return l
		}
	}
	return strings.Join(out, "\n")
}

// stopItem ends a service: politely first, then not.
func (a *App) stopItem(it *scan.Item) error {
	if it.Source == "container" {
		a.setPending(it.ID, &pending{state: "stopping", since: time.Now()})
		go func() {
			defer a.setPending(it.ID, nil)
			if err := docker.Stop(a.ctx, it.X["container"]); err != nil {
				a.notice("error", it.Name+" did not stop", dockerErr(err).Error(), it.ID)
			}
			a.Eng.Scan(a.ctx, "docker")
		}()
		return nil
	}
	if it.Source == "wsl" {
		return a.runQuiet("wsl.exe", "--terminate", it.X["distro"])
	}
	st := a.state(it.ID)
	if st == nil || len(st.Procs) == 0 {
		a.setPending(it.ID, nil)
		return nil
	}
	p := &pending{state: "stopping", since: time.Now()}
	a.setPending(it.ID, p)
	go func() {
		defer a.settle(it.ID, p)
		if err := a.end(it, st.Procs); err != nil {
			a.notice("error", it.Name+" did not stop", err.Error(), it.ID)
		}
	}()
	return nil
}

// end stops a group of programs and waits until they are gone.
func (a *App) end(it *scan.Item, ps []proc.Proc) error {
	t := catalog.Get(it.Tool)
	ps, err := a.endUnits(it, slices.Clone(ps))
	if err != nil || len(ps) == 0 {
		return err
	}
	in := map[int]bool{}
	for _, p := range ps {
		in[p.PID] = true
	}
	grace := 12 * time.Second
	switch {
	case it.Tool == "docker":
		// Killing it could damage running containers.
		return a.stopDocker(it)
	case it.Tool == "ollama" && !a.Sys.Unix():
		// The tray program restarts the server when it goes away, so it has to
		// be first.
		grace = 0
		slices.SortStableFunc(ps, func(x, y proc.Proc) int {
			return b2i(strings.Contains(strings.ToLower(y.Name), "app")) - b2i(strings.Contains(strings.ToLower(x.Name), "app"))
		})
	case t != nil && t.Run != nil && t.Run.App || it.X["app"] != "":
		grace = 6 * time.Second
		if proc.CloseWindows(in) == 0 {
			grace = 0
		}
	default:
		if it.Tool == "n8n" {
			grace = 35 * time.Second // it lets running workflows finish
		}
		sent := false
		for _, p := range ps {
			if !in[p.PPID] && proc.Ask(p.PID) == nil {
				sent = true
			}
		}
		if !sent {
			grace = 0
		}
	}
	gone := func() bool {
		now, err := a.table.List()
		if err != nil {
			return false
		}
		for _, n := range now {
			for _, p := range ps {
				if n.PID == p.PID && n.Start == p.Start {
					return false
				}
			}
		}
		return true
	}
	for end := time.Now().Add(grace); time.Now().Before(end); {
		if gone() {
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	var first error
	for _, p := range ps {
		if err := proc.Kill(p); err != nil && first == nil {
			first = err
		}
	}
	for range 20 {
		if gone() {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	if first == nil {
		first = errors.New("it is still running")
	}
	return first
}

// stopDocker asks Docker Desktop to shut its containers and itself down.
func (a *App) stopDocker(it *scan.Item) error {
	cli := a.Sys.Which("docker")
	if cli == "" {
		cli = filepath.Join(filepath.Dir(it.X["exe"]), "resources", "bin", "docker.exe")
		if app := it.X["app"]; app != "" {
			cli = filepath.Join(app, "Contents", "Resources", "bin", "docker")
		}
	}
	if !sys.Exists(cli) {
		return errors.New("quit it from its icon next to the clock")
	}
	ctx, cancel := context.WithTimeout(a.ctx, 2*time.Minute)
	defer cancel()
	if err := proc.Run(ctx, proc.Job{Exe: cli, Args: []string{"desktop", "stop"}, Env: a.Sys.Environ(nil)}); err != nil {
		return errors.New("quit it from its icon next to the clock")
	}
	return nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// stopOther ends a server that belongs to no installed item.
func (a *App) stopOther(id string) error {
	a.liveMu.Lock()
	var o *live.Other
	for i := range a.others {
		if a.others[i].ID == id {
			o = &a.others[i]
		}
	}
	a.liveMu.Unlock()
	if o == nil {
		return nil
	}
	go func() {
		if err := a.end(&scan.Item{Name: o.Name}, o.Procs); err != nil {
			a.notice("error", o.Name+" did not stop", err.Error(), "")
		}
		a.wake()
	}()
	return nil
}

// restart stops an item and starts it again once it is gone.
func (a *App) restart(it *scan.Item) error {
	if it.Source == "container" {
		if err := docker.Do(a.ctx, "POST", "/containers/"+it.X["container"]+"/restart?t=10", nil, nil); err != nil {
			return dockerErr(err)
		}
		a.rescan("docker")
		return nil
	}
	st := a.state(it.ID)
	if st == nil || len(st.Procs) == 0 {
		return a.startItem(it)
	}
	a.setPending(it.ID, &pending{state: "stopping", since: time.Now()})
	go func() {
		err := a.end(it, st.Procs)
		a.setPending(it.ID, nil)
		a.look(a.ctx)
		if err == nil {
			err = a.startItem(it)
		}
		if err != nil {
			a.notice("error", it.Name+" did not restart", err.Error(), it.ID)
		}
	}()
	return nil
}

func dockerErr(err error) error {
	if strings.Contains(err.Error(), "permission denied") {
		return errors.New("Docker runs, but your account may not use it yet. Install Docker from the Install page to change that, or run: sudo usermod -aG docker $USER")
	}
	if s := err.Error(); strings.Contains(s, "docker_engine") || strings.Contains(s, "docker.sock") || strings.Contains(s, "no Docker engine") {
		return errors.New("Docker is not running")
	}
	return err
}

func (a *App) runQuiet(exe string, args ...string) error {
	ctx, cancel := context.WithTimeout(a.ctx, 60*time.Second)
	defer cancel()
	var last string
	err := proc.Run(ctx, proc.Job{Exe: exe, Args: args, Env: a.Sys.Environ(nil), Line: func(s string, _ bool) { last = s }})
	if err != nil && last != "" {
		return errors.New(last)
	}
	return err
}

// openTerminal opens a tool's command in a terminal window.
func (a *App) openTerminal(it *scan.Item, dir string) error {
	a.Sys.RefreshEnv()
	if dir == "" {
		dir = a.settings().Folder
	}
	if !sys.IsDir(dir) {
		dir = a.Sys.Home
	}
	open := func(cmd ...string) error {
		env, note := a.quiet()
		return shell.Terminal(dir, env, note, cmd)
	}
	switch {
	case it.Source == "venv":
		env, note := a.quiet()
		script := filepath.Join(it.Path, "Scripts", "activate.bat")
		if a.Sys.Unix() {
			script = filepath.Join(it.Path, "bin", "activate")
		}
		return shell.TerminalIn(filepath.Dir(it.Path), env, note, script)
	case it.Source == "wsl":
		return open("wsl.exe", "-d", it.X["distro"])
	case it.X["python"] != "" && it.Tool == "python":
		return open(it.X["python"])
	}
	t := catalog.Get(it.Tool)
	if t == nil || t.Cmd == "" {
		return errors.New("this has no command to run")
	}
	cmd := strings.Fields(t.Cmd)
	// The full path works even when a fresh install is not on PATH yet.
	if a.Sys.Unix() {
		if p := a.commandOf(it, cmd[0]); p != "" && a.Sys.Which(cmd[0]) != p {
			cmd[0] = p
		}
		return open(cmd...)
	}
	switch it.Source {
	case "uv", "pipx", "pip":
		if p := filepath.Join(it.X["scripts"], cmd[0]+".exe"); sys.Exists(p) {
			cmd[0] = p
		}
	case "standalone":
		if it.X["exe"] != "" {
			cmd[0] = it.X["exe"]
		}
	case "npm":
		if p := filepath.Join(it.X["prefix"], cmd[0]+".cmd"); sys.Exists(p) {
			cmd[0] = p
		}
	}
	return open(cmd...)
}

// quiet is the environment for a terminal, and what to say in it: while the
// GPU hold is on, nothing there finds the graphics card.
func (a *App) quiet() (env []string, note string) {
	if !a.hold() {
		return a.Sys.Environ(nil), ""
	}
	set := maps.Clone(gpuOff)
	if !a.Sys.Unix() { // Linux on Windows only gets the variables that are named here
		set["WSLENV"] = strings.TrimPrefix(a.Sys.Env("WSLENV")+":CUDA_VISIBLE_DEVICES:HIP_VISIBLE_DEVICES", ":")
	}
	return a.Sys.Environ(set), "GPU hold is on in Ximium: what runs in this window does not see the graphics card."
}
