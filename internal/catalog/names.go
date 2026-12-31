package catalog

import "strings"

// names are what Linux distributions, Homebrew, Flathub and the snap store
// call a tool.
var names = map[string][]string{
	"n8n": {"n8n"}, "node-red": {"node-red"},
	"ollama": {"ollama", "ollama-app", "ollama-cuda", "ollama-rocm", "ollama-vulkan"}, "lm-studio": {"lm-studio", "lmstudio", "lmstudio-bin"},
	"jan": {"jan", "jan-bin", "ai.jan.jan"}, "msty": {"mstystudio", "msty"}, "cherry-studio": {"cherry-studio", "cherry-studio-bin", "com.cherry_ai.cherrystudio"},
	"anythingllm": {"anythingllm"}, "gpt4all": {"gpt4all", "gpt4all-chat", "io.gpt4all.gpt4all"}, "llama-cpp": {"llama.cpp", "llama-cpp", "llama.cpp-cuda", "llama.cpp-vulkan"},
	"claude-code": {"claude-code"}, "codex": {"codex", "openai-codex", "openai-codex-bin"}, "gemini-cli": {"gemini-cli"}, "copilot-cli": {"copilot-cli", "github-copilot-cli"},
	"opencode": {"opencode", "opencode-bin"}, "qwen-code": {"qwen-code"}, "goose": {"block-goose-cli", "block-goose", "goose-cli"}, "crush": {"crush", "crush-bin"},
	"aider": {"aider", "aider-chat"}, "mistral-vibe": {"mistral-vibe"},
	"claude-desktop": {"claude", "claude-desktop"}, "chatgpt": {"chatgpt"}, "cursor": {"cursor", "cursor-bin", "grok-build-app"}, "devin": {"devin-desktop", "windsurf"},
	"antigravity": {"antigravity"}, "antigravity-ide": {"antigravity-ide"}, "kiro": {"kiro", "kiro-ide"}, "trae": {"trae"}, "zed": {"zed", "dev.zed.zed"},
	"vscode":  {"code", "visual-studio-code", "visual-studio-code-bin", "com.visualstudio.code"},
	"comfyui": {"comfy", "comfyui"}, "pinokio": {"pinokio"}, "whisper": {"openai-whisper"}, "ffmpeg": {"ffmpeg", "ffmpeg-free", "ffmpeg-full"},
	"jupyterlab": {"jupyterlab", "jupyterlab-app"}, "hf": {"hf", "huggingface-cli"}, "mcp-inspector": {"mcp-inspector"},
	"qdrant": {"qdrant"}, "redis": {"redis", "redis-server", "valkey", "valkey-server"}, "pgvector": {"pgvector"},
	"node": {"node", "nodejs", "nodejs-lts-krypton", "nodejs-lts-jod"}, "uv": {"uv", "astral-uv"}, "git": {"git", "git-core"},
	"docker": {"docker-desktop", "docker-ce", "docker.io", "moby-engine", "docker", "docker-engine", "com.docker.docker"},
	"gh":     {"gh", "github-cli"}, "bun": {"bun", "bun-bin"}, "pnpm": {"pnpm"},
}

// commands are programs of a tool besides the one that opens in a terminal.
var commands = map[string][]string{
	"docker": {"docker"}, "redis": {"redis-server", "valkey-server"}, "qdrant": {"qdrant"}, "llama-cpp": {"llama-server"}, "lm-studio": {"lm-studio", "lms"},
	"vscode": {"code"}, "cursor": {"cursor"}, "zed": {"zed", "zeditor"}, "antigravity": {"antigravity"}, "kiro": {"kiro"}, "python": {"python3"},
}

var byName = map[string]*Tool{}

func init() {
	for id, list := range names {
		t := Get(id)
		if t == nil {
			panic("no such tool: " + id)
		}
		for _, n := range list {
			byName[n] = t
		}
	}
}

// Named looks a tool up by what a package manager calls it.
func Named(pkg string) *Tool {
	pkg = strings.ToLower(pkg)
	if t := byName[pkg]; t != nil {
		return t
	}
	stem, _, ok := strings.Cut(pkg, "@") // node@24
	if ok {
		return byName[stem]
	}
	return nil
}
