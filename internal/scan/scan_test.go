//go:build !windows

package scan

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"ximium/internal/fixture"
	"ximium/internal/sys"
)

func machine(t *testing.T) *sys.System {
	t.Helper()
	root := sys.Real(t.TempDir()) // on a Mac it lies behind a link
	if err := fixture.Build(root); err != nil {
		t.Fatal(err)
	}
	return sys.Fake(root)
}

func TestEverything(t *testing.T) {
	s := machine(t)
	e := New(s)
	ctx := context.Background()
	if err := SaveDrives(s, WalkDrives(ctx, s, false, false)); err != nil {
		t.Fatal(err)
	}
	e.Scan(ctx)
	e.Scan(ctx, "files")
	byID := map[string]Item{}
	byName := map[string][]Item{}
	for _, r := range e.Results() {
		if r.Err != "" {
			t.Errorf("%s: %s", r.ID, r.Err)
		}
		for _, it := range r.Items {
			if _, ok := byID[it.ID]; ok {
				t.Errorf("two items with id %s", it.ID)
			}
			byID[it.ID] = it
			byName[it.Name] = append(byName[it.Name], it)
			if it.Kind == "" || it.Source == "" || strings.TrimSpace(it.Name) != it.Name {
				t.Errorf("incomplete: %+v", it)
			}
		}
		t.Logf("%-10s %3d items %6.1f ms", r.ID, len(r.Items), r.Ms)
	}
	one := func(name, source string) Item {
		t.Helper()
		var hit []Item
		for _, it := range byName[name] {
			if it.Source == source {
				hit = append(hit, it)
			}
		}
		if len(hit) != 1 {
			t.Errorf("%s from %s: %d entries", name, source, len(hit))
			return Item{}
		}
		return hit[0]
	}
	fact := func(it Item, k string) string {
		for _, f := range it.Facts {
			if f[0] == k {
				return f[1]
			}
		}
		return ""
	}
	same := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: got %q, want %q", what, got, want)
		}
	}
	can := func(it Item, want string) {
		t.Helper()
		same(it.Name+" abilities", strings.Join(it.Can, " "), want)
	}

	n8n := one("n8n", "npm")
	same("n8n", n8n.Version+n8n.Kind+n8n.Tool, "2.48.3"+"service"+"n8n")
	can(n8n, "start update uninstall reveal config web")
	can(one("Gemini CLI", "npm"), "terminal update uninstall reveal config web")
	can(one("typescript", "npm"), "update uninstall reveal web")
	if !one("corepack", "npm").Dep || one("typescript", "npm").Dep {
		t.Error("npm's own packages should be marked as dependencies")
	}
	one("cowsay", "bun")
	if len(byName["strip-ansi"]) != 0 {
		t.Error("bun dependency listed as a global package")
	}

	oll := one("Ollama", "windows")
	same("Ollama exe", filepath.Base(oll.X["exe"]), "ollama.exe")
	can(oll, "start terminal update uninstall reveal config web")
	lms := one("LM Studio", "windows")
	same("LM Studio", lms.Version+" "+filepath.Base(lms.X["exe"]), "0.4.6 LM Studio.exe")
	can(lms, "launch update uninstall reveal config web")
	one("Node.js", "windows")
	node22 := one("Node.js", "nvm")
	same("nvm node", node22.Version, "22.22.0")
	if len(byName["Node.js"]) != 2 {
		t.Errorf("Node.js listed %d times", len(byName["Node.js"]))
	}
	one("7-Zip", "windows")
	one("Audacity", "windows")
	one("Mozilla Firefox", "windows")
	one("PowerToys (Preview)", "windows")
	one("Antigravity", "windows")
	same("Antigravity IDE", one("Antigravity IDE", "windows").Tool, "antigravity-ide")

	// Programs that register themselves carelessly.
	studio := one("Android Studio", "windows")
	same("Android Studio", filepath.Base(studio.Path)+" "+filepath.Base(studio.X["exe"])+" "+filepath.Base(studio.X["icon"]), "Android Studio studio64.exe studio64.exe")
	can(studio, "launch update uninstall reveal")
	boost := one("Sound Booster", "windows")
	same("icon kept by Windows Installer", filepath.Base(boost.X["icon"]), "ARPIcon,0")
	paint := one("Paintworks Studio 2026", "windows")
	same("Paintworks", filepath.Base(paint.Path)+" "+filepath.Base(paint.X["exe"]), "Paintworks Studio 2026 Studio.exe")
	for _, n := range []string{"Signal Toolkit", "Tide Tables"} {
		it := one(n, "windows")
		same(n, it.Path+it.X["exe"], "")
		if !it.Icon {
			t.Errorf("%s has no icon", n)
		}
		can(it, "update uninstall")
	}
	same("Discord's icon", filepath.Base(one("Discord", "windows").X["icon"]), "app.ico")
	one("Microsoft Visual C++ 2015-2022 Redistributable (x64)", "windows")
	one("Microsoft Visual C++ 2015-2022 Redistributable (x86)", "windows")
	one("Microsoft Windows Desktop Runtime (x64)", "windows")
	one("Lighting add-on x64", "windows")
	one("Lighting add-on x86", "windows")
	one("Eclipse Temurin JDK with Hotspot (x64)", "windows")
	office := one("Microsoft Office Home 2024", "windows")
	same("Office", fact(office, "Languages"), "de-de, en-us, hi-in")
	can(office, "update settings")
	one("Microsoft OneNote", "windows")

	// Store apps are the ones in the Start menu, under the names they have there.
	same("ChatGPT", one("ChatGPT", "store").Tool, "chatgpt")
	one("WhatsApp", "store")
	one("Windows Terminal", "store")
	one("Photos", "store")
	same("second app of a package", one("Meetings", "store").X["aumid"], "Example.Meetings_8wekyb3d8bbwe!App1")
	same("WSL", one("WSL", "store").Kind, "runtime")
	for _, bad := range []string{"Hidden Component", "Security Update for Something", "VCLibs", "Python 3.13.11 (64-bit)", "tiny",
		"Compatibility Database", "Leftover", "Companion", "Graphics Companion"} {
		if len(byName[bad]) != 0 {
			t.Errorf("%s should not be listed", bad)
		}
	}
	if len(byName["Python"]) != 2+2 { // two installs, two editor extensions
		t.Errorf("Python listed %d times: %+v", len(byName["Python"]), byName["Python"])
	}

	if it := one("numpy", "pip"); !it.Dep || it.Version != "2.3.5" || it.Size == 0 {
		t.Errorf("numpy: %+v", it)
	}
	if it := one("torch", "pip"); it.Dep || fact(it, "Installed in") != "Python 3.11.9" || it.X["python"] == "" {
		t.Errorf("torch: %+v", it)
	}
	torch := one("torch", "pip")
	same("torch build", torch.Version+" "+fact(torch, "Build"), "2.9.1+cu128 cu128")
	can(torch, "uninstall reveal web")
	movie := one("moviepy", "pip")
	same("moviepy", fact(movie, "Installed from"), "https://github.com/Zulko/moviepy")
	can(movie, "uninstall reveal web")
	can(one("pandas", "pip"), "update uninstall reveal web")
	link := one("subtitle-tool", "npm")
	same("linked", filepath.Base(fact(link, "Linked to")), "subtitle-tool")
	can(link, "uninstall reveal")
	aider := one("Aider", "uv")
	same("Aider", aider.Version, "0.86.1")
	if len(byID["cmd:aider"].ID) != 0 {
		t.Error("Aider's launcher listed as a separate install")
	}
	cc := one("Claude Code", "standalone")
	same("Claude Code", cc.Version, "2.3.14")
	can(cc, "update terminal uninstall reveal config web")
	one("uv", "standalone")
	whisper := one("Whisper", "pip")
	same("Whisper", whisper.X["pkg"]+" "+whisper.Version, "openai-whisper 20250625")
	can(whisper, "terminal update uninstall reveal web")
	if len(byName["Whisper"]) != 1 {
		t.Error("a command made by pip listed as a program of its own")
	}
	same("platform tools", one("Android platform tools", "standalone").Version, "36.0.2")
	same("Rust", one("Rust stable", "rustup").Version, "1.92.0")
	same("ffmpeg", one("FFmpeg", "standalone").Version, "8.0.1")

	q := one("qwen3.8:27b", "ollama")
	same("qwen", fact(q, "Parameters")+" "+fact(q, "Quantisation")+" "+fact(q, "Context")+" "+q.Brand, "27.4B Q4_K_M 262,144 tokens qwen")
	if q.Size < 17<<30 || q.Size > 18<<30 {
		t.Errorf("qwen size %d", q.Size)
	}
	one("someone/my-writer:7b", "ollama")
	glm := one("GLM-4.7-Q2_K", "lmstudio")
	same("split model", fact(glm, "Files"), "3 of 3")
	if glm.Size != 3*45<<30 {
		t.Errorf("split model size %d", glm.Size)
	}
	same("projector", fact(one("mmproj-Qwen3.5-9B-BF16", "lmstudio"), "Type"), "Vision projector")
	one("faster-whisper-large-v3", "huggingface")
	same("dataset", fact(one("lj_speech", "huggingface"), "Type"), "Dataset")
	if len(byName["empty"]) != 0 {
		t.Error("a bare reference listed as a downloaded model")
	}

	comfy := one("ComfyUI", "folder")
	same("ComfyUI", comfy.Version, "0.9.2")
	can(comfy, "start reveal web")
	same("lora", fact(one("film-grain-xl", "file"), "Type"), "LoRA")
	one("Mistral-Small-3.2-24B-Instruct-Q4_K_M", "file")
	one("Whisper medium", "file")
	one("Kokoro-82M-ONNX", "file")
	same("a repository on another drive", one("tiny-tts", "file").Publisher, "example")
	voices := one("voices", "file")
	same("numbered files", fact(voices, "Files"), "24")
	env := one("video-tools", "venv")
	same("venv", env.Version+" "+fact(env, "Packages")+" "+fact(env, "Includes"), "3.12.12 4 diffusers, fastapi, torch")
	one("scraper", "venv")
	if len(byName["weights"]) != 0 {
		t.Error("a file inside an environment listed as a model")
	}

	one("Claude Code for VS Code", "extension")
	same("playwright users", fact(one("playwright", "mcp"), "Used by"), "Claude Code, Codex")
	same("context7", fact(one("context7", "mcp"), "Runs"), "https://mcp.context7.com")
	one("github", "mcp")
	one("ripgrep", "scoop")
	one("tauri-cli", "cargo")
	same("dotnet tool", one("dotnet-ef", "dotnet").Version, "10.0.1")
	one("jq", "choco")
	one("Ubuntu-24.04", "wsl")

	b, err := json.Marshal(e.Results())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "SECRET") {
		i := strings.Index(string(b), "SECRET")
		t.Errorf("a key from a settings file reached the window: …%s…", b[max(0, i-80):i+20])
	}

	// A saved session comes back the same, private parts included.
	p := filepath.Join(t.TempDir(), "x", "cache.json")
	if err := e.Save(p); err != nil {
		t.Fatal(err)
	}
	e2 := New(s)
	if !e2.Load(p) || len(e2.Items()) != len(e.Items()) {
		t.Fatal("saved results did not load")
	}
	if it, ok := e2.Find(n8n.ID); !ok || it.X["pkg"] != "n8n" || it.X["prefix"] == "" {
		t.Errorf("n8n after loading: %+v", it)
	}
}

// Every scanner must cope with an empty machine.
func TestEmpty(t *testing.T) {
	s := sys.Fake(t.TempDir())
	s.SetEnv(map[string]string{"PATH": ""})
	e := New(s)
	e.Scan(context.Background())
	e.Scan(context.Background(), "files")
	for _, r := range e.Results() {
		if r.Err != "" || len(r.Items) != 0 {
			t.Errorf("%s: %q %d items", r.ID, r.Err, len(r.Items))
		}
	}
	for _, src := range All(s) {
		if src.Watch != nil {
			src.Watch(s)
		}
	}
}
