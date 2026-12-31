//go:build !windows

package fixture

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The made-up PC has made-up programs too: npm, winget, uv, pip, Ollama and a
// few servers. They are all the test or development binary itself, linked
// under their names, so installs and services can be exercised for real
// without touching anything outside the fixture.

// Act takes over when this binary was started as one of the made-up programs.
// Call it first thing in main.
func Act() {
	name := strings.ToLower(filepath.Base(os.Args[0]))
	f := map[string]func([]string) int{
		"node.exe": fakeNode, "winget.exe": fakeWinget, "uv.exe": fakeUV, "python.exe": fakePython, "ollama.exe": fakeOllama,
		"unins000.exe": fakeUninstaller, "aider.exe": fakeCLI, "claude.exe": fakeCLI, "docker.exe": fakeCLI, "ollama app.exe": fakeTray,
	}[name]
	if f == nil && filepath.IsAbs(os.Args[0]) {
		f = unixFake(filepath.Base(os.Args[0]))
	}
	if f != nil {
		os.Exit(f(os.Args[1:]))
	}
}

// Arm links the running binary under the names of the made-up programs.
func Arm(root string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	link := func(p string) error {
		p = filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		_ = os.Remove(p)
		if place(self, p) == nil {
			return nil
		}
		in, err := os.Open(self)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	}
	if kind := Kind(root); kind != "windows" {
		d := newDisk(root)
		for _, p := range unixPrograms(kind) {
			if err := link(strings.TrimPrefix(d.path(p), root+"/")); err != nil {
				return err
			}
		}
		return nil
	}
	for _, p := range []string{
		"Program Files/nodejs/node.exe", local + "Microsoft/WindowsApps/winget.exe", home + ".local/bin/uv.exe", home + ".local/bin/claude.exe",
		home + ".local/bin/aider.exe", roam + "uv/tools/aider-chat/Scripts/aider.exe", local + "Programs/Ollama/ollama.exe", local + "Programs/Ollama/ollama app.exe",
		local + "Programs/Python/Python311/python.exe", local + "Programs/Python/Python313/python.exe", "AI/ComfyUI_windows_portable/python_embeded/python.exe",
	} {
		if err := link(p); err != nil {
			return err
		}
	}
	// Every registered program gets an uninstaller.
	reg := map[string]map[string]any{}
	if b, err := os.ReadFile(filepath.Join(root, "registry.json")); err == nil {
		_ = json.Unmarshal(b, &reg)
	}
	for _, v := range reg {
		if l, _ := v["InstallLocation"].(string); l != "" {
			if err := link(strings.TrimPrefix(l, "{root}/") + "/unins000.exe"); err != nil {
				return err
			}
		}
	}
	return nil
}

// rootDir finds the made-up drive this program lies on.
func rootDir() string {
	for d := filepath.Dir(os.Args[0]); d != filepath.Dir(d); d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "registry.json")); err == nil {
			return d
		}
	}
	return filepath.Dir(filepath.Dir(os.Getenv("HOME")))
}

func in(p ...string) string {
	return filepath.Join(append([]string{rootDir()}, p...)...)
}

// pace waits a moment when somebody is watching, and not at all in tests.
func pace(ms int) {
	if f, _ := strconv.ParseFloat(os.Getenv("XIMIUM_FAKE_PACE"), 64); f > 0 {
		time.Sleep(time.Duration(float64(ms)*f) * time.Millisecond)
	}
}

func say(f string, a ...any) { fmt.Printf(f+"\n", a...) }

func has(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func after(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
		if v, ok := strings.CutPrefix(a, flag+"="); ok {
			return v
		}
	}
	return ""
}

// editReg changes the made-up registry.
func editReg(f func(map[string]map[string]any)) {
	file := in("registry.json")
	reg := map[string]map[string]any{}
	b, _ := os.ReadFile(file)
	_ = json.Unmarshal(b, &reg)
	f(reg)
	b, _ = json.MarshalIndent(reg, "", "  ")
	_ = os.WriteFile(file+".new", b, 0o644)
	_ = os.Rename(file+".new", file)
}

func fakeNode(args []string) int {
	if len(args) == 0 || args[0] == "--version" {
		say("v24.18.0")
		return 0
	}
	script := args[0]
	switch {
	case strings.HasSuffix(script, "npm-cli.js"):
		return fakeNpm(args[1:])
	case strings.HasSuffix(script, "n8n.js"):
		if has(args, "export:workflow") {
			dir := after(args, "--output")
			for _, id := range []string{"a1", "b2", "c3"} {
				_ = os.WriteFile(filepath.Join(dir, id+".json"), []byte("{}"), 0o644)
			}
			say("Successfully exported 3 workflows.")
			return 0
		}
		say("Initializing n8n process")
		say("n8n ready on 127.0.0.1, port 5678")
		return serve("5678", "Editor is now accessible via:\nhttp://localhost:5678")
	case strings.HasSuffix(script, "openclaw.js"):
		say("Gateway start blocked: set gateway.mode=local or run openclaw setup")
		fmt.Fprintln(os.Stderr, "Error: no config found in ~/.openclaw")
		return 1
	case strings.HasSuffix(script, "node-red.js"):
		return serve("1880", "Started flows")
	case strings.HasSuffix(script, "omniroute.js"):
		return serve("20128", "OmniRoute listening")
	}
	return 0
}

// serve answers 200 to everything until Ctrl+C.
func serve(port, hello string) int {
	pace(1500)
	l, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		_ = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "ok") }))
	}()
	for _, s := range strings.Split(hello, "\n") {
		say("%s", s)
	}
	if os.Getenv("CUDA_VISIBLE_DEVICES") == "-1" {
		say("no GPU here")
	}
	<-stop
	say("Stopping")
	pace(700)
	return 0
}

func fakeNpm(args []string) int {
	name := ""
	for _, a := range args[1:] {
		if !strings.HasPrefix(a, "-") {
			name = a
			break
		}
	}
	prefix, modules := npmHome(args)
	if i := strings.LastIndexByte(name, '@'); i > 0 {
		name = name[:i]
	}
	dir := filepath.Join(modules, filepath.FromSlash(name))
	switch args[0] {
	case "rebuild":
		pace(400)
		if slices.Contains(args, "needs-a-compiler") {
			fmt.Fprintln(os.Stderr, "npm error gyp ERR! stack Error: not found: make")
			return 1
		}
		fmt.Println("rebuilt dependencies successfully")
		return 0
	case "install":
		if strings.HasPrefix(name, "missing") {
			fmt.Fprintf(os.Stderr, "npm error code E404\nnpm error 404 Not Found - GET https://registry.npmjs.org/%s - Not found\n", name)
			return 1
		}
		for i := range 60 {
			fmt.Fprintf(os.Stderr, "npm http fetch GET 200 https://registry.npmjs.org/dep-%d 41ms (cache miss)\n", i)
			pace(45)
		}
		if name == "vercel" && !slices.Contains(args, "--ignore-scripts") {
			fmt.Fprintf(os.Stderr, "npm warn install-scripts 1 package had install scripts blocked:\nnpm warn install-scripts   esbuild@0.28.2 (postinstall: node install.js)\n")
		}
		var old map[string]any
		b, _ := os.ReadFile(filepath.Join(dir, "package.json"))
		_ = json.Unmarshal(b, &old)
		bin := name[strings.LastIndexByte(name, '/')+1:]
		p := map[string]any{"name": name, "version": "99.1.0", "description": "Freshly installed " + name, "license": "MIT", "bin": map[string]string{bin: "bin/" + bin + ".js"}}
		for k, v := range old {
			if k != "version" {
				p[k] = v
			}
		}
		_ = os.MkdirAll(filepath.Join(dir, "bin"), 0o755)
		b, _ = json.Marshal(p)
		_ = os.WriteFile(filepath.Join(dir, "package.json"), b, 0o644)
		_ = os.WriteFile(filepath.Join(dir, "bin", bin+".js"), []byte("//"), 0o755)
		if filepath.Base(filepath.Dir(modules)) == "lib" {
			_ = os.MkdirAll(filepath.Join(prefix, "bin"), 0o755)
			_ = os.Symlink("../lib/node_modules/"+name+"/bin/"+bin+".js", filepath.Join(prefix, "bin", bin))
		}
		say("added 61 packages in 4s")
	case "uninstall":
		pace(1200)
		_ = os.RemoveAll(dir)
		say("removed 61 packages in 1s")
	}
	return 0
}

func fakeWinget(args []string) int {
	if len(args) == 0 {
		return 0
	}
	id := after(args, "--id")
	names := map[string][3]string{ // id -> name, publisher, folder
		"Jan.Jan": {"Jan", "Menlo Research", local + "Programs/jan"}, "Git.Git": {"Git", "The Git Development Community", "Program Files/Git"},
		"ZedIndustries.Zed": {"Zed", "Zed Industries", local + "Programs/Zed"}, "VideoLAN.VLC": {"VLC media player", "VideoLAN", "Program Files/VideoLAN/VLC"},
		"Mozilla.Firefox": {"Mozilla Firefox (x64 en-US)", "Mozilla", "Program Files/Mozilla Firefox"}, "ElementLabs.LMStudio": {"LM Studio 0.4.9", "LM Studio", local + "Programs/LM Studio"},
	}
	switch args[0] {
	case "install", "upgrade":
		if id == "" {
			pace(900)
			say("Name                         ID                    Version       Available     Source")
			say("-------------------------------------------------------------------------------------")
			say("VLC media player             VideoLAN.VLC          3.0.23        3.0.24        winget")
			say("Mozilla Firefox (x64 en-US)  Mozilla.Firefox       148.0         149.0.1       winget")
			say("LM Studio 0.4.6              ElementLabs.LMStudio  0.4.6         0.4.9         winget")
			say("3 upgrades available.")
			return 0
		}
		n, ok := names[id]
		if !ok {
			n = [3]string{id[strings.IndexByte(id, '.')+1:], id[:strings.IndexByte(id, '.')], "Program Files/" + id}
		}
		if id == "Broken.App" {
			say("Installer failed with exit code: 1603")
			return 27
		}
		say("Found %s [%s] Version 9.9.0", n[0], id)
		say("This application is licensed to you by its owner.")
		say("Downloading https://example.com/setup.exe")
		for i := range 41 {
			fmt.Printf("\r  %s%s  %.1f MB / 84.0 MB", strings.Repeat("█", i*30/40), strings.Repeat("▒", 30-i*30/40), 2.1*float64(i))
			pace(70)
		}
		say("")
		say("Successfully verified installer hash")
		say("Starting package install...")
		pace(2500)
		editReg(func(r map[string]map[string]any) {
			key := `HKCU\` + unins + id
			for k, v := range r {
				if v["DisplayName"] == n[0] {
					key = k
				}
			}
			if r[key] == nil {
				r[key] = map[string]any{"DisplayName": n[0], "Publisher": n[1], "InstallLocation": "{root}/" + n[2], "EstimatedSize": 240 << 10,
					"UninstallString": `"{root}/` + n[2] + `/unins000.exe"`, "InstallDate": time.Now().Format("20060102")}
			}
			r[key]["DisplayVersion"] = "9.9.0"
			if id == "VideoLAN.VLC" {
				r[key]["DisplayVersion"] = "3.0.24"
			}
		})
		if id == "OpenAI.Codex" { // only unpacked, so winget takes it away again itself
			code := id + "_Microsoft.Winget.Source_8wekyb3d8bbwe"
			editReg(func(r map[string]map[string]any) {
				v := r[`HKCU\`+unins+id]
				delete(r, `HKCU\`+unins+id)
				v["UninstallString"] = "winget uninstall --product-code " + code
				r[`HKCU\`+unins+code] = v
			})
			return 0
		}
		self, _ := os.Executable()
		_ = os.MkdirAll(in(n[2]), 0o755)
		_ = os.Link(self, in(n[2], "unins000.exe"))
		say("Successfully installed")
	case "uninstall":
		if !slices.Contains(args, "--accept-source-agreements") || !slices.Contains(args, "--disable-interactivity") {
			say("Do you agree to all the source agreements terms?")
			pace(1e6) // for as long as nobody answers
		}
		if !slices.Contains(args, "--force") {
			say("Unable to remove Portable package as it has been modified")
			return 87
		}
		code := after(args, "--product-code")
		editReg(func(r map[string]map[string]any) { delete(r, `HKCU\`+unins+code) })
	case "search":
		pace(800)
		q := strings.ToLower(after(args, "--query"))
		say("Name                Id                         Version    Match")
		say("-----------------------------------------------------------------")
		for _, r := range [][3]string{{"Jan", "Jan.Jan", "0.8.4"}, {"Zed", "ZedIndustries.Zed", "1.2.0"}, {"VLC media player", "VideoLAN.VLC", "3.0.24"}, {"Notepad++", "Notepad++.Notepad++", "8.9.1"}, {"Obsidian", "Obsidian.Obsidian", "1.12.4"}, {"OBS Studio", "OBSProject.OBSStudio", "32.0.4"}} {
			if strings.Contains(strings.ToLower(r[0]+r[1]), q) {
				say("%-19s %-26s %-10s", r[0], r[1], r[2])
			}
		}
	}
	return 0
}

func fakeUninstaller([]string) int {
	dir := filepath.Dir(os.Args[0])
	pace(1500)
	editReg(func(r map[string]map[string]any) {
		for k, v := range r {
			if l, _ := v["InstallLocation"].(string); l != "" && filepath.Clean(strings.Replace(l, "{root}", rootDir(), 1)) == filepath.Clean(dir) {
				delete(r, k)
			}
		}
	})
	return 0
}

func fakeUV(args []string) int {
	if len(args) > 2 && args[0] == "python" && Kind(rootDir()) != "windows" {
		p := home + ".local/share/uv/python/cpython-" + args[2] + ".11-linux-x86_64-gnu"
		if args[1] == "uninstall" {
			old, _ := filepath.Glob(filepath.Join(homeDir(), ".local/share/uv/python/"+args[2]))
			for _, o := range old {
				_ = os.RemoveAll(o)
			}
			return 0
		}
		newDisk(rootDir()).run(p + "/bin/python" + args[2])
		say("Installed Python %s.11", args[2])
	}
	if len(args) < 3 || args[0] != "tool" {
		return 0
	}
	name := args[2]
	dir := in("Users", "dev", "AppData", "Roaming", "uv", "tools", name)
	if Kind(rootDir()) != "windows" {
		dir = filepath.Join(homeDir(), ".local", "share", "uv", "tools", name)
	}
	site := filepath.Join(dir, "Lib", "site-packages")
	switch args[1] {
	case "install", "upgrade":
		if name == "missing" {
			fmt.Fprintln(os.Stderr, "  × No solution found when resolving dependencies:\n  ╰─▶ Because missing was not found in the package registry and you require missing, we can conclude that your requirements are unsatisfiable.")
			return 1
		}
		say("Resolved 212 packages in 1.02s")
		pace(1200)
		say("Downloading torch (117.0MiB)")
		pace(2500)
		say("Prepared 212 packages in 21.40s")
		pace(600)
		_ = os.RemoveAll(site)
		if Kind(rootDir()) != "windows" {
			newDisk(rootDir()).uvTool(name, name, "99.0.0", "Freshly installed "+name, 420)
			say("Installed 1 executable: %s", name)
			return 0
		}
		d := newDisk(rootDir())
		rel := roam + "uv/tools/" + name + "/"
		d.text(rel+"uv-receipt.toml", "[tool]\n")
		d.text(rel+"pyvenv.cfg", "version_info = 3.12.12\n")
		d.pip(rel+"Lib/site-packages", name, "99.0.0", "Freshly installed "+name, 420, true)
		self, _ := os.Executable()
		_ = os.MkdirAll(filepath.Join(dir, "Scripts"), 0o755)
		for _, n := range []string{"python.exe", name + ".exe"} {
			_ = os.Link(self, filepath.Join(dir, "Scripts", n))
		}
		say("Installed 1 executable: %s", name)
	case "uninstall":
		pace(500)
		_ = os.RemoveAll(dir)
		say("Uninstalled 1 executable: %s", name)
	}
	return 0
}

func fakePython(args []string) int {
	if len(args) > 1 && args[0] == "-m" && args[1] == "pip" {
		site := filepath.Join(filepath.Dir(os.Args[0]), "Lib", "site-packages")
		if Kind(rootDir()) != "windows" {
			site = filepath.Join(homeDir(), ".local", "lib", "python3.13", "site-packages")
		}
		name := args[len(args)-1]
		old, _ := filepath.Glob(filepath.Join(site, strings.ReplaceAll(name, "-", "_")+"-*.dist-info"))
		if len(old) == 0 {
			say("ERROR: Could not find a version that satisfies the requirement %s", name)
			return 1
		}
		pace(1500)
		if has(args, "uninstall") {
			_ = os.RemoveAll(old[0])
			say("Successfully uninstalled %s", name)
			return 0
		}
		say("Collecting %s", name)
		say("Downloading %s-99.0.0-py3-none-any.whl (2.1 MB)", name)
		b, _ := os.ReadFile(filepath.Join(old[0], "METADATA"))
		dir := filepath.Join(site, strings.ReplaceAll(name, "-", "_")+"-99.0.0.dist-info")
		_ = os.Rename(old[0], dir)
		lines := strings.Split(string(b), "\n")
		for i, l := range lines {
			if strings.HasPrefix(l, "Version: ") {
				lines[i] = "Version: 99.0.0"
			}
		}
		_ = os.WriteFile(filepath.Join(dir, "METADATA"), []byte(strings.Join(lines, "\n")), 0o644)
		say("Successfully installed %s-99.0.0", name)
		return 0
	}
	if len(args) > 1 && strings.HasSuffix(args[1], "main.py") {
		if !has(args, "--cpu") {
			say("would use the GPU")
			return 3
		}
		return serve("8188", "To see the GUI go to: http://127.0.0.1:8188")
	}
	return 0
}

func fakeCLI([]string) int { say("1.0.0"); return 0 }

func fakeTray([]string) int { time.Sleep(time.Hour); return 0 }

func fakeOllama(args []string) int {
	if len(args) == 0 || args[0] != "serve" {
		say("ollama version is 0.14.2")
		return 0
	}
	host := strings.TrimPrefix(os.Getenv("OLLAMA_HOST"), "http://")
	if host == "" {
		host = "127.0.0.1:11434"
	}
	models := filepath.Join(homeDir(), ".ollama", "models")
	man := filepath.Join(models, "manifests", "registry.ollama.ai", "library")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"version":"0.14.2"}`) })
	var mu sync.Mutex
	loaded := map[string]bool{}
	if os.Getenv("CUDA_VISIBLE_DEVICES") != "-1" {
		loaded["gemma4:e4b"] = true
	}
	mux.HandleFunc("GET /api/ps", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		list := []any{}
		for n := range loaded {
			list = append(list, map[string]any{"name": n, "size": 6 * gb, "size_vram": 6 * gb, "expires_at": time.Now().Add(4 * time.Minute)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"models": list})
	})
	mux.HandleFunc("POST /api/generate", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Model string
			Keep  *int `json:"keep_alive"`
		}
		_ = json.NewDecoder(r.Body).Decode(&q)
		if q.Keep == nil || *q.Keep != 0 {
			w.WriteHeader(500) // tests must never load a model
			return
		}
		mu.Lock()
		delete(loaded, q.Model)
		mu.Unlock()
		fmt.Fprint(w, `{"done":true}`)
	})
	mux.HandleFunc("DELETE /api/delete", func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Model string }
		_ = json.NewDecoder(r.Body).Decode(&q)
		name, tag, _ := strings.Cut(q.Model, ":")
		if os.Remove(filepath.Join(man, name, tag)) != nil {
			w.WriteHeader(404)
			fmt.Fprintf(w, `{"error":"model '%s' not found"}`, q.Model)
		}
	})
	mux.HandleFunc("POST /api/pull", func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Model string }
		_ = json.NewDecoder(r.Body).Decode(&q)
		line := func(v map[string]any) {
			_ = json.NewEncoder(w).Encode(v)
			w.(http.Flusher).Flush()
		}
		line(map[string]any{"status": "pulling manifest"})
		pace(500)
		if strings.HasPrefix(q.Model, "missing") {
			line(map[string]any{"error": "pull model manifest: file does not exist"})
			return
		}
		total := int64(3300) * 1000 * 1000
		if strings.HasPrefix(q.Model, "huge") {
			total = 900 * gb
		}
		for i := range 101 {
			if r.Context().Err() != nil {
				return
			}
			line(map[string]any{"status": "pulling abc", "digest": "sha256:abc", "total": total, "completed": total * int64(i) / 100})
			pace(160)
		}
		line(map[string]any{"status": "verifying sha256 digest"})
		pace(500)
		name, tag, ok := strings.Cut(q.Model, ":")
		if !ok {
			tag = "latest"
		}
		d := newDisk(rootDir())
		d.n = int(time.Now().UnixNano() % 1e6)
		d.ollama(name+":"+tag, "qwen35", "4.2B", "Q4_K_M", total, 262144)
		now := time.Now()
		_ = os.Chtimes(filepath.Join(man, name, tag), now, now)
		line(map[string]any{"status": "success"})
	})
	l, err := net.Listen("tcp", host)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error: listen tcp:", err)
		return 1
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() { _ = http.Serve(l, mux) }()
	say("Listening on %s (version 0.14.2)", host)
	<-stop
	return 0
}

// Tidy ends every made-up program that is still running under root.
func Tidy(root string) {
	_ = filepath.WalkDir("/proc", func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == "/proc" {
			return nil
		}
		if d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
			if pid, err := strconv.Atoi(d.Name()); err == nil && pid != os.Getpid() {
				if exe, err := os.Readlink(filepath.Join(p, "exe")); err == nil && strings.HasPrefix(exe, root+"/") {
					_ = syscall.Kill(pid, syscall.SIGKILL)
				}
			}
			return fs.SkipDir
		}
		return nil
	})
}
