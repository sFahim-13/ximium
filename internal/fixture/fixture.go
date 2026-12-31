// Package fixture lays out a folder like a Windows drive with a realistic set
// of tools on it. Tests scan it, and the development server shows it.
package fixture

import (
	"bytes"
	"embed"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

//go:embed data
var data embed.FS

type disk struct {
	root  string
	err   error
	reg   map[string]map[string]any
	n     int
	moved *strings.Replacer // where Linux and Mac keep what lies elsewhere on Windows
}

func (d *disk) path(p string) string {
	if d.moved != nil {
		p = d.moved.Replace(p)
	}
	return filepath.Join(d.root, filepath.FromSlash(p))
}

func (d *disk) file(p string, b []byte) {
	if d.err != nil {
		return
	}
	full := d.path(p)
	if d.err = os.MkdirAll(filepath.Dir(full), 0o755); d.err == nil {
		d.err = os.WriteFile(full, b, 0o644)
	}
	d.n++
	when := time.Now().Add(-time.Duration(d.n*7919%(400*24)) * time.Hour)
	_ = os.Chtimes(full, when, when)
	_ = os.Chtimes(filepath.Dir(full), when, when)
}

func (d *disk) text(p, s string) { d.file(p, []byte(s)) }

func (d *disk) json(p string, v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil && d.err == nil {
		d.err = err
	}
	d.file(p, b)
}

// big makes a file that looks large but takes no space.
func (d *disk) big(p string, head []byte, size int64) {
	d.file(p, head)
	if d.err == nil {
		d.err = os.Truncate(d.path(p), size)
	}
}

func (d *disk) exe(p, version string) {
	d.text(p, "MZ")
	d.text(p+".version", version)
}

func (d *disk) key(k string, kv ...any) {
	m := map[string]any{}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	d.reg[k] = m
}

const (
	home  = "Users/dev/"
	roam  = home + "AppData/Roaming/"
	local = home + "AppData/Local/"
	unins = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\`
	gb    = int64(1) << 30
	mb    = int64(1) << 20
)

// program adds an entry to Apps & features. mbs is the size it reports.
func (d *disk) program(hive, key, name, version, publisher, dir, exe string, mbs int) {
	kv := []any{"DisplayName", name, "DisplayVersion", version, "Publisher", publisher, "EstimatedSize", mbs << 10,
		"UninstallString", `"{root}/` + dir + `/unins000.exe"`, "InstallDate", time.Now().AddDate(0, 0, -(len(d.reg)*13)%500).Format("20060102")}
	if dir != "" {
		kv = append(kv, "InstallLocation", "{root}/"+dir)
	}
	if exe != "" {
		d.exe(dir+"/"+exe, version)
		kv = append(kv, "DisplayIcon", "{root}/"+dir+"/"+exe+",0")
	}
	d.key(hive+`\`+unins+key, kv...)
}

func (d *disk) npm(name, version, about, web, bin string) {
	p := roam + "npm/node_modules/" + name + "/"
	m := map[string]any{"name": name, "version": version, "description": about, "homepage": web, "license": "MIT"}
	if bin != "" {
		m["bin"] = map[string]string{bin: "bin/" + bin + ".js"}
		d.text(p+"bin/"+bin+".js", "// "+name)
		d.text(roam+"npm/"+bin+".cmd", "@node \"%~dp0\\node_modules\\"+name+"\\bin\\"+bin+".js\" %*")
	}
	if mb := npmSizes[name]; mb > 0 {
		d.big(p+"node_modules/parts.bin", nil, int64(mb)<<20)
	}
	d.json(p+"package.json", m)
}

// npmSizes is about what these take on a real disk, in MB.
var npmSizes = map[string]int{"n8n": 2460, "openclaw": 630, "omniroute": 2770, "@google/gemini-cli": 122, "hyperframes": 118, "typescript": 23,
	"vercel": 210, "pm2": 31, "wrangler": 190, "yarn": 5, "@playwright/mcp": 14, "node-red": 130}

func (d *disk) pip(site, name, version, about string, mbs int, asked bool) {
	p := site + "/" + strings.ReplaceAll(name, "-", "_") + "-" + version + ".dist-info/"
	d.text(p+"METADATA", "Metadata-Version: 2.3\nName: "+name+"\nVersion: "+version+"\nSummary: "+about+"\nProject-URL: Homepage, https://pypi.org/project/"+name+"\n\nLong text\nName: wrong\n")
	d.text(p+"INSTALLER", "pip\n")
	d.text(p+"RECORD", fmt.Sprintf("%s/__init__.py,sha256=x,%d\n%s/RECORD,,\n", name, int64(mbs)*mb/2, p))
	if asked {
		d.text(p+"REQUESTED", "")
	}
}

func gguf(arch, size string, ctx, fileType uint32) []byte {
	var b bytes.Buffer
	w := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	str := func(s string) { w(uint64(len(s))); b.WriteString(s) }
	b.WriteString("GGUF")
	w(uint32(3))
	w(uint64(300))
	w(uint64(4))
	str("general.architecture")
	w(uint32(8))
	str(arch)
	str("general.size_label")
	w(uint32(8))
	str(size)
	str(arch + ".context_length")
	w(uint32(4))
	w(ctx)
	str("general.file_type")
	w(uint32(4))
	w(fileType)
	return b.Bytes()
}

func safetensors(names ...string) []byte {
	h := map[string]any{}
	for i, n := range names {
		h[n] = map[string]any{"dtype": "F16", "shape": []int{64, 64}, "data_offsets": []int{i * 8192, (i + 1) * 8192}}
	}
	j, _ := json.Marshal(h)
	b := binary.LittleEndian.AppendUint64(nil, uint64(len(j)))
	return append(b, j...)
}

func (d *disk) ollama(name, family, params, quant string, size int64, ctx uint32) {
	repo, tag, _ := strings.Cut(name, ":")
	if !strings.Contains(repo, "/") {
		repo = "library/" + repo
	}
	id := fmt.Sprintf("%064x", len(d.reg)*7+len(name)*131+d.n)
	cfg := "c" + id[1:]
	m := home + ".ollama/models/"
	d.json(m+"manifests/registry.ollama.ai/"+repo+"/"+tag, map[string]any{
		"schemaVersion": 2, "config": map[string]any{"digest": "sha256:" + cfg, "size": 480},
		"layers": []any{
			map[string]any{"mediaType": "application/vnd.ollama.image.model", "digest": "sha256:" + id, "size": size},
			map[string]any{"mediaType": "application/vnd.ollama.image.license", "digest": "sha256:l" + id[1:], "size": 11343},
		}})
	d.json(m+"blobs/sha256-"+cfg, map[string]any{"model_family": family, "model_type": params, "file_type": quant})
	d.big(m+"blobs/sha256-"+id, gguf(family, params, ctx, 15), size)
}

func (d *disk) extension(editor, id, name, version, publisher, about string) {
	rel := strings.ToLower(id) + "-" + version
	d.json(home+editor+"/extensions/"+rel+"/package.json", map[string]any{"displayName": name, "description": about, "version": version})
	list := home + editor + "/extensions/extensions.json"
	var cur []any
	if b, err := os.ReadFile(d.path(list)); err == nil {
		_ = json.Unmarshal(b, &cur)
	}
	d.json(list, append(cur, map[string]any{"identifier": map[string]any{"id": id}, "version": version, "relativeLocation": rel,
		"metadata": map[string]any{"publisherDisplayName": publisher, "installedTimestamp": time.Now().AddDate(0, -len(cur)-1, 0).UnixMilli()}}))
}

// Build writes the whole drive under root, which should be empty.
func Build(root string) error {
	d := &disk{root: root, reg: map[string]map[string]any{}}
	d.programs()
	d.node()
	d.python()
	d.models()
	d.editors()
	d.rest()
	d.json("registry.json", d.reg)
	return d.err
}

func (d *disk) programs() {
	pf, lp := "Program Files/", local+"Programs/"
	p := d.program
	p("HKLM", "{NODE}", "Node.js", "24.18.0", "Node.js Foundation", pf+"nodejs", "node.exe", 101)
	p("HKLM", "Git_is1", "Git", "2.52.0", "The Git Development Community", pf+"Git", "git-bash.exe", 378)
	p("HKCU", "{44E83EFF}_is1", "Ollama version 0.14.2", "0.14.2", "Ollama", lp+"Ollama", "ollama app.exe", 1490)
	d.exe(lp+"Ollama/ollama.exe", "0.14.2")
	p("HKCU", "lmstudio", "LM Studio 0.4.6", "0.4.6", "LM Studio", lp+"LM Studio", "LM Studio.exe", 1780)
	p("HKLM", "Docker Desktop", "Docker Desktop", "4.58.0", "Docker Inc.", pf+"Docker/Docker", "Docker Desktop.exe", 3420)
	p("HKCU", "{771FD6B0}_is1", "Microsoft Visual Studio Code (User)", "1.112.0", "Microsoft Corporation", lp+"Microsoft VS Code", "Code.exe", 402)
	p("HKCU", "cursor", "Cursor (User)", "2.6.18", "Anysphere", lp+"cursor", "Cursor.exe", 690)
	p("HKCU", "antigravity", "Antigravity 2.12.2", "2.12.2", "Google LLC", lp+"Antigravity", "Antigravity.exe", 512)
	p("HKCU", "{IDE}_is1", "Antigravity IDE (User)", "2.5.5", "Google LLC", lp+"Antigravity IDE", "Antigravity IDE.exe", 488)
	p("HKCU", "AnthropicClaude", "Claude", "1.9.241", "Anthropic, PBC", local+"AnthropicClaude", "Claude.exe", 480)
	p("HKLM", "NVIDIA_CUDA", "NVIDIA CUDA Runtime 12.8", "12.8", "NVIDIA Corporation", "", "", 2200)
	p("HKLM", "{VC}", "Microsoft Visual C++ 2015-2022 Redistributable (x64) - 14.44.35211", "14.44.35211.0", "Microsoft Corporation", "", "", 21)
	p("HKLM", "{NET}", "Microsoft Windows Desktop Runtime - 9.0.11 (x64)", "9.0.11.35122", "Microsoft Corporation", "", "", 210)
	p("HKCU", "{PY313}", "Python 3.13.11 (64-bit)", "3.13.11150.0", "Python Software Foundation", "", "", 122)
	p("HKCU", "{PY311}", "Python 3.11.9 (64-bit)", "3.11.9150.0", "Python Software Foundation", "", "", 108)
	p("HKLM", "7-Zip", "7-Zip 25.01 (x64)", "25.01", "Igor Pavlov", pf+"7-Zip", "7zFM.exe", 6)
	p("HKLM", "Google Chrome", "Google Chrome", "145.0.7632.75", "Google LLC", pf+"Google/Chrome/Application", "chrome.exe", 640)
	p("HKLM", "Mozilla Firefox", "Mozilla Firefox (x64 en-US)", "148.0", "Mozilla", pf+"Mozilla Firefox", "firefox.exe", 243)
	p("HKLM", "OBS Studio", "OBS Studio", "32.0.4", "OBS Project", pf+"obs-studio", "obs64.exe", 389)
	p("HKLM", "VLC", "VLC media player", "3.0.23", "VideoLAN", pf+"VideoLAN/VLC", "vlc.exe", 189)
	p("HKLM", "Blender", "Blender", "5.1.0", "Blender Foundation", pf+"Blender Foundation/Blender 5.1", "blender.exe", 1130)
	p("HKLM", "Everything", "Everything 1.4.1.1030 (x64)", "1.4.1.1030", "voidtools", pf+"Everything", "Everything.exe", 3)
	d.key(`HKCU\`+unins+"Discord", "DisplayName", "Discord", "DisplayVersion", "1.0.9219", "Publisher", "Discord Inc.", "EstimatedSize", 96<<10,
		"InstallLocation", "{root}/"+local+"Discord", "DisplayIcon", "{root}/"+local+"Discord/app.ico", "UninstallString", "{root}/"+local+"Discord/Update.exe --uninstall")
	d.exe(local+"Discord/Update.exe", "")
	d.text(local+"Discord/app.ico", "ico")
	p("HKCU", "Figma", "Figma", "126.1.4", "Figma, Inc.", local+"Figma", "Figma.exe", 118)
	p("HKLM", "Notepad++", "Notepad++ (64-bit x64)", "8.9.1", "Notepad++ Team", pf+"Notepad++", "notepad++.exe", 18)
	p("HKLM", "Steam", "Steam", "2.10.91.91", "Valve Corporation", "Program Files (x86)/Steam", "steam.exe", 410)
	p("HKLM", "PowerToys", "PowerToys (Preview) x64", "0.98.1", "Microsoft Corporation", pf+"PowerToys", "PowerToys.exe", 1010)
	p("HKLM", "Audacity_is1", "Audacity 3.7.7", "3.7.7", "Audacity Team", pf+"Audacity", "Audacity.exe", 52)
	d.careless(pf)
	const card = `HKLM\SYSTEM\CurrentControlSet\Control\Class\{4d36e968-e325-11ce-bfc1-08002be10318}\`
	d.key(card+"0000", "DriverDesc", "Intel(R) UHD Graphics")
	d.key(card+"0001", "DriverDesc", "NVIDIA GeForce RTX 4070 Laptop GPU", "HardwareInformation.qwMemorySize", 8*gb)
	d.key(`HKLM\`+unins+"KB1", "DisplayName", "Security Update for Something", "UninstallString", "x", "ReleaseType", "Security Update")
	d.key(`HKLM\`+unins+"Sys", "DisplayName", "Hidden Component", "UninstallString", "x", "SystemComponent", 1)

	d.store("OpenAI.Codex", "26.1.9", "2p2nqsd0c76g0", "Codex", "OpenAI", "ChatGPT")
	d.store("5319275A.WhatsAppDesktop", "2.2607.1.0", "cv1g1gvanyjgm", "WhatsApp", "WhatsApp Inc.", "WhatsApp")
	d.store("Microsoft.WindowsTerminal", "1.24.3504.0", "8wekyb3d8bbwe", "Windows Terminal", "Microsoft Corporation", "Terminal")
	d.store("Microsoft.Windows.Photos", "2026.11120.1.0", "8wekyb3d8bbwe", "Microsoft Photos", "Microsoft Corporation", "Photos")
	d.store("Example.Meetings", "25.1.0.0", "8wekyb3d8bbwe", "Meetings", "Example", "-Background", "Meetings")
	d.store("Example.GraphicsCompanion", "1.0.0.0", "0a9344xs7nr4m", "Graphics Companion", "Example", "-Companion")
	d.store("MicrosoftCorporationII.WindowsSubsystemForLinux", "2.7.1.0", "8wekyb3d8bbwe", "Windows Subsystem for Linux", "Microsoft Corporation", "-WSL")
	d.store("Microsoft.VCLibs.140.00", "14.0.33519.0", "8wekyb3d8bbwe", "VCLibs", "Microsoft")
	d.key(msix+"Example.Leftover_1.0.0.0_x64__0a9344xs7nr4m", "PackageRootFolder", "{root}/Program Files/Gone", "DisplayName", "Leftover")
	d.key(`HKCU\Software\Microsoft\Windows\CurrentVersion\Lxss\{u}`, "DistributionName", "Ubuntu-24.04", "BasePath", "{root}/"+local+"wsl/{u}", "Version", 2)
	d.big(local+"wsl/{u}/ext4.vhdx", []byte("vhdxfile"), 14*gb)
	d.key(`HKCU\Software\Microsoft\Windows\CurrentVersion\Lxss\{d}`, "DistributionName", "docker-desktop", "BasePath", "{root}/"+local+"Docker/wsl/main", "Version", 2)
}

const msix = `HKCU\Software\Classes\Local Settings\Software\Microsoft\Windows\CurrentVersion\AppModel\Repository\Packages\`

// store registers a Store app. apps are the names in the Start menu; a dash
// marks one that is not shown there.
func (d *disk) store(pkg, version, hash, name, publisher string, apps ...string) {
	full := pkg + "_" + version + "_x64__" + hash
	dir := "Program Files/WindowsApps/" + full
	list := ""
	for i, a := range apps {
		entry := ""
		if strings.HasPrefix(a, "-") {
			a, entry = a[1:], ` AppListEntry="none"`
		}
		list += fmt.Sprintf(`<Application Id="App%d" Executable="app.exe"><uap:VisualElements DisplayName="%s" Square44x44Logo="Assets\Square44x44Logo.png"%s/></Application>`, i, a, entry)
	}
	d.text(dir+"/AppxManifest.xml", `<?xml version="1.0"?><Package xmlns="http://schemas.microsoft.com/appx/manifest/foundation/windows10" xmlns:uap="http://schemas.microsoft.com/appx/manifest/uap/windows10"><Properties><DisplayName>`+
		name+`</DisplayName><PublisherDisplayName>`+publisher+`</PublisherDisplayName><Logo>Assets\StoreLogo.png</Logo></Properties><Applications>`+list+`</Applications></Package>`)
	d.key(msix+full, "PackageRootFolder", "{root}/"+dir, "DisplayName", "@{"+full+"?ms-resource://"+pkg+"/Resources/Name}")
}

// careless adds programs that register themselves in the odd ways real ones do.
func (d *disk) careless(pf string) {
	add := func(key, name, version string, kv ...any) {
		d.key(`HKLM\`+unins+key, append([]any{"DisplayName", name, "DisplayVersion", version, "Publisher", "Example", "UninstallString", "MsiExec.exe /I" + key}, kv...)...)
	}
	// the icon names a program that is not there, the uninstaller sits above it
	d.exe(pf+"Android/Android Studio/bin/studio64.exe", "2026.2")
	d.exe(pf+"Android/Android Studio/uninstall.exe", "")
	add("Android Studio", "Android Studio", "2026.2", "DisplayIcon", "{root}/"+pf+"Android/Android Studio/bin/studio.exe", "UninstallString", "{root}/"+pf+"Android/Android Studio/uninstall.exe")
	// no icon at all, but Windows Installer keeps one
	const booster = "{A1B2C3D4-0011-2233-4455-66778899AABB}"
	add(booster, "Sound Booster", "1.1.28", "WindowsInstaller", 1)
	d.text("Windows/Installer/"+booster+"/ARPIcon", "ico")
	d.key(`HKLM\SOFTWARE\Classes\Installer\Products\4D3C2B1A11003322445566778899AABB`, "ProductIcon", "{root}/Windows/Installer/"+booster+"/ARPIcon,0")
	// the folder of the whole family
	d.exe(pf+"Paintworks/Paintworks Studio 2026/Studio.exe", "27.1")
	d.exe(pf+"Paintworks/Paintworks Reader/Reader.exe", "26.0")
	add("PWS_27", "Paintworks Studio  2026", "27.1", "InstallLocation", "{root}/"+pf+"Paintworks")
	// the setup kept for repairs, and an icon that is called like a program
	d.exe("ProgramData/Package Cache/{c0de}/ToolkitBundle.exe", "3.2")
	add("{c0de}", "Signal Toolkit", "3.2", "DisplayIcon", "{root}/ProgramData/Package Cache/{c0de}/ToolkitBundle.exe,0", "UninstallString", `"{root}/ProgramData/Package Cache/{c0de}/ToolkitBundle.exe"  /uninstall`)
	d.text("Windows/Installer/{b0a7}/tide.exe", "ico")
	add("{b0a7}", "Tide Tables", "4.0.2", "DisplayIcon", "{root}/Windows/Installer/{b0a7}/tide.exe", "WindowsInstaller", 1)
	// two kinds of processor, and a version in the name
	add("{VC86}", "Microsoft Visual C++ 2015-2022 Redistributable (x86) - 14.44.35211", "14.44.35211.0")
	add("{LX64}", "Lighting add-on x64", "0.0.7")
	add("{LX86}", "Lighting add-on x86", "0.0.7")
	add("{JDK}", "Eclipse Temurin JDK with Hotspot 21.0.9+10 (x64)", "21.0.9.10")
	add("{0f1e}.sdb", "Compatibility Database", "")
	// one entry for every language
	office := `"{root}/` + pf + `Common Files/Microsoft Shared/ClickToRun/OfficeClickToRun.exe" scenario=install scenariosubtype=ARP culture=`
	for _, l := range []string{"de-de", "en-us", "hi-in"} {
		add("Home2024Retail - "+l, "Microsoft Office Home 2024 - "+l, "16.0.19530.20138", "UninstallString", office+l)
		add("OneNoteFreeRetail - "+l, "Microsoft OneNote - "+l, "16.0.19530.20138", "UninstallString", office+l)
	}
}

func (d *disk) node() {
	d.exe("Program Files/nodejs/node.exe", "24.18.0")
	d.json("Program Files/nodejs/node_modules/npm/package.json", map[string]any{"name": "npm", "version": "11.21.3", "description": "a package manager for JavaScript"})
	d.text("Program Files/nodejs/node_modules/npm/bin/npm-cli.js", "//")
	d.text("Program Files/nodejs/node_modules/npm/npmrc", "prefix=${APPDATA}/npm\n")
	d.json("Program Files/nodejs/node_modules/corepack/package.json", map[string]any{"name": "corepack", "version": "0.34.2", "description": "Zero-runtime-dependency package acting as bridge"})
	n := d.npm
	n("n8n", "2.48.3", "n8n Workflow Automation Tool", "https://n8n.io", "n8n")
	n("@google/gemini-cli", "0.38.1", "Gemini CLI", "https://github.com/google-gemini/gemini-cli#readme", "gemini")
	n("openclaw", "2026.12.18", "Multi-channel AI gateway with extensible messaging integrations", "https://github.com/openclaw/openclaw#readme", "openclaw")
	n("omniroute", "3.8.51", "Smart AI router with auto fallback", "https://omniroute.online", "omniroute")
	n("hyperframes", "0.7.44", "HyperFrames CLI", "https://github.com/heygen-com/hyperframes", "hyperframes")
	n("typescript", "5.9.3", "TypeScript is a language for application scale JavaScript development", "https://www.typescriptlang.org/", "tsc")
	n("vercel", "50.1.6", "The command-line interface for Vercel", "https://vercel.com", "vercel")
	n("pm2", "6.0.14", "Production process manager for Node.JS applications with a built-in load balancer.", "https://pm2.keymetrics.io/", "pm2")
	n("wrangler", "4.61.0", "Command-line interface for all things Cloudflare Workers", "https://github.com/cloudflare/workers-sdk#readme", "wrangler")
	n("yarn", "1.22.22", "Fast, reliable, and secure dependency management.", "https://yarnpkg.com", "yarn")
	n("@playwright/mcp", "0.0.61", "Playwright Tools for MCP", "https://playwright.dev", "playwright-mcp")
	d.json("Projects/subtitle-tool/package.json", map[string]any{"name": "subtitle-tool", "version": "0.2.0", "description": "Cuts subtitles to length"})
	if d.err == nil {
		d.err = os.Symlink(d.path("Projects/subtitle-tool"), d.path(roam+"npm/node_modules/subtitle-tool"))
	}
	d.exe(home+".bun/bin/bun.exe", "1.3.9")
	d.json(home+".bun/install/global/package.json", map[string]any{"dependencies": map[string]string{"cowsay": "^1.6.0"}})
	d.json(home+".bun/install/global/node_modules/cowsay/package.json", map[string]any{"name": "cowsay", "version": "1.6.0", "description": "configurable talking cow"})
	d.json(home+".bun/install/global/node_modules/strip-ansi/package.json", map[string]any{"name": "strip-ansi", "version": "6.0.1"})
	if b, err := data.ReadFile("data/n8n.sqlite"); err == nil {
		d.file(home+".n8n/database.sqlite", b)
	}
	d.json(home+".n8n/config", map[string]string{"encryptionKey": "not-a-real-key"})
}

func (d *disk) python() {
	for _, v := range []struct{ tag, dir, ver string }{{"3.13", "Python313", "3.13.11"}, {"3.11", "Python311", "3.11.9"}} {
		dir := local + "Programs/Python/" + v.dir
		d.exe(dir+"/python.exe", v.ver)
		d.key(`HKCU\Software\Python\PythonCore\`+v.tag, "Version", v.ver)
		d.key(`HKCU\Software\Python\PythonCore\`+v.tag+`\InstallPath`, "", "{root}/"+dir+"/", "ExecutablePath", "{root}/"+dir+"/python.exe")
	}
	s := local + "Programs/Python/Python311/Lib/site-packages"
	for _, p := range []struct {
		n, v, about string
		mb          int
		asked       bool
	}{
		{"torch", "2.9.1+cu128", "Tensors and Dynamic neural networks in Python with strong GPU acceleration", 4710, true},
		{"torchvision", "0.24.1+cu128", "image and video datasets and models for torch deep learning", 21, true},
		{"transformers", "4.57.3", "Transformers: the model-definition framework for state-of-the-art machine learning models", 118, true},
		{"diffusers", "0.36.0", "State-of-the-art diffusion in PyTorch and JAX.", 38, true},
		{"openai-whisper", "20250625", "Robust Speech Recognition via Large-Scale Weak Supervision", 2, true},
		{"numpy", "2.3.5", "Fundamental package for array computing in Python", 71, false},
		{"pandas", "2.3.3", "Powerful data structures for data analysis, time series, and statistics", 67, true},
		{"requests", "2.32.5", "Python HTTP for Humans.", 1, true},
		{"fastapi", "0.128.0", "FastAPI framework, high performance, easy to learn, fast to code, ready for production", 2, true},
		{"moviepy", "2.2.1", "Video editing with Python", 1, true},
		{"opencv-python", "4.12.0.88", "Wrapper package for OpenCV python bindings.", 130, true},
		{"certifi", "2025.11.12", "Python package for providing Mozilla's CA Bundle.", 1, false},
		{"charset-normalizer", "3.4.4", "The Real First Universal Charset Detector.", 1, false},
		{"idna", "3.11", "Internationalized Domain Names in Applications (IDNA)", 1, false},
		{"urllib3", "2.5.0", "HTTP library with thread-safe connection pooling, file post, and more.", 1, false},
		{"sympy", "1.14.0", "Computer algebra system (CAS) in Python", 66, false},
		{"pydantic", "2.12.5", "Data validation using Python type hints", 4, false},
		{"tqdm", "4.67.1", "Fast, Extensible Progress Meter", 1, false},
		{"pip", "25.3", "The PyPA recommended tool for installing Python packages.", 9, true},
		{"setuptools", "80.9.0", "Easily download, build, install, upgrade, and uninstall Python packages", 7, false},
	} {
		d.pip(s, p.n, p.v, p.about, p.mb, p.asked)
	}
	// what pip makes for a command: a small program with a script behind it
	d.text(local+"Programs/Python/Python311/Scripts/whisper.exe", "MZ launcher PK __main__.py")
	d.text(s+"/moviepy-2.2.1.dist-info/direct_url.json", `{"url": "https://github.com/Zulko/moviepy", "vcs_info": {"vcs": "git", "commit_id": "c8a6a6c"}}`)
	s = local + "Programs/Python/Python313/Lib/site-packages"
	d.pip(s, "pip", "25.3", "The PyPA recommended tool for installing Python packages.", 9, true)
	d.pip(s, "yt-dlp", "2025.12.8", "A feature-rich command-line audio/video downloader", 21, true)
	d.pip(s, "pillow", "12.0.0", "Python Imaging Library (fork)", 14, true)
	d.pip(s, "elevenlabs", "2.27.0", "Client library for the ElevenLabs API", 9, true)

	t := roam + "uv/tools/aider-chat/"
	d.text(t+"uv-receipt.toml", "[tool]\nrequirements = [{ name = \"aider-chat\" }]\nentrypoints = [\n    { name = \"aider\", install-path = \""+d.path(home+".local/bin/aider.exe")+"\" },\n]\n")
	d.text(t+"pyvenv.cfg", "home = x\nversion_info = 3.12.12\n")
	d.exe(t+"Scripts/python.exe", "3.12.12")
	d.exe(t+"Scripts/aider.exe", "")
	d.exe(home+".local/bin/aider.exe", "")
	d.pip(t+"Lib/site-packages", "aider-chat", "0.86.1", "Aider is AI pair programming in your terminal", 6, true)
	d.pip(t+"Lib/site-packages", "litellm", "1.80.0", "Library to easily interface with LLM API providers", 60, false)
	d.exe(home+".local/bin/uv.exe", "0.9.18")

	d.exe(home+".local/bin/claude.exe", "2.3.14")
	d.text(home+".local/share/claude/versions/2.3.14", "x")
	d.text(home+".local/share/claude/versions/2.3.9", "x")

	for _, v := range []struct {
		dir, ver string
		pkgs     []string
	}{{"Projects/video-tools/.venv", "3.12.12", []string{"torch", "diffusers", "fastapi", "numpy"}}, {"Projects/scraper/venv", "3.13.11", []string{"requests", "openai"}}} {
		d.text(v.dir+"/pyvenv.cfg", "home = x\nversion = "+v.ver+"\n")
		d.exe(v.dir+"/Scripts/python.exe", v.ver)
		for _, p := range v.pkgs {
			d.pip(v.dir+"/Lib/site-packages", p, "1.0.0", "", 40, true)
		}
		// Things inside an environment must not be listed on their own.
		d.big(v.dir+"/Lib/site-packages/pkg/weights.safetensors", safetensors("a"), 90*mb)
	}
}

func (d *disk) models() {
	d.ollama("qwen3.8:27b", "qwen3next", "27.4B", "Q4_K_M", 17*gb+400*mb, 262144)
	d.ollama("gemma4:e4b", "gemma4", "7.9B", "Q4_K_M", 6*gb+200*mb, 131072)
	d.ollama("qwen3-coder:30b", "qwen3moe", "30.5B", "Q4_K_M", 18*gb+600*mb, 262144)
	d.ollama("llama3.2:3b", "llama", "3.2B", "Q4_K_M", 2*gb+19*mb, 131072)
	d.ollama("nomic-embed-text:latest", "nomic-bert", "137M", "F16", 274*mb, 2048)
	d.ollama("someone/my-writer:7b", "llama", "7.2B", "Q5_K_M", 5*gb+130*mb, 32768)
	d.json(home+".ollama/models/manifests/registry.ollama.ai/library/broken/latest", "nope")

	lm := home + ".lmstudio/models/"
	d.big(lm+"lmstudio-community/Qwen3.5-9B-GGUF/Qwen3.5-9B-Q4_K_M.gguf", gguf("qwen35", "9B", 262144, 15), 5*gb+680*mb)
	d.big(lm+"lmstudio-community/Qwen3.5-9B-GGUF/mmproj-Qwen3.5-9B-BF16.gguf", gguf("clip", "", 0, 32), 880*mb)
	d.big(lm+"unsloth/gpt-oss-20b-GGUF/gpt-oss-20b-Q4_K_M.gguf", gguf("gpt-oss", "20B", 131072, 15), 11*gb+620*mb)
	for i := 1; i <= 3; i++ {
		d.big(fmt.Sprintf(lm+"unsloth/GLM-4.7-GGUF/GLM-4.7-Q2_K-%05d-of-00003.gguf", i), gguf("glm4moe", "358B", 202752, 10), 45*gb)
	}

	hf := home + ".cache/huggingface/hub/"
	d.big(hf+"models--Systran--faster-whisper-large-v3/blobs/aaa", []byte("x"), 3*gb+90*mb)
	d.text(hf+"models--Systran--faster-whisper-large-v3/refs/main", "abc")
	d.big(hf+"models--black-forest-labs--FLUX.2-klein-4B/snapshots/abc/flux2-klein-4b.safetensors", safetensors("double_blocks.0.img_attn.qkv.weight"), 7*gb+750*mb)
	d.big(hf+"datasets--lj_speech/blobs/bbb", []byte("x"), 2*gb+600*mb)
	d.text(hf+"models--google--empty/refs/main", "abc")

	c := "AI/ComfyUI_windows_portable/"
	d.text(c+"ComfyUI/comfyui_version.py", "# generated\n__version__ = \"0.9.2\"\n")
	d.text(c+"ComfyUI/main.py", "")
	d.exe(c+"python_embeded/python.exe", "3.13.9")
	d.big(c+"ComfyUI/models/checkpoints/sd_xl_base_1.0.safetensors", safetensors("model.diffusion_model.input_blocks.0.0.weight", "conditioner.embedders.1.model.ln_final.weight"), 6*gb+950*mb)
	d.big(c+"ComfyUI/models/loras/film-grain-xl.safetensors", safetensors("lora_unet_down_blocks_0.lora_down.weight"), 228*mb)
	d.big(c+"ComfyUI/models/vae/ae.safetensors", safetensors("decoder.conv_in.weight"), 335*mb)
	d.big(c+"ComfyUI/models/text_encoders/t5xxl_fp8_e4m3fn.safetensors", safetensors("encoder.block.0.layer.0.SelfAttention.k.weight"), 4*gb+570*mb)
	d.big("Models/Mistral-Small-3.2-24B-Instruct-Q4_K_M.gguf", gguf("mistral3", "24B", 131072, 15), 14*gb+300*mb)
	d.text("Models/tiny.gguf", "GGUF")
	d.big(home+".cache/whisper/medium.pt", []byte("PK"), 1*gb+460*mb)
	d.big("AI/speech/Kokoro-82M-ONNX/onnx/model.onnx", []byte{8, 8}, 310*mb)
	// The same files once more, and one that only has the same size.
	d.big("Projects/audiobook/models/kokoro-v1/onnx/model.onnx", []byte{8, 8}, 310*mb)
	d.big("Projects/audiobook/models/narrator-v2.onnx", []byte{8, 9}, 310*mb)
	d.big("Models/gpt-oss-20b-Q4_K_M.gguf", gguf("gpt-oss", "20B", 131072, 15), 11*gb+620*mb)
	d.big("AI/hub/models--example--tiny-tts/snapshots/3f2a9c0e1b7d4c5a8e6f0a1b2c3d4e5f60718293/model.safetensors", safetensors("decoder.weight"), 330*mb)
	for i := 1; i <= 24; i++ {
		d.big(fmt.Sprintf("AI/speech/Narrator/voices/%03d.safetensors", i), safetensors("voice"), 12*mb)
	}
}

func (d *disk) editors() {
	e := d.extension
	e(".vscode", "ms-python.python", "Python", "2026.20.0", "Microsoft", "Python language support")
	e(".vscode", "anthropic.claude-code", "Claude Code for VS Code", "2.3.14", "Anthropic", "Claude Code for VS Code: harness the power of Claude Code without leaving your IDE")
	e(".vscode", "github.copilot-chat", "GitHub Copilot Chat", "0.41.2", "GitHub", "AI chat features powered by Copilot")
	e(".vscode", "esbenp.prettier-vscode", "Prettier - Code formatter", "11.0.2", "Prettier", "Code formatter using prettier")
	e(".vscode", "saoudrizwan.claude-dev", "Cline", "3.58.0", "Cline Bot Inc.", "Autonomous coding agent right in your IDE")
	e(".antigravity-ide", "ms-python.python", "Python", "2026.18.0", "Microsoft", "Python language support")

	d.json(roam+"Claude/claude_desktop_config.json", map[string]any{"mcpServers": map[string]any{
		"filesystem": map[string]any{"command": "npx", "args": []string{"-y", "@modelcontextprotocol/server-filesystem", `C:\Users\dev\Projects`}},
		"n8n":        map[string]any{"command": "npx", "args": []string{"-y", "supergateway", "--header", "Authorization: Bearer SECRET-TOKEN"}, "env": map[string]string{"N8N_API_KEY": "SECRET-ENV"}},
	}})
	d.json(home+".claude.json", map[string]any{"projects": map[string]any{"C:/x": map[string]any{"mcpServers": map[string]any{
		"playwright": map[string]any{"command": "cmd", "args": []string{"/c", "npx", "@playwright/mcp"}}}}}})
	d.text(home+".codex/config.toml", "model = \"gpt-5.6\"\n\n[mcp_servers.playwright]\ncommand = \"npx\"\nargs = [\"@playwright/mcp\"]\n\n[mcp_servers.playwright.env]\nTOKEN = \"SECRET-TOML\"\n\n[mcp_servers.\"context7\"]\nurl = \"https://mcp.context7.com/mcp?key=SECRET-URL\"\nenabled = false\n")
	d.text(roam+"Code/User/mcp.json", "{\n  // servers\n  \"servers\": { \"github\": { \"url\": \"https://api.githubcopilot.com/mcp/\", }, },\n}\n")
}

func (d *disk) rest() {
	d.json(home+"scoop/apps/ripgrep/current/manifest.json", map[string]any{"version": "15.1.0", "description": "Recursively searches directories for a regex pattern.", "homepage": "https://github.com/BurntSushi/ripgrep"})
	d.json(home+".cargo/.crates2.json", map[string]any{"installs": map[string]any{"tauri-cli 2.9.6 (registry+https://github.com/rust-lang/crates.io-index)": map[string]any{"bins": []string{"cargo-tauri.exe"}}}})
	d.exe(home+".cargo/bin/cargo-tauri.exe", "")
	d.text(home+".rustup/toolchains/stable-x86_64-pc-windows-msvc/bin/rustc.exe", "MZ")
	d.text(home+".rustup/toolchains/stable-x86_64-pc-windows-msvc/lib/rustlib/multirust-channel-manifest.toml", "manifest-version = \"2\"\n[pkg.cargo]\nversion = \"0.93.0 (abc 2026-11-01)\"\n\n[pkg.rustc]\nversion = \"1.92.0 (ded5c06cf 2026-12-08)\"\n")
	d.exe(local+"Android/Sdk/platform-tools/adb.exe", "")
	d.text(local+"Android/Sdk/platform-tools/source.properties", "Pkg.UserSrc=false\nPkg.Revision=36.0.2\n")
	d.text(home+".dotnet/tools/.store/dotnet-ef/9.0.11/x", "")
	d.text(home+".dotnet/tools/.store/dotnet-ef/10.0.1/x", "")
	d.text("ProgramData/chocolatey/lib/jq/jq.nuspec", "<package xmlns=\"http://schemas.microsoft.com/packaging/2015/06/nuspec.xsd\"><metadata><id>jq</id><version>1.8.1</version><title>jq</title><summary>Command-line JSON processor</summary><projectUrl>https://jqlang.org</projectUrl></metadata></package>")
	d.exe("tools/ffmpeg.exe", "8.0.1")
	d.json(roam+"nvm/v22.22.0/node_modules/npm/package.json", map[string]any{"name": "npm", "version": "10.9.4"})
	d.exe(roam+"nvm/v22.22.0/node.exe", "22.22.0")
}
