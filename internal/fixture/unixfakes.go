//go:build !windows

package fixture

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The programs of the made-up Linux computer and the made-up Mac.
func unixFake(name string) func([]string) int {
	return map[string]func([]string) int{
		"node": fakeNode, "uv": fakeUV, "python": fakePython, "python3": fakePython, "python3.13": fakePython, "ollama": fakeOllama, "aider": fakeCLI, "hf": fakeCLI, "claude": fakeCLI, "2.3.14": fakeCLI,
		"apt-get": fakeAptGet, "apt": fakeApt, "apt-cache": fakeAptCache, "pkexec": fakePkexec, "systemctl": fakeSystemctl, "flatpak": fakeFlatpak, "snap": fakeCLI,
		"brew": fakeBrew, "redis-server": func([]string) int {
			return serve("6379", "Ready to accept connections")
		}, "osascript": fakeOsascript,
	}[name]
}

// unixPrograms are the places that Arm puts them in.
func unixPrograms(kind string) []string {
	if kind == "darwin" {
		return []string{"opt/homebrew/Cellar/node/25.9.0/bin/node", "opt/homebrew/bin/brew", "opt/homebrew/Cellar/redis/8.4.0/bin/redis-server", "Applications/Ollama.app/Contents/Resources/ollama",
			home + ".local/bin/uv", home + ".local/share/claude/versions/2.3.14", home + ".local/share/uv/tools/aider-chat/bin/aider", home + ".local/share/uv/tools/huggingface-hub/bin/hf",
			"Library/Frameworks/Python.framework/Versions/3.13/bin/python3.13", "usr/bin/osascript"}
	}
	const h = "home/dev/"
	return []string{h + ".nvm/versions/node/v24.18.0/bin/node", h + ".local/bin/uv", h + ".local/share/claude/versions/2.3.14", h + ".local/share/uv/tools/aider-chat/bin/aider", h + ".local/share/uv/tools/huggingface-hub/bin/hf",
		"usr/bin/apt-get", "usr/bin/apt", "usr/bin/apt-cache", "usr/bin/pkexec", "usr/bin/systemctl", "usr/bin/flatpak", "usr/bin/snap", "usr/bin/python3.13", "usr/bin/redis-server", "usr/local/bin/ollama"}
}

func homeDir() string {
	return in(map[string]string{"windows": "Users", "linux": "home", "darwin": "Users"}[Kind(rootDir())], "dev")
}

// npmHome is where the made-up npm keeps global packages.
func npmHome(args []string) (prefix, modules string) {
	prefix = after(args, "--prefix")
	if Kind(rootDir()) == "windows" {
		if prefix == "" {
			prefix = in("Users", "dev", "AppData", "Roaming", "npm")
		}
		return prefix, filepath.Join(prefix, "node_modules")
	}
	if prefix == "" {
		b, _ := os.ReadFile(filepath.Join(homeDir(), ".npmrc"))
		if m := regexp.MustCompile(`(?m)^prefix=(.+)$`).FindSubmatch(b); m != nil {
			prefix = strings.Replace(string(m[1]), "${HOME}", homeDir(), 1)
		} else if prefix, _, _ = strings.Cut(os.Args[0], "/Cellar/"); prefix == os.Args[0] {
			prefix = filepath.Dir(filepath.Dir(os.Args[0]))
		}
	}
	return prefix, filepath.Join(prefix, "lib", "node_modules")
}

func fakePkexec(args []string) int {
	if os.Getenv("XIMIUM_FAKE_REFUSE") != "" {
		return 126
	}
	if len(args) == 0 || !filepath.IsAbs(args[0]) {
		return 127
	}
	_ = os.WriteFile(in("asked.txt"), []byte(strings.Join(args, " ")), 0o644)
	_ = syscall.Exec(args[0], args, os.Environ())
	return 127
}

// dpkg changes the made-up list of packages.
func dpkg(change func([]string) []string) {
	file := in("var", "lib", "dpkg", "status")
	b, _ := os.ReadFile(file)
	var parts []string
	for _, p := range strings.Split(string(b), "\n\n") {
		if p = strings.Trim(p, "\n"); p != "" {
			parts = append(parts, p)
		}
	}
	_ = os.WriteFile(file+".new", []byte(strings.Join(change(parts), "\n\n")+"\n\n"), 0o644)
	_ = os.Rename(file+".new", file)
}

func fakeAptGet(args []string) int {
	var words []string
	for i := 0; i < len(args); i++ {
		if args[i] == "-o" {
			i++
		} else if !strings.HasPrefix(args[i], "-") {
			words = append(words, args[i])
		}
	}
	if len(words) < 2 {
		return 0
	}
	gone := words[1:]
	if words[1] == "docker.io" || words[1] == "containerd" {
		gone = []string{"docker.io", "containerd"}
	}
	if has(args, "-s") {
		for _, p := range gone {
			say("Remv %s [1.0]", p)
		}
		return 0
	}
	switch words[0] {
	case "install":
		if strings.HasPrefix(words[1], "missing") {
			say("E: Unable to locate package %s", words[1])
			return 100
		}
		say("Reading package lists...")
		for i := range 21 {
			say("dlstatus:1:%d.0:Retrieving file 1 of 1", i*5)
			pace(60)
		}
		say("Unpacking %s ...", words[1])
		for i := range 5 {
			say("pmstatus:%s:%d.0:Installing %s (amd64)", words[1], i*25, words[1])
			pace(250)
		}
		dpkg(func(l []string) []string {
			for _, p := range words[1:] {
				found := false
				for i := range l {
					if strings.HasPrefix(l[i], "Package: "+p+"\n") {
						l[i], found = regexp.MustCompile(`(?m)^Version: .*$`).ReplaceAllString(l[i], "Version: 99.1.0-1"), true
					}
				}
				if !found {
					l = append(l, "Package: "+p+"\nStatus: install ok installed\nPriority: optional\nSection: utils\nInstalled-Size: 5000\nMaintainer: Ubuntu Developers <x@example.com>\nArchitecture: amd64\nVersion: 99.1.0-1\nDescription: Freshly installed "+p)
				}
			}
			return l
		})
	case "remove":
		pace(1200)
		dpkg(func(l []string) (out []string) {
			for _, s := range l {
				name, _, _ := strings.Cut(strings.TrimPrefix(s, "Package: "), "\n")
				if !has(gone, name) {
					out = append(out, s)
				}
			}
			return out
		})
		say("Removing %s ...", gone[0])
	}
	return 0
}

func fakeApt([]string) int {
	pace(700)
	say("Listing...")
	say("ffmpeg/plucky-updates 7:7.1.2-1ubuntu1 amd64 [upgradable from: 7:7.1.1-1ubuntu4]")
	say("libavcodec61/plucky-updates 7:7.1.2-1ubuntu1 amd64 [upgradable from: 7:7.1.1-1ubuntu4]")
	say("google-chrome-stable/stable 145.0.7632.99-1 amd64 [upgradable from: 145.0.7632.75-1]")
	return 0
}

func fakeAptCache(args []string) int {
	pace(300)
	if len(args) > 0 && args[0] == "show" {
		for _, n := range args[1:] {
			if n[0] != '-' {
				say("Package: %s\nVersion: 2:1.4.0-1ubuntu2\nHomepage: https://example.com/%s\nDescription-en: What %s is good for\n more\n", n, n, n)
			}
		}
		return 0
	}
	q := args[len(args)-1]
	say("%s - the thing itself\n%s-doc - its documentation\nlib%s1 - a library", q, q, q)
	return 0
}

// fakeSystemctl starts and stops the programs of services.
func fakeSystemctl(args []string) int {
	what, unit := args[0], args[len(args)-1]
	program := map[string]string{"redis-server.service": "usr/bin/redis-server", "ollama.service": "usr/local/bin/ollama"}[unit]
	note := in("run", unit+".pid")
	switch what {
	case "start", "restart":
		if program == "" {
			fmt.Fprintf(os.Stderr, "Failed to start %s: Unit not found.\n", unit)
			return 5
		}
		c := exec.Command(in(program), "serve")
		c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if c.Start() != nil {
			return 1
		}
		_ = os.MkdirAll(filepath.Dir(note), 0o755)
		_ = os.WriteFile(note, []byte(strconv.Itoa(c.Process.Pid)), 0o644)
	case "stop":
		b, _ := os.ReadFile(note)
		if pid, _ := strconv.Atoi(string(b)); pid > 0 {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
	}
	return 0
}

func fakeFlatpak(args []string) int {
	dir := in("var", "lib", "flatpak")
	switch args[0] {
	case "remotes":
		say("flathub\tsystem")
	case "remote-ls":
		say("com.jeffser.Alpaca\t8.5.0")
	case "search":
		pace(600)
		say("io.github.example.Finder\tFinder\t2.4\tFinds %s", args[len(args)-1])
	case "install", "update":
		id := args[len(args)-1]
		for i := range 11 {
			say("Installing 1/1… %s %d%%  2.0 MB/s", strings.Repeat("█", i), i*10)
			pace(150)
		}
		d := newDisk(rootDir())
		d.flatpak(id, id[strings.LastIndexByte(id, '.')+1:], "99.1.0", "Freshly installed "+id)
		_ = os.Chtimes(filepath.Join(dir, "app"), time.Now(), time.Now())
	case "uninstall":
		id := args[len(args)-1]
		pace(800)
		_ = os.RemoveAll(filepath.Join(dir, "app", id))
		_ = os.Remove(filepath.Join(dir, "exports", "share", "applications", id+".desktop"))
	}
	return 0
}

func fakeBrew(args []string) int {
	cellar := in("opt", "homebrew", "Cellar")
	name := args[len(args)-1]
	switch args[0] {
	case "outdated":
		pace(700)
		say(`{"formulae":[{"name":"jq","installed_versions":["1.8.1"],"current_version":"1.8.2"},{"name":"openssl@3","installed_versions":["3.6.0"],"current_version":"3.6.1"}],"casks":[{"name":"firefox","installed_versions":["148.0"],"current_version":"149.0.1"}]}`)
	case "search":
		pace(500)
		if args[1] == "--formula" {
			say("%s\n%s-tools", name, name)
		}
	case "info":
		var list []any
		for _, n := range args[3:] {
			list = append(list, map[string]any{"name": n, "desc": "What " + n + " is good for", "homepage": "https://example.com/" + n, "versions": map[string]string{"stable": "1.4.0"}})
		}
		b, _ := json.Marshal(map[string]any{"formulae": list, "casks": []any{}})
		say("%s", b)
	case "install", "upgrade":
		if strings.HasPrefix(name, "missing") {
			fmt.Fprintf(os.Stderr, "Error: No available formula with the name %q.\n", name)
			return 1
		}
		say("==> Fetching %s", name)
		pace(1200)
		say("==> Pouring %s--99.1.0.arm64_tahoe.bottle.tar.gz", name)
		pace(900)
		d := newDisk(rootDir())
		_ = os.RemoveAll(filepath.Join(cellar, name))
		_ = os.Remove(in("opt", "homebrew", "opt", name))
		d.json("opt/homebrew/Cellar/"+name+"/99.1.0/INSTALL_RECEIPT.json", map[string]any{"installed_on_request": true, "time": time.Now().Unix()})
		d.run("opt/homebrew/Cellar/" + name + "/99.1.0/bin/" + name)
		d.link("../Cellar/"+name+"/99.1.0", "opt/homebrew/opt/"+name)
	case "uninstall":
		pace(700)
		_ = os.RemoveAll(filepath.Join(cellar, name))
		_ = os.Remove(in("opt", "homebrew", "opt", name))
	case "services":
		self := in("opt", "homebrew", "Cellar", "redis", "8.4.0", "bin", "redis-server")
		note := in("run.pid")
		if args[1] == "run" || args[1] == "start" {
			c := exec.Command(self)
			c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			if c.Start() != nil {
				return 1
			}
			_ = os.WriteFile(note, []byte(strconv.Itoa(c.Process.Pid)), 0o644)
		} else if b, err := os.ReadFile(note); err == nil {
			pid, _ := strconv.Atoi(string(b))
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
	}
	return 0
}

// fakeOsascript runs "do shell script ... with administrator privileges".
func fakeOsascript(args []string) int {
	if i := len(args) - 2; i > 0 && args[i-1] == "end run" && !strings.HasPrefix(args[i], "Ximium") {
		_ = syscall.Exec("/bin/sh", []string{"sh", "-c", args[i]}, os.Environ())
	}
	return 0
}

// Store serves small stand-ins for what Ximium downloads on Linux and Mac.
// files are archives by name; a release is made of everything that its
// repository holds.
type Store struct {
	URL   string
	Casks map[string]string            // token -> JSON
	Repos map[string]map[string][]byte // owner/name -> file -> content
	Tags  map[string]string            // owner/name -> tag
	Files map[string][]byte            // path -> content
	Shy   map[string]bool              // repositories that GitHub's service will not answer for
}

func (s *Store) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/")
	if b, ok := s.Files[p]; ok {
		_, _ = w.Write(b)
		return
	}
	if t, ok := strings.CutPrefix(p, "cask/"); ok && s.Casks[strings.TrimSuffix(t, ".json")] != "" {
		fmt.Fprint(w, s.Casks[strings.TrimSuffix(t, ".json")])
		return
	}
	f := strings.Split(p, "/")
	if len(f) < 5 || s.Repos[f[1]+"/"+f[2]] == nil {
		http.NotFound(w, r)
		return
	}
	repo := f[1] + "/" + f[2]
	tag := s.Tags[repo]
	base := s.URL + "/web/" + repo + "/releases/"
	switch {
	case f[0] == "api" && s.Shy[repo]:
		http.Error(w, "API rate limit exceeded", 403)
	case f[0] == "api":
		list := []any{}
		for n, b := range s.Repos[repo] {
			list = append(list, map[string]any{"name": n, "browser_download_url": base + "download/" + tag + "/" + n, "digest": "sha256:" + Sum(b)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": tag, "assets": list})
	case f[4] == "latest":
		http.Redirect(w, r, base+"tag/"+tag, http.StatusFound)
	case f[4] == "expanded_assets":
		for n, b := range s.Repos[repo] {
			fmt.Fprintf(w, "<li><a href=\"/%s/releases/download/%s/%s\" rel=\"nofollow\"><span>%s</span></a>\n<clipboard-copy value=\"sha256:%s\"></clipboard-copy></li>\n", repo, tag, n, n, Sum(b))
		}
		fmt.Fprintf(w, "<li><a href=\"/%s/archive/refs/tags/%s.zip\">Source code</a></li>", repo, tag)
	case f[4] == "download" && s.Repos[repo][f[len(f)-1]] != nil:
		_, _ = w.Write(s.Repos[repo][f[len(f)-1]])
	case f[4] == "tag":
		fmt.Fprint(w, "<html>")
	default:
		http.NotFound(w, r)
	}
}
