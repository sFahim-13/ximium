//go:build !windows

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ximium/internal/catalog"
	"ximium/internal/fixture"
	"ximium/internal/proc"
	"ximium/internal/scan"
	"ximium/internal/sys"
	"ximium/internal/tasks"
)

func TestMain(m *testing.M) {
	fixture.Act()
	os.Setenv("XIMIUM_DOCKER", "/nowhere/docker.sock")
	openStore()
	os.Exit(m.Run())
}

type event struct {
	name string
	data any
}

type rig struct {
	*App
	t      *testing.T
	root   string
	mu     sync.Mutex
	events []event
}

func newRig(t *testing.T, env ...string) *rig {
	t.Helper()
	return rigOf(t, fixture.Build, env...)
}

// alone lets only one test at a time start services with ports of their own,
// such as 5678 for n8n.
func alone(t *testing.T) {
	services.Lock()
	t.Cleanup(services.Unlock)
}

var (
	services sync.Mutex
	lastPort atomic.Int32
)

// freePort returns an address nobody uses. Its port lies below those that the
// system hands out for connections, where another test could get it by chance.
func freePort(t *testing.T) string {
	t.Helper()
	for range 500 {
		at := fmt.Sprintf("127.0.0.1:%d", 21000+lastPort.Add(1))
		if l, err := net.Listen("tcp", at); err == nil {
			l.Close()
			return at
		}
	}
	t.Fatal("no free port")
	return ""
}

// folder is like t.TempDir, but has patience with programs that are just ending
// and still write into it.
func folder(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ximium")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for range 50 {
			if os.RemoveAll(dir) == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
	return dir
}

func rigOf(t *testing.T, build func(string) error, env ...string) *rig {
	t.Helper()
	t.Parallel()
	root := sys.Real(folder(t))
	host := freePort(t) // for the made-up Ollama
	if err := build(root); err != nil {
		t.Fatal(err)
	}
	if err := fixture.Arm(root); err != nil {
		t.Fatal(err)
	}
	s := fixture.System(root)
	vars := map[string]string{}
	for _, kv := range append(s.Environ(nil), append(env, "OLLAMA_HOST="+host)...) {
		k, v, _ := strings.Cut(kv, "=")
		vars[k] = v
	}
	s.SetEnv(vars)
	r := &rig{App: New(s), t: t, root: root}
	r.Emit = func(n string, d any) {
		r.mu.Lock()
		r.events = append(r.events, event{n, d})
		r.mu.Unlock()
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.ctx = ctx
	t.Cleanup(func() { cancel(); r.Close(); fixture.Tidy(root) })
	r.Eng.Scan(ctx)
	return r
}

func (r *rig) item(id string) scan.Item {
	r.t.Helper()
	it, ok := r.Eng.Find(id)
	if !ok {
		r.t.Fatalf("no item %q", id)
	}
	return it
}

func (r *rig) byName(name, source string) scan.Item {
	r.t.Helper()
	for _, it := range r.Eng.Items() {
		if it.Name == name && it.Source == source {
			return it
		}
	}
	r.t.Fatalf("no %s item called %q", source, name)
	return scan.Item{}
}

func (r *rig) call(method string, args any) any {
	r.t.Helper()
	b, _ := json.Marshal(args)
	out, err := r.Call(method, string(b))
	if err != nil {
		r.t.Fatalf("%s %s: %v", method, b, err)
	}
	return out
}

func (r *rig) fails(method string, args any, want string) {
	r.t.Helper()
	b, _ := json.Marshal(args)
	_, err := r.Call(method, string(b))
	if err == nil || !strings.Contains(err.Error(), want) {
		r.t.Fatalf("%s %s: got %v, want an error with %q", method, b, err, want)
	}
}

func (r *rig) finish(v any) tasks.Task {
	r.t.Helper()
	id := v.(tasks.Task).ID
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		for _, t := range r.Tasks.List() {
			if t.ID == id && !t.Active() {
				return t
			}
		}
	}
	r.t.Fatalf("task %s did not finish: %+v", id, r.Tasks.List())
	return tasks.Task{}
}

func (r *rig) done(v any) tasks.Task {
	r.t.Helper()
	t := r.finish(v)
	if t.State != tasks.Done {
		l, _ := r.Tasks.Log(t.ID, 0)
		r.t.Fatalf("%s %s: %s %q\n%s", t.Kind, t.Title, t.State, t.Err, strings.Join(l, "\n"))
	}
	return t
}

func (r *rig) log(id string) string {
	l, _ := r.Tasks.Log(id, 0)
	return strings.Join(l, "\n")
}

func (r *rig) notices() (out []Notice) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.events {
		if n, ok := e.data.(Notice); ok {
			out = append(out, n)
		}
	}
	return
}

func (r *rig) waitFor(what string, ok func() bool) {
	r.t.Helper()
	for end := time.Now().Add(12 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	r.t.Fatalf("still waiting for: %s; notices %+v", what, r.notices())
}

func (r *rig) running(id string) bool {
	r.look(r.ctx)
	st := r.state(id)
	return st != nil && st.State == "running"
}

func TestInstallTools(t *testing.T) {
	r := newRig(t)
	for _, c := range []struct{ tool, source, version string }{
		{"jan", "windows", "9.9.0"}, {"node-red", "npm", "99.1.0"}, {"open-webui", "uv", "99.0.0"},
	} {
		p := r.call("plan", map[string]any{"tool": c.tool}).(Plan)
		if p.Ask || p.Stop != "" || len(p.Steps) != 1 {
			t.Errorf("%s: plan %+v", c.tool, p)
		}
		task := r.done(r.call("install", map[string]any{"tool": c.tool}))
		it := r.item(task.Item)
		if it.Tool != c.tool || it.Source != c.source || it.Version != c.version {
			t.Errorf("%s: got %+v", c.tool, it)
		}
		if task.Progress != 1 || task.Step != "" {
			t.Errorf("%s: task left at %+v", c.tool, task)
		}
	}
	// winget's bar goes to the progress, not line by line into the log.
	for _, task := range r.Tasks.List() {
		if n := strings.Count(r.log(task.ID), "█"); n > 40 {
			t.Errorf("%s: the log is full of progress bars (%d blocks)", task.Title, n)
		}
	}
	r.fails("install", map[string]any{"tool": "chatgpt"}, "its own site")
	r.fails("install", map[string]any{"tool": "nope"}, "does not know")
}

func TestInstallPackages(t *testing.T) {
	r := newRig(t)
	task := r.done(r.call("install.package", map[string]any{"via": "npm", "name": "@scope/thing"}))
	if it := r.item(task.Item); it.Name != "@scope/thing" || it.Version != "99.1.0" {
		t.Errorf("npm: %+v", it)
	}
	task = r.done(r.call("install.package", map[string]any{"via": "uv", "name": "ruff"}))
	if it := r.item(task.Item); it.Name != "ruff" || it.Source != "uv" {
		t.Errorf("uv: %+v", it)
	}
	r.done(r.call("install.package", map[string]any{"via": "winget", "name": "Obsidian.Obsidian"}))
	r.byName("Obsidian", "windows")

	// What winget only unpacked it takes away again, without a window that asks.
	r.done(r.call("install.package", map[string]any{"via": "winget", "name": "OpenAI.Codex"}))
	r.done(r.call("act", map[string]any{"id": r.byName("Codex", "windows").ID, "action": "uninstall"}))
	for _, it := range r.Eng.Items() {
		if it.Name == "Codex" && it.Source == "windows" {
			t.Errorf("still there: %+v", it)
		}
	}

	bad := r.finish(r.call("install.package", map[string]any{"via": "npm", "name": "missing-thing"}))
	if bad.State != tasks.Failed || bad.Err != "npm has no package with that name" {
		t.Errorf("missing npm package: %+v", bad)
	}
	bad = r.finish(r.call("install.package", map[string]any{"via": "uv", "name": "missing"}))
	if bad.State != tasks.Failed || !strings.HasPrefix(bad.Err, "No solution found") {
		t.Errorf("missing uv package: %+v", bad)
	}
	bad = r.finish(r.call("install.package", map[string]any{"via": "winget", "name": "Broken.App"}))
	if bad.State != tasks.Failed {
		t.Errorf("broken installer: %+v", bad)
	}
	for _, c := range [][2]string{{"npm", "a b"}, {"npm", "--global"}, {"npm", "../x"}, {"npm", "x;calc"}, {"uv", "x --index-url=http://evil"}, {"winget", "x&calc"}, {"winget", "-h"}, {"ollama", "a b"}, {"ollama", "../../x"}} {
		r.fails("install.package", map[string]any{"via": c[0], "name": c[1]}, "not a valid name")
	}
	r.fails("install.package", map[string]any{"via": "curl", "name": "x"}, "cannot install")
}

// A part that npm cannot build is no reason to fail when the tool works without.
func TestSpareParts(t *testing.T) {
	r := newRig(t)
	dir := filepath.Join(scan.GlobalModules(r.Sys, scan.NpmPrefix(r.Sys)), "some-tool")
	part := filepath.Join(dir, "node_modules", "needs-a-compiler")
	install := func() tasks.Task {
		r.write(filepath.Join(part, "index.js"), "x")
		return r.finish(r.Tasks.Add(tasks.Spec{Kind: "install", Title: "Some tool", Lane: "install", Run: func(ctx context.Context, run *tasks.Run) error {
			return r.npmInstall(ctx, run, "some-tool", "", []string{"esbuild", "needs-a-compiler"})
		}}))
	}
	if got := install(); got.State != "failed" {
		t.Errorf("a part it needs is missing, and the install is %s", got.State)
	}
	r.write(filepath.Join(dir, "package.json"), `{"optionalDependencies": {"needs-a-compiler": "^1.0.0"}}`)
	if got := install(); got.State != "done" || !strings.Contains(r.log(got.ID), "needs-a-compiler is left out") {
		t.Errorf("%s %s\n%s", got.State, got.Err, r.log(got.ID))
	}
	if sys.Exists(part) {
		t.Error("half a part is still there")
	}
}

func TestLogin(t *testing.T) {
	r := newRig(t)
	tool := catalog.Get("langflow")
	env := map[string]string{}
	if err := r.account(tool, env); err != nil || len(env["LANGFLOW_SUPERUSER_PASSWORD"]) != 16 {
		t.Fatalf("%v %v", env, err)
	}
	again := map[string]string{}
	if err := r.account(tool, again); err != nil || !maps.Equal(env, again) {
		t.Errorf("the second start uses another password: %v and %v, %v", env, again, err)
	}
	none := map[string]string{}
	if err := r.account(catalog.Get("n8n"), none); err != nil || len(none) > 0 {
		t.Errorf("n8n gets %v", none)
	}
	t.Run("own", func(t *testing.T) {
		if err := newRig(t, "LANGFLOW_AUTO_LOGIN=true").account(tool, none); err != nil || len(none) > 0 {
			t.Errorf("%v although the person has seen to it", none)
		}
	})
}

func TestUpdate(t *testing.T) {
	r := newRig(t)
	// npm holds back a set-up step; the task says so and offers to run it.
	v := r.byName("vercel", "npm")
	task := r.done(r.call("act", map[string]any{"id": v.ID, "action": "update"}))
	if got := r.item(v.ID).Version; got != "99.1.0" {
		t.Errorf("vercel is at %s", got)
	}
	if task.Fix == nil || !strings.Contains(task.Note, "esbuild") {
		t.Fatalf("no word about the held step: %+v", task)
	}
	task = r.done(r.call(task.Fix.Method, task.Fix.Args))
	if task.Fix != nil || !strings.Contains(r.log(task.ID), "npm-cli.js\" rebuild esbuild ") {
		t.Errorf("second try: %+v\n%s", task, r.log(task.ID))
	}

	a := r.byName("Aider", "uv")
	r.done(r.call("act", map[string]any{"id": a.ID, "action": "update"}))
	if got := r.item(a.ID).Version; got != "99.0.0" {
		t.Errorf("aider is at %s", got)
	}
	p := r.byName("fastapi", "pip")
	r.done(r.call("act", map[string]any{"id": p.ID, "action": "update"}))
	if got := r.item(p.ID).Version; got != "99.0.0" {
		t.Errorf("fastapi is at %s", got)
	}

	// winget programs can only be updated once winget has said how.
	vlc := r.byName("VLC media player", "windows")
	r.fails("act", map[string]any{"id": vlc.ID, "action": "update"}, "no update")
	up := r.wingetUpdates(r.ctx, r.winget(), r.Eng.Items())
	if up[vlc.ID] != (Update{"3.0.24", "VideoLAN.VLC"}) || len(up) != 3 {
		t.Fatalf("winget updates: %+v", up)
	}
	r.updates.Items = up
	r.done(r.call("act", map[string]any{"id": vlc.ID, "action": "update"}))
	if got := r.item(vlc.ID).Version; got != "3.0.24" {
		t.Errorf("VLC is at %s", got)
	}
	r.waitFor("the update to leave the list", func() bool { return r.wingetID(vlc.ID) == "" })
}

func TestRemove(t *testing.T) {
	r := newRig(t)
	for _, c := range [][3]string{
		{"pm2", "npm", "uninstall"}, {"Aider", "uv", "uninstall"}, {"moviepy", "pip", "uninstall"}, {"VLC media player", "windows", "uninstall"},
		{"gpt-oss-20b-Q4_K_M", "lmstudio", "delete"}, {"faster-whisper-large-v3", "huggingface", "delete"}, {"llama3.2:3b", "ollama", "delete"},
	} {
		it := r.byName(c[0], c[1])
		r.done(r.call("act", map[string]any{"id": it.ID, "action": c[2]}))
		if _, ok := r.Eng.Find(it.ID); ok {
			t.Errorf("%s is still listed", c[0])
		}
	}
	lm := filepath.Join(r.Sys.Home, ".lmstudio", "models")
	if sys.Exists(filepath.Join(lm, "unsloth", "gpt-oss-20b-GGUF")) || !sys.Exists(filepath.Join(lm, "unsloth", "GLM-4.7-GGUF")) {
		t.Error("the wrong folders were tidied up")
	}
	// Ollama was only started for the delete.
	r.waitFor("Ollama to end", func() bool { return !r.running(r.byName("Ollama", "windows").ID) })

	for _, d := range []string{r.Sys.Home, r.root, "/", r.Sys.Local, scan.HFCache(r.Sys), filepath.Dir(scan.HFCache(r.Sys)), r.Sys.SystemRoot, filepath.Join(r.Sys.SystemRoot, "x"), "relative", filepath.Join(r.root, "nothing", "here")} {
		if r.safeToDelete(d) {
			t.Errorf("would delete %s", d)
		}
	}
	if d := filepath.Join(r.root, "Projects", "scraper", "venv"); !r.safeToDelete(d) {
		t.Errorf("would not delete %s", d)
	}
	r.fails("act", map[string]any{"id": "npm:x:gone", "action": "uninstall"}, "no longer installed")
	r.fails("act", map[string]any{"id": r.byName("jq", "choco").ID, "action": "uninstall"}, "not possible")
}

func TestServices(t *testing.T) {
	r := newRig(t)
	alone(t)
	n8n := r.byName("n8n", "npm")
	act := func(id, action string) { t.Helper(); r.call("act", map[string]any{"id": id, "action": action}) }

	act(n8n.ID, "start")
	if st := r.stateNow(n8n.ID); st != "starting" {
		t.Errorf("right after start it is %q", st)
	}
	r.waitFor("n8n to run", func() bool { return r.running(n8n.ID) })
	st := r.state(n8n.ID)
	if st.URL != "http://localhost:5678" || !st.Mine || !st.Held || st.Count != 1 || st.Open {
		t.Errorf("n8n: %+v", st)
	}
	log := r.call("log", map[string]any{"id": n8n.ID}).(map[string]any)
	if !strings.Contains(log["text"].(string), "no GPU here") || log["mine"] != true {
		t.Errorf("log: %+v", log)
	}
	act(n8n.ID, "start") // a second click changes nothing
	if st := r.stateNow(n8n.ID); st != "running" {
		t.Errorf("a second start made it %q", st)
	}
	pid := st.PID

	act(n8n.ID, "restart")
	r.waitFor("n8n to come back", func() bool { return r.running(n8n.ID) && r.state(n8n.ID).PID != pid })

	// Updating stops it and brings it back.
	pid = r.state(n8n.ID).PID
	r.done(r.call("act", map[string]any{"id": n8n.ID, "action": "update"}))
	r.waitFor("n8n to run after the update", func() bool { return r.running(n8n.ID) && r.state(n8n.ID).PID != pid })
	if got := r.item(n8n.ID).Version; got != "99.1.0" {
		t.Errorf("n8n is at %s", got)
	}

	act(n8n.ID, "stop")
	r.waitFor("n8n to stop", func() bool { r.look(r.ctx); return r.state(n8n.ID) == nil })
	if b, _ := os.ReadFile(r.file("logs/n8n.log")); !strings.Contains(string(b), "Stopping") {
		t.Errorf("it was not asked politely: %s", b)
	}

	// One that fails at once says why.
	oc := r.byName("OpenClaw", "npm")
	act(oc.ID, "start")
	r.waitFor("the bad news", func() bool { return len(r.notices()) > 0 })
	if n := r.notices()[0]; n.Kind != "error" || !strings.Contains(n.Title, "OpenClaw stopped right after starting") || !strings.Contains(n.Text, "no config found") {
		t.Errorf("notice: %+v", n)
	}

	// A taken port is reported before anything starts.
	l, err := net.Listen("tcp", "127.0.0.1:20128")
	if err == nil {
		defer l.Close()
		r.fails("act", map[string]any{"id": r.byName("OmniRoute", "npm").ID, "action": "start"}, "port 20128 is already used by")
	}

	// GPU hold: ComfyUI gets --cpu, or the stand-in refuses to run.
	_ = scan.SaveDrives(r.Sys, scan.WalkDrives(r.ctx, r.Sys, false, false))
	r.Eng.Scan(r.ctx, "files")
	c := r.byName("ComfyUI", "folder")
	act(c.ID, "start")
	r.waitFor("ComfyUI to run", func() bool { return r.running(c.ID) })
	act(c.ID, "stop")
	r.waitFor("ComfyUI to stop", func() bool { r.look(r.ctx); return r.state(c.ID) == nil })
	r.fails("act", map[string]any{"id": r.byName("gemma4:e4b", "ollama").ID, "action": "run"}, "GPU hold is on")
}

func (r *rig) stateNow(id string) string {
	r.look(r.ctx)
	if st := r.state(id); st != nil {
		return st.State
	}
	return ""
}

func TestPull(t *testing.T) {
	r := newRig(t)
	task := r.done(r.call("pull", map[string]any{"name": "qwen3.5:4b"}))
	if task.Item != "ollama:qwen3.5:4b" || r.item(task.Item).Size < 3e9 {
		t.Errorf("pulled: %+v", task)
	}
	task = r.done(r.call("pull", map[string]any{"name": "bge-m3"}))
	if task.Item != "ollama:bge-m3:latest" {
		t.Errorf("pulled: %+v", task)
	}
	r.item(task.Item)
	if bad := r.finish(r.call("pull", map[string]any{"name": "missing"})); bad.State != tasks.Failed || bad.Err != "Ollama has no model with that name" {
		t.Errorf("missing model: %+v", bad)
	}
	if bad := r.finish(r.call("pull", map[string]any{"name": "huge"})); bad.State != tasks.Failed || !strings.Contains(bad.Err, "This model needs") {
		t.Errorf("huge model: %+v", bad)
	}
	r.fails("pull", map[string]any{"name": "a model"}, "not a valid name")

	// A running Ollama shows what it has loaded, and can let go of it.
	o := r.byName("Ollama", "windows")
	r.call("act", map[string]any{"id": o.ID, "action": "start"})
	r.waitFor("Ollama to run", func() bool { return r.running(o.ID) })
	if l := r.state(o.ID).Loaded; len(l) != 0 {
		t.Errorf("GPU hold did not reach Ollama: %+v", l)
	}
	r.call("act", map[string]any{"id": "ollama:gemma4:e4b", "action": "unload"})
	r.call("act", map[string]any{"id": o.ID, "action": "stop"})
	r.waitFor("Ollama to stop", func() bool { r.look(r.ctx); return r.state(o.ID) == nil })
}

func TestCancel(t *testing.T) {
	r := newRig(t, "XIMIUM_FAKE_PACE=1")
	v := r.call("install", map[string]any{"tool": "jan"}).(tasks.Task)
	r.waitFor("some progress", func() bool { return r.Tasks.List()[0].Progress > 0.05 })
	if s := r.Tasks.List()[0].Step; !strings.HasPrefix(s, "Downloading Jan · ") || !strings.Contains(s, "MB") {
		t.Errorf("step: %q", s)
	}
	r.call("task.cancel", map[string]any{"id": v.ID})
	if got := r.finish(v); got.State != tasks.Cancelled {
		t.Errorf("got %+v", got)
	}
	r.waitFor("winget to end", func() bool {
		ps, _ := r.table.List()
		return !slices.ContainsFunc(ps, func(p proc.Proc) bool { return strings.HasPrefix(p.Exe, r.root) && strings.Contains(p.Exe, "winget") })
	})
}

func TestBootAndSettings(t *testing.T) {
	r := newRig(t)
	b := r.call("boot", nil).(Boot)
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"SECRET", "encryptionKey", "unins000"} {
		if strings.Contains(string(raw), s) {
			t.Errorf("the window was sent %q", s)
		}
	}
	if !b.Settings.HoldGPU || len(b.Sources) < 14 || len(b.Tools) < 50 || len(b.Models) < 20 || !b.Winget {
		t.Errorf("boot: %d sources, %d tools, %d models, %+v", len(b.Sources), len(b.Tools), len(b.Models), b.Settings)
	}
	r.call("settings", map[string]any{"set": map[string]any{"holdGpu": false, "theme": "pink"}})
	r.call("updates.skip", map[string]any{"item": "x", "version": "2"})
	s := New(r.Sys).settings()
	if s.HoldGPU || s.Theme != "system" || !s.Updates || s.SkipUpdates["x"] != "2" {
		t.Errorf("settings after a restart: %+v", s)
	}
	// The list is there at once after a restart, actions included.
	r.Close()
	again := New(r.Sys)
	it, ok := again.Eng.Find(r.byName("n8n", "npm").ID)
	if !ok || it.X["bins"] == "" || !slices.Contains(it.Can, "start") {
		t.Errorf("after a restart: %+v", it)
	}

	w := r.call("workflows", nil).([]Workflow)
	if len(w) != 5 || !w[0].Active || w[4].Active {
		t.Errorf("workflows: %+v", w)
	}
	docs := filepath.Join(r.Sys.Home, "Documents")
	_ = os.MkdirAll(docs, 0o755)
	r.done(r.call("act", map[string]any{"id": r.byName("n8n", "npm").ID, "action": "backup"}))
	if m, _ := filepath.Glob(filepath.Join(docs, "Ximium backups", "n8n *", "*.json")); len(m) != 3 {
		t.Errorf("backup files: %v", m)
	}
	r.fails("open", map[string]any{"url": "file:///C:/Windows/System32/calc.exe"}, "not a web address")
	r.fails("open", map[string]any{"url": "calc.exe"}, "not a web address")
	r.fails("nonsense", nil, "unknown request")
}

// Installs made outside Ximium show up on their own.
func TestNoticesChanges(t *testing.T) {
	r := newRig(t)
	go r.watchLoop(r.ctx)
	time.Sleep(1300 * time.Millisecond)
	dir := filepath.Join(r.Sys.Roaming, "npm", "node_modules", "from-outside")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"from-outside","version":"1.0.0"}`), 0o644)
	r.waitFor("the new package", func() bool {
		return slices.ContainsFunc(r.Eng.Items(), func(it scan.Item) bool { return it.Name == "from-outside" })
	})
}

func TestSizes(t *testing.T) {
	r := newRig(t)
	go r.sizeLoop(r.ctx)
	it := r.byName("typescript", "npm")
	r.waitFor("a size", func() bool { return r.item(it.ID).Size > 0 })
	r.Eng.Scan(r.ctx, "npm")
	if r.item(it.ID).Size == 0 {
		t.Error("the size was forgotten by the next scan")
	}
}

func TestTexts(t *testing.T) {
	for n, want := range map[int64]string{5: "5 B", 1500: "1.5 KB", 3 << 20: "3.0 MB", 250 << 20: "250 MB", 18 << 30: "18 GB", 5000 << 30: "5000 GB"} {
		if got := bytesText(n); got != want {
			t.Errorf("%d: %q, want %q", n, got, want)
		}
	}
	for r, want := range map[string]string{">=24": "24 or newer", ">=20.0.0": "20 or newer", ">= 22.9": "22.9 or newer", ">=24.16 <25 || >=26.1": ">=24.16 <25 || >=26.1"} {
		if got := plainRange(r); got != want {
			t.Errorf("%q: %q, want %q", r, got, want)
		}
	}
	for h, want := range map[string]string{"": "http://127.0.0.1:11434", "0.0.0.0": "http://127.0.0.1:11434", ":9000": "http://127.0.0.1:9000", "http://10.0.0.5:80/": "http://10.0.0.5:80"} {
		s := sys.Fake(t.TempDir())
		s.SetEnv(map[string]string{"OLLAMA_HOST": h})
		if got := (&App{Sys: s}).ollamaURL(); got != want {
			t.Errorf("%q: %q, want %q", h, got, want)
		}
	}
}
