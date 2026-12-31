package catalog

import "strings"

// More ways of installing, for Linux and Mac:
//
//	cask    the file and checksum come from Homebrew's public list, which works without Homebrew
//	github  a file of the newest release on GitHub, with the checksum GitHub worked out
//	node    Node.js from nodejs.org
//	python  Python through uv
//	vscode  Microsoft's update service
//	system  the distribution's own packages: names for Debian, Fedora and Arch
//	brew    Homebrew itself
//	clt     Apple's Command Line Tools
//	script  the maker's own installer, in a terminal window
type ways struct{ linux, mac []Method }

func cask(token string) []Method { return []Method{{Via: "cask", Pkg: token}} }

// files names what to take from a release, by system and processor. {v} stands
// for the version.
func release(repo string, files map[string]string) []Method {
	return []Method{{Via: "github", Pkg: repo, Files: files}}
}

var unixWays = map[string]ways{
	"ollama": {linux: release("ollama/ollama", map[string]string{"linux/amd64": "ollama-linux-amd64.tar.zst", "linux/arm64": "ollama-linux-arm64.tar.zst"}), mac: cask("ollama-app")},
	"llama-cpp": both(release("ggml-org/llama.cpp", map[string]string{
		"linux/amd64": "llama-{t}-bin-ubuntu-x64.tar.gz", "linux/arm64": "llama-{t}-bin-ubuntu-arm64.tar.gz",
		"darwin/arm64": "llama-{t}-bin-macos-arm64.tar.gz", "darwin/amd64": "llama-{t}-bin-macos-x64.tar.gz"})),
	"lm-studio": both(cask("lm-studio")), "jan": both(cask("jan")), "cherry-studio": both(cask("cherry-studio")),
	"msty": {mac: cask("mstystudio")}, "anythingllm": {mac: cask("anythingllm")},

	"claude-code": both(cask("claude-code")), "codex": both(cask("codex")), "copilot-cli": both(cask("copilot-cli")),
	"goose": both(release("aaif-goose/goose", map[string]string{
		"linux/amd64": "goose-x86_64-unknown-linux-gnu.tar.gz", "linux/arm64": "goose-aarch64-unknown-linux-gnu.tar.gz",
		"darwin/arm64": "goose-aarch64-apple-darwin.tar.gz", "darwin/amd64": "goose-x86_64-apple-darwin.tar.gz"})),
	"crush": both(release("charmbracelet/crush", map[string]string{
		"linux/amd64": "crush_{v}_Linux_x86_64.tar.gz", "linux/arm64": "crush_{v}_Linux_arm64.tar.gz",
		"darwin/arm64": "crush_{v}_Darwin_arm64.tar.gz", "darwin/amd64": "crush_{v}_Darwin_x86_64.tar.gz"})),

	"claude-desktop": {mac: cask("claude")}, "chatgpt": {mac: cask("chatgpt")}, "cursor": both(cask("grok-build-app")), "devin": {mac: cask("devin-desktop")},
	"antigravity": both(cask("antigravity")), "antigravity-ide": {mac: cask("antigravity-ide")}, "kiro": {mac: cask("kiro")}, "trae": {mac: cask("trae")}, "zed": both(cask("zed")),
	"vscode": {linux: []Method{{Via: "vscode", Pkg: "code"}}, mac: cask("visual-studio-code")},

	"comfyui": {mac: cask("comfy")},
	"pinokio": both(release("pinokiocomputer/pinokio", map[string]string{
		"linux/amd64": "Pinokio-{v}.AppImage", "linux/arm64": "Pinokio-{v}-arm64.AppImage",
		"darwin/arm64": "Pinokio-{v}-arm64.dmg", "darwin/amd64": "Pinokio-{v}.dmg"})),
	"ffmpeg": {linux: []Method{{Via: "system", Pkg: "ffmpeg ffmpeg-free ffmpeg"}}, mac: []Method{{Via: "brew", Pkg: "ffmpeg"}}},

	"node": both([]Method{{Via: "node", Pkg: "lts"}}), "python": both([]Method{{Via: "python", Pkg: "3.13"}}),
	"uv": both(release("astral-sh/uv", map[string]string{
		"linux/amd64": "uv-x86_64-unknown-linux-gnu.tar.gz", "linux/arm64": "uv-aarch64-unknown-linux-gnu.tar.gz",
		"darwin/arm64": "uv-aarch64-apple-darwin.tar.gz", "darwin/amd64": "uv-x86_64-apple-darwin.tar.gz"})),
	"git": {linux: []Method{{Via: "system", Pkg: "git git git"}}, mac: []Method{{Via: "clt", Pkg: "git"}}},
	"docker": {linux: []Method{{Via: "system", Pkg: "docker.io,docker-compose-v2 moby-engine,docker-compose docker,docker-compose"}},
		mac: cask("docker-desktop")},
	"gh": both(release("cli/cli", map[string]string{
		"linux/amd64": "gh_{v}_linux_amd64.tar.gz", "linux/arm64": "gh_{v}_linux_arm64.tar.gz",
		"darwin/arm64": "gh_{v}_macOS_arm64.zip", "darwin/amd64": "gh_{v}_macOS_amd64.zip"})),
	"bun": both(release("oven-sh/bun", map[string]string{
		"linux/amd64": "bun-linux-x64-baseline.zip", "linux/arm64": "bun-linux-aarch64.zip",
		"darwin/arm64": "bun-darwin-aarch64.zip", "darwin/amd64": "bun-darwin-x64.zip"})),
	"pnpm":     both([]Method{{Via: "npm", Pkg: "pnpm", Node: ">=22", Disk: 20}}),
	"homebrew": {mac: []Method{{Via: "script", Pkg: "brew"}}},
}

func both(m []Method) ways { return ways{m, m} }

// Ways lists how a tool can be installed on a system. Nothing means that it
// has to come from its own site.
func (t *Tool) Ways(os string) []Method {
	if os == "windows" {
		return t.Install
	}
	if w, ok := unixWays[t.ID]; ok {
		if os == "darwin" {
			return w.mac
		}
		return w.linux
	}
	if len(t.Install) > 0 && t.Install[0].Via != "winget" {
		return t.Install
	}
	return nil
}

// Download returns the way in which Ximium fetches a tool itself, if it does.
func (t *Tool) Download(os string) (Method, bool) {
	for _, m := range t.Ways(os) {
		if m.Via == "cask" || m.Via == "github" || m.Via == "vscode" {
			return m, true
		}
	}
	return Method{}, false
}

// On returns the catalogue as it is on a system.
func On(os string) []*Tool {
	var out []*Tool
	for _, t := range Tools {
		if t.Only != "" && t.Only != os {
			continue
		}
		c := *t
		c.Install = t.Ways(os)
		if os != "windows" {
			c.Blurb, c.Note = Words(os, t.Blurb), Words(os, t.Note)
			if t.ID == "docker" {
				c.Note = ""
				if os == "linux" {
					c.Name, c.Home = "Docker", "https://docs.docker.com/engine"
				}
			}
			if t.ID == "python" && os == "linux" {
				c.Cmd = "python3"
			}
		}
		out = append(out, &c)
	}
	return out
}

// Words puts text that was written for Windows into the words of a system.
func Words(os, text string) string {
	switch os {
	case "darwin":
		return forMac.Replace(text)
	case "linux":
		return forLinux.Replace(text)
	}
	return text
}

var (
	forMac = strings.NewReplacer("this PC", "this Mac", "This PC", "This Mac", "the PC", "the Mac", "your PC", "your Mac", "the Recycle Bin", "the Trash", "Recycle Bin", "Trash",
		"Restart Ximium", "Restart Ximium", "Windows does not", "the Mac does not", "Windows may ask", "macOS may ask", "restart Windows", "restart the Mac")
	forLinux = strings.NewReplacer("this PC", "this computer", "This PC", "This computer", "the PC", "the computer", "your PC", "your computer", "the Recycle Bin", "the Trash", "Recycle Bin", "Trash",
		"Windows does not", "the system does not", "Windows may ask", "the system may ask", "restart Windows", "restart the computer")
)
