//go:build !windows

package fixture

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ximium/internal/sys"
)

// Kind tells which system was laid out in a folder.
func Kind(root string) string {
	b, err := os.ReadFile(filepath.Join(root, "system.txt"))
	if err != nil {
		return "windows"
	}
	return string(b)
}

// System describes the made-up computer in a folder.
func System(root string) *sys.System {
	kind := Kind(root)
	if kind == "windows" {
		return sys.Fake(root)
	}
	home := filepath.Join(root, map[string]string{"linux": "home", "darwin": "Users"}[kind], "dev")
	s := sys.Unixlike(kind, root, home)
	s.Drives = []sys.Drive{{Root: root, Label: map[string]string{"darwin": "Macintosh HD"}[kind], FS: map[string]string{"linux": "ext4", "darwin": "apfs"}[kind], Fixed: true, Total: 1 << 40, Free: 300 << 30}}
	path := []string{home + "/.local/bin", home + "/.nvm/versions/node/v24.18.0/bin", home + "/.cargo/bin", home + "/.bun/bin", root + "/usr/local/bin", root + "/usr/bin", root + "/usr/sbin", root + "/snap/bin"}
	if kind == "darwin" {
		path = []string{home + "/.local/bin", root + "/opt/homebrew/bin", root + "/opt/homebrew/sbin", home + "/.cargo/bin", home + "/.bun/bin", root + "/usr/local/bin", root + "/usr/bin", root + "/usr/sbin"}
	}
	env := map[string]string{"HOME": home, "PATH": strings.Join(path, ":"), "LANG": "C.UTF-8", "SHELL": "/bin/sh"}
	for _, k := range []string{"XIMIUM_FAKE_PACE", "OLLAMA_HOST"} {
		if v := os.Getenv(k); v != "" {
			env[k] = v
		}
	}
	s.SetEnv(env)
	return s
}

// newDisk writes to the made-up computer in a folder, in the places its system
// uses.
func newDisk(root string) *disk {
	d := &disk{root: root, reg: map[string]map[string]any{}}
	const app = "AI/ComfyUI_windows_portable/"
	switch Kind(root) {
	case "linux":
		d.moved = strings.NewReplacer(roam, "home/dev/.config/", home, "home/dev/", app+"python_embeded/python.exe", "home/dev/.cache/unused", app+"ComfyUI/", "home/dev/ComfyUI/", "AI/", "home/dev/AI/", "Models/", "home/dev/Models/", "Projects/", "home/dev/Projects/")
	case "darwin":
		d.moved = strings.NewReplacer(roam, home+"Library/Application Support/", app+"python_embeded/python.exe", home+".cache/unused", app+"ComfyUI/", home+"ComfyUI/", "AI/", home+"AI/", "Models/", home+"Models/", "Projects/", home+"Projects/")
	}
	return d
}

// BuildLinux lays out an Ubuntu computer.
func BuildLinux(root string) error {
	if err := os.WriteFile(filepath.Join(root, "system.txt"), []byte("linux"), 0o644); err != nil {
		return err
	}
	d := newDisk(root)
	d.json("registry.json", map[string]any{})
	d.text("etc/os-release", "PRETTY_NAME=\"Ubuntu 26.04 LTS\"\nNAME=\"Ubuntu\"\nID=ubuntu\nID_LIKE=debian\nVERSION_ID=\"26.04\"\n")
	d.debian()
	d.snaps()
	d.flatpaks()
	d.unixTools("home/dev/.nvm/versions/node/v24.18.0")
	d.text("home/dev/.nvm/versions/node/v24.18.0/include/node/node_version.h", "#define NODE_MAJOR_VERSION 24\n#define NODE_MINOR_VERSION 18\n#define NODE_PATCH_VERSION 0\n")
	d.run("home/dev/.nvm/versions/node/v22.22.0/bin/node")
	d.models()
	d.editors()

	// LM Studio as one file, with an entry in the menu that somebody wrote
	d.run("home/dev/Applications/LM-Studio-0.4.6-1-x64.AppImage")
	d.desktop("home/dev/.local/share/applications/lm-studio.desktop", "Name=LM Studio", "Exec=/home/dev/Applications/LM-Studio-0.4.6-1-x64.AppImage --no-sandbox %U", "Icon=lm-studio", "Comment=Run local models")
	d.run("home/dev/Downloads/Obsidian-1.12.4.AppImage")
	// something that lies in a folder of its own, and an entry whose program is gone
	d.run("opt/zotero/zotero")
	d.desktop("home/dev/.local/share/applications/zotero.desktop", "Name=Zotero", "Exec=/opt/zotero/zotero %U", "Icon=zotero", "Comment=Collect and cite sources")
	d.desktop("home/dev/.local/share/applications/gone.desktop", "Name=Gone", "Exec=/opt/gone/gone")
	// Ollama from its own installer, with its models in the home of its service
	d.run("usr/local/bin/ollama")
	d.text("etc/systemd/system/ollama.service", "[Service]\nExecStart=/usr/local/bin/ollama serve\nUser=ollama\n")
	d.text("usr/lib/systemd/system/docker.service", "[Service]\nExecStart=/usr/bin/dockerd\n")
	d.text("usr/lib/systemd/system/redis-server.service", "[Service]\nExecStart=/usr/bin/redis-server\n")
	return d.err
}

// BuildMac lays out a Mac with an Apple chip.
func BuildMac(root string) error {
	if err := os.WriteFile(filepath.Join(root, "system.txt"), []byte("darwin"), 0o644); err != nil {
		return err
	}
	d := newDisk(root)
	d.json("registry.json", map[string]any{})
	d.apps()
	d.brew()
	d.unixTools("opt/homebrew")
	d.models()
	d.editors()
	d.text("Library/Developer/CommandLineTools/usr/bin/git", "x")
	d.run("Library/Developer/CommandLineTools/usr/bin/git")
	d.run("usr/bin/git")
	d.run("Library/Frameworks/Python.framework/Versions/3.13/bin/python3.13")
	return d.err
}

// run makes a file that can be started.
func (d *disk) run(p string) {
	d.text(p, "#!/bin/sh\n")
	if d.err == nil {
		d.err = os.Chmod(d.path(p), 0o755)
	}
}

func (d *disk) link(to, p string) {
	if d.err != nil {
		return
	}
	if d.err = os.MkdirAll(filepath.Dir(d.path(p)), 0o755); d.err == nil {
		d.err = os.Symlink(to, d.path(p))
	}
}

func (d *disk) desktop(p string, lines ...string) {
	d.text(p, "[Desktop Entry]\nType=Application\n"+strings.Join(lines, "\n")+"\n")
}

// debian writes the list of packages. A dash marks one that came along with
// others.
func (d *disk) debian() {
	var status, states strings.Builder
	for _, p := range []struct{ name, version, section, about, web, exe, title string }{
		{"git", "1:2.51.0-1ubuntu1", "vcs", "fast, scalable, distributed revision control system", "https://git-scm.com/", "git", ""},
		{"ffmpeg", "7:7.1.1-1ubuntu4", "video", "Tools for transcoding, streaming and playing of multimedia files", "https://ffmpeg.org/", "ffmpeg", ""},
		{"docker.io", "28.5.1-0ubuntu1", "admin", "Linux container runtime", "https://mobyproject.org", "docker", ""},
		{"redis-server", "5:8.0.2-3", "database", "Persistent key-value database with network interface", "https://redis.io/", "redis-server", ""},
		{"code", "1.112.0-1773000000", "devel", "Code editing. Redefined.", "https://code.visualstudio.com/", "/usr/share/code/code", "Visual Studio Code"},
		{"google-chrome-stable", "145.0.7632.75-1", "web", "The web browser from Google", "https://chrome.google.com/", "/opt/google/chrome/chrome", "Google Chrome"},
		{"gimp", "3.0.6-1", "graphics", "GNU Image Manipulation Program", "https://www.gimp.org/", "gimp", "GNU Image Manipulation Program"},
		{"vlc", "3.0.21-11", "video", "multimedia player and streamer", "https://www.videolan.org/vlc/", "vlc", "VLC media player"},
		{"obs-studio", "32.0.4-1", "video", "recorder and streamer for live video content", "https://obsproject.com", "obs", "OBS Studio"},
		{"nautilus", "1:49.1-0ubuntu1", "gnome", "file manager and graphical shell for GNOME", "https://apps.gnome.org/Nautilus/", "nautilus", "Files"},
		{"htop", "3.4.1-5", "utils", "interactive processes viewer", "https://htop.dev/", "htop", "-Htop"},
		{"jq", "1.8.1-3", "utils", "lightweight and flexible command-line JSON processor", "https://jqlang.org", "jq", ""},
		{"ripgrep", "14.1.1-1", "utils", "recursively searches directories for a regex pattern", "https://github.com/BurntSushi/ripgrep", "rg", ""},
		{"tmux", "3.5a-3", "admin", "terminal multiplexer", "https://tmux.github.io/", "tmux", ""},
		{"build-essential", "12.12ubuntu1", "devel", "Informational list of build-essential packages", "", "", ""},
		{"nvidia-driver-580", "580.95.05-0ubuntu1", "restricted/x11", "NVIDIA driver metapackage", "http://www.nvidia.com", "", ""},
		{"openjdk-21-jdk", "21.0.9+10-1", "java", "OpenJDK Development Kit (JDK)", "https://openjdk.java.net/", "", ""},
		{"python3", "3.13.7-1", "-python", "interactive high-level object-oriented language (default python3 version)", "https://www.python.org/", "python3", ""},
		{"python3-pip", "25.1.1+dfsg-1ubuntu2", "python", "Python package installer", "https://pip.pypa.io/en/stable/", "", ""},
		{"python3-requests", "2.32.5+dfsg-1", "-python", "elegant and simple HTTP library for Python3, built for human beings", "https://requests.readthedocs.io/", "", ""},
		{"containerd", "2.1.3-0ubuntu3", "-admin", "daemon to control runC", "https://containerd.io", "", ""},
		{"libavcodec61", "7:7.1.1-1ubuntu4", "-libs", "FFmpeg library with de/encoders for audio/video codecs - runtime files", "https://ffmpeg.org/", "", ""},
		{"libssl3t64", "3.5.3-1ubuntu2", "-libs", "Secure Sockets Layer toolkit - shared libraries", "https://openssl-library.org/", "", ""},
		{"bash", "5.2.37-2ubuntu5", "-shells", "GNU Bourne Again SHell", "http://tiswww.case.edu/php/chet/bash/bashtop.html", "bash", ""},
	} {
		section, auto := strings.CutPrefix(p.section, "-")
		fmt.Fprintf(&status, "Package: %s\nStatus: install ok installed\nPriority: optional\nSection: %s\nInstalled-Size: %d\nMaintainer: Ubuntu Developers <ubuntu-devel-discuss@lists.ubuntu.com>\nArchitecture: amd64\nVersion: %s\nDescription: %s\n more text\nHomepage: %s\n",
			p.name, section, 900+len(p.about)*len(p.name)*7, p.version, p.about, p.web)
		if p.name == "bash" {
			status.WriteString("Essential: yes\n")
		}
		if auto {
			fmt.Fprintf(&states, "Package: %s\nArchitecture: amd64\nAuto-Installed: 1\n\n", p.name)
		}
		status.WriteString("\n")
		files := "/.\n/usr\n"
		if p.exe != "" {
			if p.exe[0] != '/' {
				p.exe = "/usr/bin/" + p.exe
			}
			d.run(p.exe[1:])
			files += p.exe + "\n"
		}
		if p.title != "" {
			title, terminal := strings.CutPrefix(p.title, "-")
			e := "/usr/share/applications/" + p.name + ".desktop"
			d.desktop(e[1:], "Name="+title, "Exec="+p.exe+" %U", "Icon="+p.name, fmt.Sprintf("Terminal=%v", terminal))
			d.text("usr/share/icons/hicolor/scalable/apps/"+p.name+".svg", fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48"><rect x="4" y="4" width="40" height="40" rx="9" fill="hsl(%d 55%% 48%%)"/><path d="M14 34 24 13l10 21z" fill="#fff"/></svg>`, len(p.about)*37%360))
			files += e + "\n"
		}
		d.text("var/lib/dpkg/info/"+p.name+".list", files)
	}
	d.run("usr/bin/dockerd")
	d.run("usr/bin/apt-get")
	d.run("usr/bin/python3.13")
	d.pip("usr/lib/python3/dist-packages", "requests", "2.32.5", "Python HTTP for Humans.", 1, false)
	d.pip("home/dev/.local/lib/python3.13/site-packages", "yt-dlp", "2025.12.8", "A feature-rich command-line audio/video downloader", 21, true)
	d.pip("home/dev/.local/lib/python3.13/site-packages", "openai-whisper", "20250625", "Robust Speech Recognition via Large-Scale Weak Supervision", 2, true)
	d.pip("home/dev/.local/lib/python3.13/site-packages", "numpy", "2.3.5", "Fundamental package for array computing in Python", 71, false)
	d.run("home/dev/.local/bin/whisper")
	d.desktop("usr/share/applications/org.gnome.Settings.desktop", "Name=Hidden", "Exec=/usr/bin/bash", "NoDisplay=true")
	// removed, but its settings are still there
	status.WriteString("Package: apache2\nStatus: deinstall ok config-files\nPriority: optional\nSection: httpd\nArchitecture: amd64\nVersion: 2.4.65-1\nDescription: Apache HTTP Server\n\n")
	d.text("var/lib/dpkg/status", status.String())
	d.text("var/lib/apt/extended_states", states.String())
}

func (d *disk) snaps() {
	for _, s := range []struct{ name, title, version, rev, kind, about, exe string }{
		{"firefox", "firefox", "148.0-1", "6791", "app", "Mozilla Firefox web browser", "Firefox"},
		{"spotify", "Spotify", "1.2.74.477", "90", "app", "Music for everyone", "Spotify"},
		{"core24", "Core 24", "20260911", "1225", "base", "Runtime environment based on Ubuntu 24.04", ""},
		{"snapd", "snapd", "2.73", "25935", "snapd", "Daemon and tooling that enable snap packages", ""},
	} {
		d.text("snap/"+s.name+"/"+s.rev+"/meta/snap.yaml", "name: "+s.name+"\nversion: '"+s.version+"'\nsummary: "+s.about+"\ntype: "+s.kind+"\ntitle: "+s.title+"\napps:\n  x:\n    command: x\n")
		d.link(s.rev, "snap/"+s.name+"/current")
		d.big("var/lib/snapd/snaps/"+s.name+"_"+s.rev+".snap", nil, int64(60+len(s.about)*3)*mb)
		if s.exe != "" {
			d.desktop("var/lib/snapd/desktop/applications/"+s.name+"_"+s.name+".desktop", "Name="+s.exe, "Exec=env BAMF_DESKTOP_FILE_HINT=x /snap/bin/"+s.name+" %U", "Icon=/snap/"+s.name+"/current/icon.png")
		}
	}
	d.run("usr/bin/snap")
	d.link("../../usr/bin/snap", "snap/bin/firefox")
}

// Sum is the SHA-256 sum of a file, as releases name it.
func Sum(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func (d *disk) flatpak(id, name, version, about string) {
	const root = "var/lib/flatpak/"
	dir := root + "app/" + id + "/x86_64/stable/" + strings.Repeat("a", 64) + "/"
	d.text(dir+"metadata", "[Application]\nname="+id+"\nruntime=org.gnome.Platform/x86_64/49\n")
	d.text(dir+"files/share/metainfo/"+id+".metainfo.xml", `<component type="desktop-application"><id>`+id+`</id><developer id="x"><name>Its makers</name></developer><url type="homepage">https://example.com/`+name+`</url><releases><release version="`+version+`" date="2026-12-01"/><release version="0.0.1"/></releases></component>`)
	if _, err := os.Lstat(d.path(root + "app/" + id + "/current")); err != nil {
		d.link("x86_64/stable", root+"app/"+id+"/current")
		d.link(strings.Repeat("a", 64), root+"app/"+id+"/x86_64/stable/active")
	}
	d.desktop(root+"exports/share/applications/"+id+".desktop", "Name="+name, "Comment="+about, "Exec=/usr/bin/flatpak run --branch=stable --arch=x86_64 --command=x "+id, "Icon="+id)
}

func (d *disk) flatpaks() {
	const root = "var/lib/flatpak/"
	d.flatpak("com.discordapp.Discord", "Discord", "0.0.119", "Messaging, voice and video client")
	d.flatpak("com.jeffser.Alpaca", "Alpaca", "8.4.1", "Chat with local AI models")
	d.text(root+"runtime/org.gnome.Platform/x86_64/49/"+strings.Repeat("b", 64)+"/metadata", "[Runtime]\n")
	d.link(strings.Repeat("b", 64), root+"runtime/org.gnome.Platform/x86_64/49/active")
	d.run("usr/bin/flatpak")
}

// unixTools are what npm, uv, pip, Cargo and scripts put on both systems.
// prefix is where npm keeps global packages.
func (d *disk) unixTools(prefix string) {
	const h = home
	if prefix != "opt/homebrew" {
		d.run(prefix + "/bin/node")
	}
	npm := func(name, version, about, web, bin string) {
		p := prefix + "/lib/node_modules/" + name + "/"
		d.json(p+"package.json", map[string]any{"name": name, "version": version, "description": about, "homepage": web, "license": "MIT", "bin": map[string]string{bin: "bin/" + bin + ".js"}})
		d.run(p + "bin/" + bin + ".js")
		d.link("../lib/node_modules/"+name+"/bin/"+bin+".js", prefix+"/bin/"+bin)
		if mb := npmSizes[name]; mb > 0 {
			d.big(p+"node_modules/parts.bin", nil, int64(mb)<<20)
		}
	}
	d.json(prefix+"/lib/node_modules/npm/package.json", map[string]any{"name": "npm", "version": "11.21.3", "description": "a package manager for JavaScript"})
	d.text(prefix+"/lib/node_modules/npm/bin/npm-cli.js", "//")
	d.link("../lib/node_modules/npm/bin/npm-cli.js", prefix+"/bin/npm")
	npm("n8n", "2.48.3", "n8n Workflow Automation Tool", "https://n8n.io", "n8n")
	npm("@google/gemini-cli", "0.38.1", "Gemini CLI", "https://github.com/google-gemini/gemini-cli#readme", "gemini")
	npm("openclaw", "2026.12.18", "Multi-channel AI gateway with extensible messaging integrations", "https://github.com/openclaw/openclaw#readme", "openclaw")
	npm("typescript", "5.9.3", "TypeScript is a language for application scale JavaScript development", "https://www.typescriptlang.org/", "tsc")
	npm("vercel", "50.1.6", "The command-line interface for Vercel", "https://vercel.com", "vercel")
	npm("pm2", "6.0.14", "Production process manager for Node.JS applications with a built-in load balancer.", "https://pm2.keymetrics.io/", "pm2")
	d.json(h+".n8n/config", map[string]string{"encryptionKey": "not-a-real-key"})
	if b, err := data.ReadFile("data/n8n.sqlite"); err == nil {
		d.file(h+".n8n/database.sqlite", b)
	}

	d.uvTool("aider-chat", "aider", "0.86.1", "Aider is AI pair programming in your terminal", 6)
	d.uvTool("huggingface-hub", "hf", "1.4.0", "Client library to download and publish models, datasets and other repos on the huggingface.co hub", 5)
	d.run(h + ".local/share/uv/python/cpython-3.12.12-linux-x86_64-gnu/bin/python3.12")
	d.run(h + ".local/bin/uv")
	d.big(h+".local/share/claude/versions/2.3.14", []byte("x"), 190*mb)
	if d.err == nil {
		d.err = os.Chmod(d.path(h+".local/share/claude/versions/2.3.14"), 0o755)
	}
	d.link(d.path(h+".local/share/claude/versions/2.3.14"), h+".local/bin/claude")

	d.run(h + ".bun/bin/bun")
	d.json(h+".cargo/.crates2.json", map[string]any{"installs": map[string]any{"tauri-cli 2.9.6 (registry+https://github.com/rust-lang/crates.io-index)": map[string]any{"bins": []string{"cargo-tauri"}}}})
	d.run(h + ".cargo/bin/cargo-tauri")
	d.run(h + ".rustup/toolchains/stable-x86_64-unknown-linux-gnu/bin/rustc")
	d.text(h+".rustup/toolchains/stable-x86_64-unknown-linux-gnu/lib/rustlib/multirust-channel-manifest.toml", "manifest-version = \"2\"\n[pkg.cargo]\nversion = \"0.93.0 (abc 2026-11-01)\"\n\n[pkg.rustc]\nversion = \"1.92.0 (ded5c06cf 2026-12-08)\"\n")
	for _, v := range []struct {
		dir, ver string
		pkgs     []string
	}{{"Projects/video-tools/.venv", "3.12.12", []string{"torch", "diffusers", "fastapi", "numpy"}}, {"Projects/scraper/venv", "3.13.11", []string{"requests", "openai"}}} {
		d.text(v.dir+"/pyvenv.cfg", "home = x\nversion = "+v.ver+"\n")
		d.run(v.dir + "/bin/python")
		for _, p := range v.pkgs {
			d.pip(v.dir+"/lib/python"+v.ver[:4]+"/site-packages", p, "1.0.0", "", 40, true)
		}
	}
	// a tool that Ximium unpacked itself
	o := h + ".local/opt/llama-cpp/"
	d.run(o + "llama-server")
	d.json(o+".ximium.json", map[string]any{"tool": "llama-cpp", "version": "b13368", "exe": "llama-server", "links": []string{d.path(h + ".local/bin/llama-server")}, "when": time.Now().Unix() - 90000})
	d.link(d.path(o+"llama-server"), h+".local/bin/llama-server")
}

func (d *disk) uvTool(name, cmd, version, about string, mbs int) {
	const h = home
	t := h + ".local/share/uv/tools/" + name + "/"
	_ = os.Remove(d.path(h + ".local/bin/" + cmd))
	_ = os.RemoveAll(d.path(t))
	d.text(t+"uv-receipt.toml", "[tool]\nrequirements = [{ name = \""+name+"\" }]\nentrypoints = [\n    { name = \""+cmd+"\", install-path = \""+d.path(h+".local/bin/"+cmd)+"\", from = \""+name+"\" },\n]\n")
	d.text(t+"pyvenv.cfg", "home = "+d.path(h+".local/share/uv/python/cpython-3.12.12-linux-x86_64-gnu/bin")+"\nversion_info = 3.12.12\n")
	d.run(t + "bin/" + cmd)
	d.link("../../../python/cpython-3.12.12-linux-x86_64-gnu/bin/python3.12", t+"bin/python")
	d.link(d.path(t+"bin/"+cmd), h+".local/bin/"+cmd)
	d.pip(t+"lib/python3.12/site-packages", name, version, about, mbs, true)
}

func (d *disk) apps() {
	for _, a := range []struct{ name, id, version, maker, exe, cask string }{
		{"Ollama", "com.electron.ollama", "0.14.2", "", "Ollama", "ollama-app"},
		{"LM Studio", "ai.elementlabs.lmstudio", "0.4.6", "Copyright © 2026 Element Labs, Inc.", "LM Studio", ""},
		{"Claude", "com.anthropic.claudefordesktop", "1.9.241", "Copyright © 2026 Anthropic PBC", "Claude", ""},
		{"Cursor", "com.todesktop.230313mzl4w4u92", "2.6.18", "Copyright © 2026 Anysphere, Inc.", "Cursor", "cursor"},
		{"Visual Studio Code", "com.microsoft.VSCode", "1.112.0", "", "Electron", "visual-studio-code"},
		{"Docker", "com.docker.docker", "4.58.0", "Copyright © 2013-2026 Docker Inc. All rights reserved.", "com.docker.backend", "docker-desktop"},
		{"ComfyUI", "com.todesktop.241012ess7yxs0e", "0.9.2", "Copyright © 2026 Comfy Org", "ComfyUI", ""},
		{"Google Chrome", "com.google.Chrome", "145.0.7632.75", "Copyright 2026 Google LLC. All rights reserved.", "Google Chrome", ""},
		{"Firefox", "org.mozilla.firefox", "148.0", "", "firefox", "firefox"},
		{"Safari", "com.apple.Safari", "26.2", "Copyright © 2003-2026 Apple Inc. All rights reserved.", "Safari", ""},
		{"Pages", "com.apple.iWork.Pages", "15.1", "Copyright © 2008-2026 Apple Inc.", "Pages", "+"},
		{"VLC", "org.videolan.vlc", "3.0.21", "Copyright © 1996-2026 the VideoLAN team", "VLC", ""},
		{"Utilities/Terminal", "com.apple.Terminal", "2.15", "", "Terminal", ""},
	} {
		p := "Applications/" + a.name + ".app/Contents/"
		name := a.name[strings.LastIndexByte(a.name, '/')+1:]
		d.text(p+"Info.plist", `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>CFBundleName</key><string>`+name+`</string><key>CFBundleIdentifier</key><string>`+a.id+`</string><key>CFBundleShortVersionString</key><string>`+a.version+`</string>
<key>CFBundleExecutable</key><string>`+a.exe+`</string><key>NSHumanReadableCopyright</key><string>`+a.maker+`</string><key>LSUIElement</key><false/></dict></plist>`)
		d.run(p + "MacOS/" + a.exe)
		switch a.cask {
		case "":
		case "+":
			d.text(p+"_MASReceipt/receipt", "x")
		default:
			c := "opt/homebrew/Caskroom/" + a.cask + "/"
			d.link(d.path("Applications/"+a.name+".app"), c+a.version+"/"+a.name+".app")
			d.json(c+".metadata/"+a.version+"/20261201120000.000/Casks/"+a.cask+".json", map[string]any{"token": a.cask, "name": []string{a.name}, "desc": "About " + a.name, "homepage": "https://example.com/" + a.cask})
		}
	}
	d.run("Applications/Ollama.app/Contents/Resources/ollama")
	d.link(d.path("Applications/Ollama.app/Contents/Resources/ollama"), "usr/local/bin/ollama")
	d.run("Applications/Docker.app/Contents/Resources/bin/docker")
	d.link(d.path("Applications/Docker.app/Contents/Resources/bin/docker"), "usr/local/bin/docker")
}

func (d *disk) brew() {
	const root = "opt/homebrew/"
	d.run(root + "bin/brew")
	for _, f := range []struct{ name, version, about, web, exe string }{
		{"node", "25.9.0", "Open-source, cross-platform JavaScript runtime environment", "https://nodejs.org/", "node"},
		{"git", "2.52.0", "Distributed revision control system", "https://git-scm.com", "git"},
		{"ffmpeg", "8.0.1_2", "Play, record, convert, and stream select audio and video codecs", "https://ffmpeg.org/", "ffmpeg"},
		{"redis", "8.4.0", "Persistent key-value database, with built-in net interface", "https://redis.io/", "redis-server"},
		{"jq", "1.8.1", "Lightweight and flexible command-line JSON processor", "https://jqlang.github.io/jq/", "jq"},
		{"gh", "2.83.1", "GitHub command-line tool", "https://cli.github.com/", "gh"},
		{"python@3.14", "3.14.2", "Interpreted, interactive, object-oriented programming language", "https://www.python.org/", "python3.14"},
		{"-openssl@3", "3.6.0", "Cryptography and SSL/TLS Toolkit", "https://openssl-library.org", ""},
		{"-x265", "4.1", "H.265/HEVC encoder", "https://bitbucket.org/multicoreware/x265_git", ""},
	} {
		name, dep := strings.CutPrefix(f.name, "-")
		keg := root + "Cellar/" + name + "/" + f.version + "/"
		d.json(keg+"INSTALL_RECEIPT.json", map[string]any{"installed_on_request": !dep, "time": time.Now().Unix() - int64(len(f.about))*86400, "source": map[string]any{"tap": "homebrew/core"}})
		d.text(keg+".brew/"+name+".rb", "class X < Formula\n  desc \""+f.about+"\"\n  homepage \""+f.web+"\"\nend\n")
		d.link("../Cellar/"+name+"/"+f.version, root+"opt/"+name)
		if f.exe != "" {
			d.run(keg + "bin/" + f.exe)
			d.link("../Cellar/"+name+"/"+f.version+"/bin/"+f.exe, root+"bin/"+f.exe)
		}
	}
	d.text(root+"Cellar/redis/8.4.0/homebrew.mxcl.redis.plist", "x")
	c := root + "Caskroom/codex/"
	d.run(c + "0.80.0/codex-aarch64-apple-darwin")
	d.link(d.path(c+"0.80.0/codex-aarch64-apple-darwin"), root+"bin/codex")
	d.json(c+".metadata/0.80.0/20261201120000.000/Casks/codex.json", map[string]any{"token": "codex", "name": []string{"Codex"}, "desc": "OpenAI's coding agent that runs in your terminal", "homepage": "https://github.com/openai/codex"})
}
