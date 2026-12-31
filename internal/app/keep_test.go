//go:build !windows

package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ximium/internal/tasks"
)

func (r *rig) write(path, text string) {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) has(path, text string) {
	r.t.Helper()
	if b, err := os.ReadFile(path); err != nil || string(b) != text {
		r.t.Errorf("%s: %q %v, want %q", path, b, err, text)
	}
}

func (r *rig) act(id, action string) string {
	r.t.Helper()
	return r.done(r.call("act", map[string]string{"id": id, "action": action})).Note
}

func (r *rig) dataDir(id string) string {
	r.t.Helper()
	it := r.item(id)
	spec, err := r.startSpec(&it, false)
	if err != nil {
		r.t.Fatal(err)
	}
	for _, kv := range spec.Env {
		if v, ok := strings.CutPrefix(kv, "DATA_DIR="); ok {
			return v
		}
	}
	return ""
}

// Chats of Open WebUI must survive whatever Ximium does with the program, on
// every system.
func TestKeepChats(t *testing.T) {
	for name, rig := range map[string]func(*testing.T, ...string) *rig{"windows": newRig, "linux": linuxRig} {
		t.Run(name, func(t *testing.T) {
			r := rig(t)
			out := filepath.Join(r.Sys.Home, ".open-webui")
			id := r.done(r.call("install", map[string]string{"tool": "open-webui"})).Item
			if got := r.dataDir(id); got != out {
				t.Errorf("a fresh install saves into %q", got)
			}
			it := r.item(id)
			site := r.siteOf(&it)
			data := filepath.Join(site, "open_webui", "data")
			r.write(filepath.Join(data, "readme.txt"), "came with it")
			if got := r.dataDir(id); got != out {
				t.Errorf("with nothing but its own file it saves into %q", got)
			}

			// Somebody started it without Ximium: it stays where it is.
			r.write(filepath.Join(data, "webui.db"), "chats")
			r.write(filepath.Join(data, "uploads", "a.pdf"), "document")
			if got := r.dataDir(id); got != "" {
				t.Errorf("the chats it has are no longer used: %q", got)
			}
			r.done(r.Tasks.Add(tasks.Spec{Kind: "update", Title: "Keep", Lane: "files", Run: func(_ context.Context, run *tasks.Run) error {
				back, err := r.keep(run, "open-webui", site)
				if err == nil {
					r.has(filepath.Join(out, "webui.db"), "chats")
					back(site)
				}
				return err
			}}))
			r.has(filepath.Join(data, "webui.db"), "chats")
			r.has(filepath.Join(data, "uploads", "a.pdf"), "document")
			if _, err := os.Stat(out); err == nil {
				t.Error("the folder outside is still there")
			}

			// An update that builds the program folder anew.
			if note := r.act(id, "update"); !strings.Contains(note, out) {
				t.Errorf("note after the update: %q", note)
			}
			r.has(filepath.Join(out, "webui.db"), "chats")
			if got := r.dataDir(id); got != out {
				t.Errorf("after the update it saves into %q", got)
			}

			// An uninstall next to a folder with other chats.
			r.write(filepath.Join(data, "webui.db"), "newer")
			if note := r.act(id, "uninstall"); !strings.Contains(note, out+"-2.") {
				t.Errorf("note after the uninstall: %q", note)
			}
			r.has(filepath.Join(out, "webui.db"), "chats")
			r.has(filepath.Join(out+"-2", "webui.db"), "newer")
			if _, err := os.Stat(site); err == nil {
				t.Error("it was not uninstalled")
			}
		})
	}
}

// The package langflow has no command any more, and uv throws the whole folder
// away when somebody updates to such a version.
func TestLangflowMoves(t *testing.T) {
	r := linuxRig(t)
	tools := filepath.Join(r.Sys.Local, "uv", "tools")
	old := filepath.Join(tools, "langflow")
	site := filepath.Join(old, "lib", "python3.12", "site-packages")
	r.write(filepath.Join(old, "uv-receipt.toml"), "[tool]\n")
	r.write(filepath.Join(old, "pyvenv.cfg"), "version_info = 3.12.12\n")
	r.write(filepath.Join(old, "bin", "langflow"), "")
	r.write(filepath.Join(site, "langflow-1.9.6.dist-info", "METADATA"), "Name: langflow\nVersion: 1.9.6\n\n")
	r.write(filepath.Join(site, "langflow", "langflow.db"), "flows")
	r.write(filepath.Join(site, "langflow", "langflow.db-wal"), "more")
	r.Eng.Scan(r.ctx)
	it := r.byName("Langflow", "uv")
	note := r.act(it.ID, "update")
	dir := filepath.Join(r.Sys.Home, ".cache", "langflow")
	if !strings.Contains(note, dir) {
		t.Errorf("note: %q", note)
	}
	r.has(filepath.Join(dir, "langflow.db"), "flows")
	r.has(filepath.Join(dir, "langflow.db-wal"), "more")
	if _, err := os.Stat(old); err == nil {
		t.Error("the old copy is still there")
	}
	now := r.byName("Langflow", "uv")
	if now.X["pkg"] != "langflow-base" || now.Version != "99.0.0" {
		t.Errorf("afterwards: %+v", now)
	}
}

// A Python from uv goes only when nothing runs with it.
func TestRemovePython(t *testing.T) {
	r := linuxRig(t)
	py := r.byName("Python", "uv-python")
	if g := r.call("goes", map[string]string{"id": py.ID}).(Goes); !strings.Contains(g.Stop, "Aider") {
		t.Errorf("goes: %+v", g)
	}
	task := r.finish(r.call("act", map[string]string{"id": py.ID, "action": "uninstall"}))
	if !strings.Contains(task.Err, "would stop working") {
		t.Errorf("removed although it is in use: %+v", task)
	}
	for _, it := range r.Eng.Items() {
		if it.Source == "uv" {
			r.act(it.ID, "uninstall")
		}
	}
	if g := r.call("goes", map[string]string{"id": py.ID}).(Goes); g.Stop != "" {
		t.Errorf("goes: %+v", g)
	}
	r.act(py.ID, "uninstall")
	if _, ok := r.Eng.Find(py.ID); ok {
		t.Error("it is still listed")
	}
}

func TestRemoveClaudeCode(t *testing.T) {
	r := linuxRig(t)
	it := r.byName("Claude Code", "standalone")
	r.act(it.ID, "uninstall")
	if _, err := os.Lstat(it.Path); err == nil {
		t.Error("its command is still there")
	}
	if _, err := os.Stat(filepath.Join(r.Sys.Home, ".local", "share", "claude")); err == nil {
		t.Error("its folder is still there")
	}
	if _, ok := r.Eng.Find(it.ID); ok {
		t.Error("it is still listed")
	}
}
