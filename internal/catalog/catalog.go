// Package catalog is Ximium's knowledge of individual tools: how to recognise
// one that is installed, how to install it, and how to run it.
package catalog

import (
	"regexp"
	"strings"
)

// Kinds of thing in the list.
const (
	Service = "service" // runs in the background or serves a page
	Agent   = "agent"   // coding agents, AI editors, assistants
	Model   = "model"
	Runtime = "runtime" // Node.js, Python, Git ...
	Package = "package"
	Program = "program"
)

// Method is one way of installing a tool.
type Method struct {
	Via     string   `json:"via"` // winget, npm, uv, docker
	Pkg     string   `json:"pkg"`
	Node    string   `json:"node,omitempty"`    // Node.js versions it supports
	Python  string   `json:"python,omitempty"`  // Python uv should use
	With    string   `json:"with,omitempty"`    // package uv installs along with it
	Scripts []string `json:"scripts,omitempty"` // packages whose install step has to run; "x <25" only with such a Node.js
	Disk    int      `json:"disk,omitempty"`    // MB on disk, measured; 0 = not known
	Docker  *Docker  `json:"docker,omitempty"`

	Files map[string]string `json:"-"` // what to take from a release, see unix.go
}

// Docker describes the container a docker install creates.
type Docker struct {
	Ports   map[string]string // host port -> container port
	Volumes map[string]string // volume name -> path
	Env     map[string]string
}

// Run says how to start and recognise a running tool.
type Run struct {
	Bin    string            // command from the package, e.g. "n8n"
	Args   []string          // arguments that start it
	Exe    []string          // process names, for tools that are ordinary programs
	Port   int               // where it listens unless told otherwise
	Path   string            // page to open
	Health string            // path that answers 200 when ready
	Env    map[string]string // set when Ximium starts it
	CPU    []string          // extra arguments for GPU hold
	NoUI   bool              // nothing useful to open in a browser
	App    bool              // a window of its own; "open" launches it
	Login  *Login            // the account it wants before it starts
}

// Login is the first account of a service that does not start without one.
type Login struct {
	User string
	Env  string   // takes its password
	Not  []string // with one of these the person has seen to it already
}

// Tool is one entry.
type Tool struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Group   string   `json:"group"`
	Brand   string   `json:"brand"`
	Blurb   string   `json:"blurb"`
	Home    string   `json:"home"`
	Words   string   `json:"words,omitempty"` // extra search terms
	Install []Method `json:"install,omitempty"`
	Note    string   `json:"note,omitempty"`
	Only    string   `json:"-"` // the one system it exists for

	Cmd    string   `json:"cmd,omitempty"`    // command to open in a terminal
	Config []string `json:"config,omitempty"` // settings folder, relative to home

	Npm   []string `json:"-"` // npm names that are this tool
	Pip   []string `json:"-"` // PyPI names
	Prog  string   `json:"-"` // pattern for the name in Apps & features
	Msix  []string `json:"-"` // Store package names; * at the end stands for anything
	Image []string `json:"-"` // container images, without tag
	Ext   []string `json:"-"` // editor extension ids

	Run *Run `json:"-"`
}

// Bin is the command a package brings for this tool.
func (t *Tool) Bin() string {
	if t.Run != nil && t.Run.Bin != "" {
		return t.Run.Bin
	}
	bin, _, _ := strings.Cut(t.Cmd, " ")
	return bin
}

// Commands are the names of the programs a tool brings.
func (t *Tool) Commands() []string {
	var out []string
	if c, _, _ := strings.Cut(t.Cmd, " "); c != "" {
		out = append(out, c)
	}
	if t.Run != nil && t.Run.Bin != "" {
		out = append(out, t.Run.Bin)
	}
	return append(out, commands[t.ID]...)
}

// Groups in the order the Install page shows them.
var Groups = []struct{ ID, Name string }{
	{"automation", "Automation"},
	{"local", "Run models on this PC"},
	{"agents", "Agents for the terminal"},
	{"desktop", "AI editors and assistants"},
	{"media", "Images, audio and video"},
	{"build", "Build your own agents"},
	{"data", "Databases for agents"},
	{"base", "Foundations"},
}

func winget(id string) Method { return Method{Via: "winget", Pkg: id} }

// Tools is the catalogue.
var Tools = []*Tool{
	// Automation
	{
		ID: "n8n", Name: "n8n", Kind: Service, Group: "automation", Brand: "n8n",
		Blurb: "Build automations and AI agent workflows in a visual editor.",
		Home:  "https://n8n.io", Words: "workflow automation zapier",
		Install: []Method{{Via: "npm", Pkg: "n8n", Node: ">=24", Disk: 2500, Scripts: []string{
			"sqlite3", "isolated-vm", "msgpackr-extract", "@parcel/watcher", "protobufjs", "@confluentinc/kafka-javascript <25"}}},
		Npm: []string{"n8n"}, Image: []string{"n8nio/n8n", "docker.n8n.io/n8nio/n8n"}, Config: []string{".n8n"},
		Run: &Run{Bin: "n8n", Args: []string{"start"}, Port: 5678, Health: "/healthz", Env: map[string]string{
			"N8N_LISTEN_ADDRESS": "127.0.0.1"}},
	},
	{
		ID: "node-red", Name: "Node-RED", Kind: Service, Group: "automation", Brand: "nodered",
		Blurb: "Wire up devices, APIs and services with flows in the browser.",
		Home:  "https://nodered.org", Words: "flow iot automation",
		Install: []Method{{Via: "npm", Pkg: "node-red", Node: ">=22.9", Disk: 130}},
		Npm:     []string{"node-red"}, Image: []string{"nodered/node-red"}, Config: []string{".node-red"},
		Run: &Run{Bin: "node-red", Args: []string{"-D", "uiHost=127.0.0.1"}, Port: 1880},
	},
	{
		ID: "langflow", Name: "Langflow", Kind: Service, Group: "automation", Brand: "langflow",
		Blurb: "Drag-and-drop builder for agents and retrieval flows.",
		Home:  "https://www.langflow.org", Words: "rag visual builder",
		Install: []Method{{Via: "uv", Pkg: "langflow-base", With: "langflow", Python: "3.12"}}, // that is where its command is
		Pip:     []string{"langflow", "langflow-base"}, Image: []string{"langflowai/langflow"},
		Run: &Run{Bin: "langflow", Args: []string{"run", "--host", "127.0.0.1", "--no-open-browser"}, Port: 7860, Health: "/health",
			Login: &Login{User: "langflow", Env: "LANGFLOW_SUPERUSER_PASSWORD", Not: []string{"LANGFLOW_SUPERUSER", "LANGFLOW_AUTO_LOGIN"}}},
	},
	{
		ID: "openclaw", Name: "OpenClaw", Kind: Service, Group: "automation", Brand: "openclaw",
		Blurb: "Personal agent you talk to from your chat apps.",
		Home:  "https://openclaw.ai", Words: "clawdbot moltbot assistant gateway whatsapp telegram",
		Install: []Method{{Via: "npm", Pkg: "openclaw", Node: ">=24.16 <25 || >=26.1", Disk: 630,
			Scripts: []string{"openclaw", "esbuild", "protobufjs"}}},
		Note: "After installing, open it in a terminal and run its setup once.",
		Npm:  []string{"openclaw", "clawdbot", "moltbot"}, Config: []string{".openclaw"}, Cmd: "openclaw",
		Run: &Run{Bin: "openclaw", Args: []string{"gateway"}, Port: 18789},
	},
	{
		ID: "omniroute", Name: "OmniRoute", Kind: Service, Group: "automation", Brand: "omniroute",
		Blurb: "One local address in front of many AI providers.",
		Home:  "https://omniroute.online", Words: "gateway router proxy llm",
		Install: []Method{{Via: "npm", Pkg: "omniroute", Node: ">=22.22.2 <23 || >=24 <27", Disk: 2770,
			Scripts: []string{"omniroute", "keytar", "onnxruntime-node", "@parcel/watcher", "@swc/core", "protobufjs", "esbuild"}}},
		Npm: []string{"omniroute"}, Config: []string{".omniroute"}, Cmd: "omniroute",
		Run: &Run{Bin: "omniroute", Port: 20128},
	},
	{
		ID: "flowise", Name: "Flowise", Kind: Service, Group: "automation", Brand: "",
		Blurb: "Visual builder for LLM apps.", Home: "https://flowiseai.com",
		Npm: []string{"flowise"}, Image: []string{"flowiseai/flowise"}, Config: []string{".flowise"},
		Run: &Run{Bin: "flowise", Args: []string{"start"}, Port: 3000},
	},

	// Run models on this PC
	{
		ID: "ollama", Name: "Ollama", Kind: Service, Group: "local", Brand: "ollama",
		Blurb: "Download and run open models with one command.",
		Home:  "https://ollama.com", Words: "llm local models llama qwen gemma",
		Install: []Method{winget("Ollama.Ollama")},
		Prog:    `^Ollama( version|$)`, Image: []string{"ollama/ollama"}, Config: []string{".ollama"}, Cmd: "ollama",
		Run: &Run{Exe: []string{"ollama.exe", "ollama app.exe"}, Args: []string{"serve"}, Port: 11434, Health: "/api/version", NoUI: true},
	},
	{
		ID: "lm-studio", Name: "LM Studio", Kind: Service, Group: "local", Brand: "lmstudio",
		Blurb: "Find, download and chat with local models in a desktop app.",
		Home:  "https://lmstudio.ai", Words: "llm gguf local chat",
		Install: []Method{winget("ElementLabs.LMStudio")},
		Prog:    `^LM Studio\b`, Config: []string{".lmstudio"},
		Run: &Run{Exe: []string{"LM Studio.exe"}, Port: 1234, App: true},
	},
	{
		ID: "open-webui", Name: "Open WebUI", Kind: Service, Group: "local", Brand: "openwebui",
		Blurb: "Chat page for your local models, with documents and tools.",
		Home:  "https://openwebui.com", Words: "chat ui ollama web",
		Install: []Method{{Via: "uv", Pkg: "open-webui", Python: "3.11"}},
		Pip:     []string{"open-webui"}, Image: []string{"ghcr.io/open-webui/open-webui"},
		Run: &Run{Bin: "open-webui", Args: []string{"serve", "--host", "127.0.0.1"}, Port: 8080, Health: "/health", Env: map[string]string{
			"PYTHONUTF8": "1"}},
	},
	{
		ID: "jan", Name: "Jan", Kind: Service, Group: "local", Brand: "menlo",
		Blurb: "Offline ChatGPT alternative with a local API.",
		Home:  "https://jan.ai", Words: "llm chat offline",
		Install: []Method{winget("Jan.Jan")}, Prog: `^Jan$`,
		Run: &Run{Exe: []string{"Jan.exe"}, Port: 1337, App: true},
	},
	{
		ID: "msty", Name: "Msty", Kind: Service, Group: "local", Brand: "",
		Blurb: "Chat with local and online models side by side.",
		Home:  "https://msty.ai", Words: "llm chat compare",
		Install: []Method{winget("CloudStack.Msty")}, Prog: `^Msty( ?Studio)?\b`,
		Run: &Run{Exe: []string{"Msty.exe", "MstyStudio.exe"}, App: true},
	},
	{
		ID: "cherry-studio", Name: "Cherry Studio", Kind: Service, Group: "local", Brand: "cherrystudio",
		Blurb: "Desktop client for many model providers and local models.",
		Home:  "https://cherry-ai.com", Words: "llm chat client",
		Install: []Method{winget("kangfenmao.CherryStudio")}, Prog: `^Cherry Studio\b`,
		Run: &Run{Exe: []string{"Cherry Studio.exe"}, App: true},
	},
	{
		ID: "anythingllm", Name: "AnythingLLM", Kind: Service, Group: "local", Brand: "",
		Blurb: "Chat with your documents using local or hosted models.",
		Home:  "https://anythingllm.com", Prog: `^AnythingLLM\b`, Image: []string{"mintplexlabs/anythingllm"},
		Run: &Run{Exe: []string{"AnythingLLM.exe"}, Port: 3001, App: true},
	},
	{
		ID: "gpt4all", Name: "GPT4All", Kind: Service, Group: "local", Brand: "",
		Blurb: "Private local chat for everyday PCs.", Home: "https://www.nomic.ai/gpt4all", Prog: `^GPT4All\b`,
		Run: &Run{Exe: []string{"chat.exe"}, App: true},
	},
	{
		ID: "llama-cpp", Name: "llama.cpp", Kind: Service, Group: "local", Brand: "",
		Blurb: "The engine behind most local model apps, as plain command-line tools.",
		Home:  "https://github.com/ggml-org/llama.cpp", Words: "llama-server gguf inference",
		Install: []Method{winget("ggml.llamacpp")}, Prog: `^llama\.cpp\b`, Cmd: "llama-cli --help",
		Run: &Run{Exe: []string{"llama-server.exe"}, Port: 8080},
	},
	{
		ID: "unsloth", Name: "Unsloth", Kind: Service, Group: "local", Brand: "unsloth",
		Blurb: "Fine-tune and run open models.", Home: "https://unsloth.ai", Pip: []string{"unsloth", "unsloth-studio"},
		Prog: `^Unsloth\b`, Config: []string{".unsloth"}, Run: &Run{Port: 8888},
	},

	// Agents for the terminal
	{
		ID: "claude-code", Name: "Claude Code", Kind: Agent, Group: "agents", Brand: "claudecode",
		Blurb: "Anthropic's coding agent.", Home: "https://claude.com/product/claude-code", Words: "anthropic cli",
		Install: []Method{winget("Anthropic.ClaudeCode")},
		Npm:     []string{"@anthropic-ai/claude-code"}, Prog: `^Claude Code\b`, Ext: []string{"anthropic.claude-code"}, Cmd: "claude", Config: []string{".claude"},
		Run: &Run{Exe: []string{"claude.exe"}, NoUI: true},
	},
	{
		ID: "codex", Name: "Codex", Kind: Agent, Group: "agents", Brand: "codex",
		Blurb: "OpenAI's coding agent.", Home: "https://openai.com/codex", Words: "openai cli gpt",
		Install: []Method{winget("OpenAI.Codex")},
		Npm:     []string{"@openai/codex"}, Prog: `^Codex( CLI)?$`, Ext: []string{"openai.chatgpt"}, Cmd: "codex", Config: []string{".codex"},
		Run: &Run{Exe: []string{"codex.exe"}, NoUI: true},
	},
	{
		ID: "gemini-cli", Name: "Gemini CLI", Kind: Agent, Group: "agents", Brand: "geminicli",
		Blurb: "Google's Gemini agent.", Home: "https://github.com/google-gemini/gemini-cli", Words: "google cli",
		Install: []Method{{Via: "npm", Pkg: "@google/gemini-cli", Node: ">=20", Disk: 125, Scripts: []string{"@github/keytar", "node-pty"}}},
		Npm:     []string{"@google/gemini-cli"}, Ext: []string{"google.geminicodeassist", "google.gemini-cli-vscode-ide-companion"}, Cmd: "gemini", Config: []string{".gemini"},
	},
	{
		ID: "copilot-cli", Name: "GitHub Copilot CLI", Kind: Agent, Group: "agents", Brand: "githubcopilot",
		Blurb: "GitHub's coding agent.", Home: "https://github.com/features/copilot/cli", Words: "microsoft cli",
		Install: []Method{winget("GitHub.Copilot")},
		Npm:     []string{"@github/copilot"}, Prog: `^(GitHub )?Copilot CLI\b`, Ext: []string{"github.copilot", "github.copilot-chat"}, Cmd: "copilot", Config: []string{".copilot"},
	},
	{
		ID: "opencode", Name: "OpenCode", Kind: Agent, Group: "agents", Brand: "opencode",
		Blurb: "Open-source coding agent that works with any model.", Home: "https://opencode.ai", Words: "sst cli open source",
		Install: []Method{{Via: "npm", Pkg: "opencode-ai", Node: ">=20", Disk: 410, Scripts: []string{"opencode-ai"}}},
		Npm:     []string{"opencode-ai"}, Prog: `^OpenCode\b`, Ext: []string{"sst-dev.opencode"}, Cmd: "opencode", Config: []string{".config/opencode"},
	},
	{
		ID: "qwen-code", Name: "Qwen Code", Kind: Agent, Group: "agents", Brand: "qwen",
		Blurb: "Alibaba's coding agent for Qwen models.", Home: "https://github.com/QwenLM/qwen-code", Words: "alibaba cli",
		Install: []Method{{Via: "npm", Pkg: "@qwen-code/qwen-code", Node: ">=22", Disk: 280, Scripts: []string{"@qwen-code/audio-capture"}}},
		Npm:     []string{"@qwen-code/qwen-code"}, Cmd: "qwen", Config: []string{".qwen"},
	},
	{
		ID: "kimi-code", Name: "Kimi Code", Kind: Agent, Group: "agents", Brand: "kimi",
		Blurb: "Moonshot's coding agent.", Home: "https://www.kimi.com/code", Words: "moonshot cli",
		Install: []Method{{Via: "npm", Pkg: "@moonshot-ai/kimi-code", Node: ">=24.15", Disk: 65, Scripts: []string{"@moonshot-ai/kimi-code"}}},
		Npm:     []string{"@moonshot-ai/kimi-code"}, Pip: []string{"kimi-cli"}, Cmd: "kimi", Config: []string{".kimi"},
	},
	{
		ID: "goose", Name: "goose", Kind: Agent, Group: "agents", Brand: "goose",
		Blurb: "Open-source agent that can use tools through MCP.", Home: "https://goose-docs.ai", Words: "block aaif mcp",
		Install: []Method{winget("AgenticAIFoundation.gooseCLI")}, Prog: `^goose\b`, Cmd: "goose",
		Run: &Run{Exe: []string{"goosed.exe", "goose.exe"}, NoUI: true},
	},
	{
		ID: "cline", Name: "Cline", Kind: Agent, Group: "agents", Brand: "cline",
		Blurb: "Autonomous coding agent for the terminal and editors.", Home: "https://cline.bot", Words: "claude dev",
		Install: []Method{{Via: "npm", Pkg: "cline", Node: ">=22", Disk: 410, Scripts: []string{"cline", "protobufjs"}}},
		Npm:     []string{"cline"}, Ext: []string{"saoudrizwan.claude-dev"}, Cmd: "cline", Config: []string{".cline"},
	},
	{
		ID: "kilo", Name: "Kilo Code", Kind: Agent, Group: "agents", Brand: "kilocode",
		Blurb: "Coding agent with a choice of hundreds of models.", Home: "https://kilo.ai",
		Install: []Method{{Via: "npm", Pkg: "@kilocode/cli", Node: ">=20", Disk: 660, Scripts: []string{"@kilocode/cli"}}},
		Npm:     []string{"@kilocode/cli"}, Ext: []string{"kilocode.kilo-code"}, Cmd: "kilo",
	},
	{
		ID: "crush", Name: "Crush", Kind: Agent, Group: "agents", Brand: "",
		Blurb: "Charm's terminal coding agent.", Home: "https://charm.land/crush", Words: "charmbracelet",
		Install: []Method{winget("charmbracelet.crush")},
		Npm:     []string{"@charmland/crush"}, Prog: `^crush\b`, Cmd: "crush",
	},
	{
		ID: "amp", Name: "Amp", Kind: Agent, Group: "agents", Brand: "amp",
		Blurb: "Coding agent from the makers of Sourcegraph.", Home: "https://ampcode.com", Words: "sourcegraph",
		Install: []Method{{Via: "npm", Pkg: "@ampcode/cli", Node: ">=20", Disk: 150, Scripts: []string{"@ampcode/cli"}}},
		Npm:     []string{"@ampcode/cli", "@sourcegraph/amp"}, Ext: []string{"sourcegraph.amp"}, Cmd: "amp",
	},
	{
		ID: "droid", Name: "Droid", Kind: Agent, Group: "agents", Brand: "",
		Blurb: "Factory's software engineering agent.", Home: "https://factory.ai", Words: "factory",
		Install: []Method{{Via: "npm", Pkg: "@factory/cli", Node: ">=20", Disk: 175, Scripts: []string{"@factory/cli"}}},
		Npm:     []string{"@factory/cli"}, Cmd: "droid", Config: []string{".factory"},
	},
	{
		ID: "pi", Name: "Pi", Kind: Agent, Group: "agents", Brand: "pi",
		Blurb: "Small, extensible coding agent.", Home: "https://pi.dev", Words: "earendil",
		Install: []Method{{Via: "npm", Pkg: "@earendil-works/pi-coding-agent", Node: ">=22.19", Disk: 170, Scripts: []string{"protobufjs"}}},
		Npm:     []string{"@earendil-works/pi-coding-agent", "@mariozechner/pi-coding-agent"}, Cmd: "pi", Config: []string{".pi"},
	},
	{
		ID: "mistral-vibe", Name: "Mistral Vibe", Kind: Agent, Group: "agents", Brand: "mistral",
		Blurb: "Mistral's coding agent.", Home: "https://github.com/mistralai/mistral-vibe",
		Install: []Method{{Via: "uv", Pkg: "mistral-vibe", Python: "3.12"}},
		Pip:     []string{"mistral-vibe"}, Cmd: "vibe", Config: []string{".vibe"},
	},
	{
		ID: "aider", Name: "Aider", Kind: Agent, Group: "agents", Brand: "",
		Blurb: "Pair programming in your git repository.", Home: "https://aider.chat", Words: "pair programming git",
		Install: []Method{{Via: "uv", Pkg: "aider-chat", Python: "3.12"}},
		Pip:     []string{"aider-chat"}, Cmd: "aider",
	},

	// AI editors and assistants
	{
		ID: "claude-desktop", Name: "Claude", Kind: Agent, Group: "desktop", Brand: "claude",
		Blurb: "Anthropic's desktop app.", Home: "https://claude.com/download", Words: "anthropic chat cowork",
		Install: []Method{winget("Anthropic.Claude")}, Prog: `^Claude$`, Msix: []string{"Claude", "AnthropicClaude*", "Anthropic.Claude*"},
		Run: &Run{Exe: []string{"Claude.exe"}, App: true, NoUI: true},
	},
	{
		ID: "chatgpt", Name: "ChatGPT", Kind: Agent, Group: "desktop", Brand: "openai",
		Blurb: "OpenAI's desktop app, with Codex built in.", Home: "https://openai.com/chatgpt/download", Words: "openai chat codex",
		Prog: `^ChatGPT$`, Msix: []string{"OpenAI.Codex", "OpenAI.ChatGPT*"},
		Run: &Run{Exe: []string{"ChatGPT.exe"}, App: true, NoUI: true},
	},
	{
		ID: "cursor", Name: "Cursor", Kind: Agent, Group: "desktop", Brand: "cursor",
		Blurb: "Code editor built around AI.", Home: "https://cursor.com", Words: "ide editor anysphere",
		Install: []Method{winget("Anysphere.Cursor")}, Prog: `^(Cursor( \(User\))?|Grok Build)$`, Config: []string{".cursor"},
		Run: &Run{Exe: []string{"Cursor.exe"}, App: true, NoUI: true},
	},
	{
		ID: "devin", Name: "Devin Desktop", Kind: Agent, Group: "desktop", Brand: "devin",
		Blurb: "Agentic code editor, called Windsurf until 2026.", Home: "https://devin.ai/desktop", Words: "ide editor windsurf codeium cognition",
		Install: []Method{winget("CognitionAI.DevinDesktop")}, Prog: `^(Windsurf|Devin)( Desktop)?( \(User\))?$`, Config: []string{".codeium/windsurf"},
		Run: &Run{Exe: []string{"Devin.exe", "Windsurf.exe"}, App: true, NoUI: true},
	},
	{
		ID: "antigravity-ide", Name: "Antigravity IDE", Kind: Agent, Group: "desktop", Brand: "antigravity",
		Blurb: "Google's code editor with agents built in.", Home: "https://antigravity.google/product/antigravity-ide", Words: "google editor gemini vscode",
		Install: []Method{winget("Google.AntigravityIDE")}, Prog: `^(Google )?Antigravity IDE\b`, Config: []string{".antigravity-ide"},
		Run: &Run{Exe: []string{"Antigravity IDE.exe"}, App: true, NoUI: true},
	},
	{
		ID: "antigravity", Name: "Antigravity", Kind: Agent, Group: "desktop", Brand: "antigravity",
		Blurb: "Google's app for running a team of coding agents.", Home: "https://antigravity.google", Words: "google gemini",
		Install: []Method{winget("Google.Antigravity")}, Prog: `^(Google )?Antigravity\b`, Config: []string{".gemini/antigravity"},
		Run: &Run{Exe: []string{"Antigravity.exe"}, App: true, NoUI: true},
	},
	{
		ID: "kiro", Name: "Kiro", Kind: Agent, Group: "desktop", Brand: "kiro",
		Blurb: "Amazon's spec-driven AI editor.", Home: "https://kiro.dev", Words: "aws ide editor",
		Install: []Method{winget("Amazon.Kiro")}, Prog: `^Kiro\b`, Config: []string{".kiro"},
		Run: &Run{Exe: []string{"Kiro.exe"}, App: true, NoUI: true},
	},
	{
		ID: "trae", Name: "Trae", Kind: Agent, Group: "desktop", Brand: "trae",
		Blurb: "ByteDance's AI editor.", Home: "https://www.trae.ai", Words: "bytedance ide editor",
		Install: []Method{winget("ByteDance.Trae")}, Prog: `^Trae\b`, Config: []string{".trae"},
		Run: &Run{Exe: []string{"Trae.exe"}, App: true, NoUI: true},
	},
	{
		ID: "zed", Name: "Zed", Kind: Agent, Group: "desktop", Brand: "zedindustries",
		Blurb: "Very fast editor with built-in agents.", Home: "https://zed.dev", Words: "ide editor",
		Install: []Method{winget("ZedIndustries.Zed")}, Prog: `^Zed\b`,
		Run: &Run{Exe: []string{"Zed.exe"}, App: true, NoUI: true},
	},
	{
		ID: "vscode", Name: "Visual Studio Code", Kind: Agent, Group: "desktop", Brand: "vscode",
		Blurb: "Microsoft's editor, home to most AI extensions.", Home: "https://code.visualstudio.com", Words: "vscode ide editor microsoft copilot",
		Install: []Method{winget("Microsoft.VisualStudioCode")}, Prog: `^(Microsoft )?Visual Studio Code( \(User\))?$`, Config: []string{".vscode"},
		Run: &Run{Exe: []string{"Code.exe"}, App: true, NoUI: true},
	},

	// Images, audio and video
	{
		ID: "comfyui", Name: "ComfyUI", Kind: Service, Group: "media", Brand: "comfyui",
		Blurb: "Node-based image and video generation.", Home: "https://www.comfy.org", Words: "stable diffusion flux image video",
		Install: []Method{winget("Comfy.ComfyUI-Desktop")}, Prog: `^Comfy(UI| Desktop)\b`,
		Run: &Run{Exe: []string{"ComfyUI.exe"}, Port: 8188, CPU: []string{"--cpu"}, App: true},
	},
	{
		ID: "pinokio", Name: "Pinokio", Kind: Service, Group: "media", Brand: "",
		Blurb: "Browser that installs open-source AI apps from scripts.", Home: "https://pinokio.co", Words: "launcher scripts",
		Install: []Method{winget("pinokiocomputer.pinokio")}, Prog: `^Pinokio\b`,
		Run: &Run{Exe: []string{"Pinokio.exe"}, App: true},
	},
	{
		ID: "whisper", Name: "Whisper", Kind: Agent, Group: "media", Brand: "openai",
		Blurb: "Turn speech into text from the command line.", Home: "https://github.com/openai/whisper", Words: "openai speech transcription subtitles",
		Install: []Method{{Via: "uv", Pkg: "openai-whisper", Python: "3.12"}},
		Pip:     []string{"openai-whisper"}, Cmd: "whisper --help",
	},
	{
		ID: "hyperframes", Name: "HyperFrames", Kind: Agent, Group: "media", Brand: "",
		Blurb: "Make videos from HTML with code and agents.", Home: "https://github.com/heygen-com/hyperframes", Words: "video render",
		Install: []Method{{Via: "npm", Pkg: "hyperframes", Node: ">=22.19", Disk: 120, Scripts: []string{"esbuild"}}},
		Npm:     []string{"hyperframes"}, Cmd: "hyperframes", Config: []string{".hyperframes"},
	},
	{
		ID: "ffmpeg", Name: "FFmpeg", Kind: Runtime, Group: "media", Brand: "ffmpeg",
		Blurb: "Convert and process any audio or video.", Home: "https://ffmpeg.org", Words: "video audio convert",
		Install: []Method{winget("Gyan.FFmpeg")}, Prog: `^FFmpeg\b`, Cmd: "ffmpeg -version",
	},

	// Build your own agents
	{
		ID: "crewai", Name: "CrewAI", Kind: Agent, Group: "build", Brand: "crewai",
		Blurb: "Python framework for teams of agents.", Home: "https://www.crewai.com", Words: "framework multi agent",
		Install: []Method{{Via: "uv", Pkg: "crewai", Python: "3.12"}}, Pip: []string{"crewai"}, Cmd: "crewai",
	},
	{
		ID: "jupyterlab", Name: "JupyterLab", Kind: Service, Group: "build", Brand: "jupyter",
		Blurb: "Notebooks for Python and data work.", Home: "https://jupyter.org", Words: "notebook python data",
		Install: []Method{{Via: "uv", Pkg: "jupyterlab", Python: "3.12"}}, Pip: []string{"jupyterlab"},
		Run: &Run{Bin: "jupyter-lab", Args: []string{"--no-browser", "--ip=127.0.0.1"}, Port: 8888},
	},
	{
		ID: "hf", Name: "Hugging Face CLI", Kind: Agent, Group: "build", Brand: "huggingface",
		Blurb: "Download models and datasets from the Hub.", Home: "https://huggingface.co", Words: "models datasets download",
		Install: []Method{{Via: "uv", Pkg: "hf", Python: "3.12"}}, Pip: []string{"hf", "huggingface-hub"}, Cmd: "hf",
	},
	{
		ID: "mcp-inspector", Name: "MCP Inspector", Kind: Agent, Group: "build", Brand: "mcp",
		Blurb: "Test and debug MCP servers in the browser.", Home: "https://github.com/modelcontextprotocol/inspector", Words: "model context protocol debug",
		Install: []Method{{Via: "npm", Pkg: "@modelcontextprotocol/inspector", Node: "^22.23.4 || ^24.22.1 || >=26.12.1", Disk: 120, Scripts: []string{"@modelcontextprotocol/inspector"}}},
		Npm:     []string{"@modelcontextprotocol/inspector"}, Cmd: "mcp-inspector",
	},

	// Databases for agents
	{
		ID: "qdrant", Name: "Qdrant", Kind: Service, Group: "data", Brand: "qdrant",
		Blurb: "Vector database for search and memory.", Home: "https://qdrant.tech", Words: "vector rag embeddings",
		Install: []Method{{Via: "docker", Pkg: "qdrant/qdrant:latest", Docker: &Docker{
			Ports: map[string]string{"6333": "6333", "6334": "6334"}, Volumes: map[string]string{"qdrant_storage": "/qdrant/storage"}}}},
		Image: []string{"qdrant/qdrant"}, Run: &Run{Port: 6333, Path: "/dashboard", Health: "/healthz"},
	},
	{
		ID: "pgvector", Name: "PostgreSQL with pgvector", Kind: Service, Group: "data", Brand: "postgresql",
		Blurb: "Postgres with vector search built in.", Home: "https://github.com/pgvector/pgvector", Words: "sql vector postgres",
		Install: []Method{{Via: "docker", Pkg: "pgvector/pgvector:pg17", Docker: &Docker{
			Ports: map[string]string{"5432": "5432"}, Volumes: map[string]string{"pgvector_data": "/var/lib/postgresql/data"},
			Env: map[string]string{"POSTGRES_PASSWORD": "postgres"}}}},
		Note:  "User and password are both postgres. It only accepts connections from this PC.",
		Image: []string{"pgvector/pgvector", "postgres"}, Run: &Run{Port: 5432, NoUI: true},
	},
	{
		ID: "redis", Name: "Redis", Kind: Service, Group: "data", Brand: "redis",
		Blurb: "In-memory store for queues and caching.", Home: "https://redis.io", Words: "cache queue memory",
		Install: []Method{{Via: "docker", Pkg: "redis:8", Docker: &Docker{
			Ports: map[string]string{"6379": "6379"}, Volumes: map[string]string{"redis_data": "/data"}}}},
		Image: []string{"redis"}, Run: &Run{Port: 6379, NoUI: true},
	},

	// Foundations
	{
		ID: "node", Name: "Node.js", Kind: Runtime, Group: "base", Brand: "nodedotjs",
		Blurb: "Runs JavaScript tools, most terminal agents among them.", Home: "https://nodejs.org", Words: "npm javascript",
		Install: []Method{winget("OpenJS.NodeJS.LTS")}, Prog: `^Node\.js$`, Cmd: "node",
	},
	{
		ID: "python", Name: "Python", Kind: Runtime, Group: "base", Brand: "python",
		Blurb: "The language most AI tools are written in.", Home: "https://www.python.org", Words: "pip",
		Install: []Method{winget("Python.Python.3.13")}, Prog: `^Python \d[\d.]*( \(\d+-bit\))?$`, Cmd: "python",
	},
	{
		ID: "uv", Name: "uv", Kind: Runtime, Group: "base", Brand: "uv",
		Blurb: "Installs Python tools, each in its own space.", Home: "https://docs.astral.sh/uv", Words: "astral python pip package",
		Install: []Method{winget("astral-sh.uv")}, Pip: []string{"uv"}, Prog: `^uv$`, Cmd: "uv",
	},
	{
		ID: "git", Name: "Git", Kind: Runtime, Group: "base", Brand: "git",
		Blurb: "Version control. Most coding agents expect it.", Home: "https://git-scm.com",
		Install: []Method{winget("Git.Git")}, Prog: `^Git( version .*)?$`, Cmd: "git --version",
	},
	{
		ID: "docker", Name: "Docker Desktop", Kind: Service, Group: "base", Brand: "docker",
		Blurb: "Runs databases and servers in containers.", Home: "https://www.docker.com/products/docker-desktop", Words: "containers wsl",
		Install: []Method{winget("Docker.DockerDesktop")}, Prog: `^Docker( Desktop)?$`,
		Note: "Needs a restart the first time.",
		Run:  &Run{Exe: []string{"Docker Desktop.exe"}, App: true, NoUI: true},
	},
	{
		ID: "gh", Name: "GitHub CLI", Kind: Runtime, Group: "base", Brand: "github",
		Blurb: "GitHub from the terminal.", Home: "https://cli.github.com",
		Install: []Method{winget("GitHub.cli")}, Prog: `^GitHub CLI$`, Cmd: "gh",
	},
	{
		ID: "bun", Name: "Bun", Kind: Runtime, Group: "base", Brand: "bun",
		Blurb: "Fast JavaScript runtime and package manager.", Home: "https://bun.sh",
		Install: []Method{winget("Oven-sh.Bun")}, Prog: `^Bun$`, Cmd: "bun",
	},
	{
		ID: "pnpm", Name: "pnpm", Kind: Runtime, Group: "base", Brand: "pnpm",
		Blurb: "Package manager that saves disk space.", Home: "https://pnpm.io",
		Install: []Method{winget("pnpm.pnpm")}, Npm: []string{"pnpm"}, Prog: `^pnpm$`, Cmd: "pnpm",
	},
	{
		ID: "homebrew", Name: "Homebrew", Kind: Runtime, Group: "base", Brand: "homebrew", Only: "darwin",
		Blurb: "Package manager that many tools for the Mac come through.", Home: "https://brew.sh", Words: "brew package manager",
		Note: "Its installer runs in a Terminal window and asks for your password there.", Cmd: "brew",
	},
	{
		ID: "terminal", Name: "Windows Terminal", Kind: Runtime, Group: "base", Brand: "", Only: "windows",
		Blurb: "Tabs, colours and proper text for the command line.", Home: "https://github.com/microsoft/terminal",
		Install: []Method{winget("Microsoft.WindowsTerminal")}, Prog: `^Windows Terminal$`, Msix: []string{"Microsoft.WindowsTerminal*"},
	},
}

type progRule struct {
	re *regexp.Regexp
	t  *Tool
}

var (
	byID    = map[string]*Tool{}
	byNpm   = map[string]*Tool{}
	byPip   = map[string]*Tool{}
	byExt   = map[string]*Tool{}
	byImage = map[string]*Tool{}
	byExe   = map[string]*Tool{}
	progs   []progRule
)

func init() {
	for _, t := range Tools {
		byID[t.ID] = t
		for _, n := range t.Npm {
			byNpm[n] = t
		}
		for _, n := range t.Pip {
			byPip[n] = t
		}
		for _, n := range t.Ext {
			byExt[n] = t
		}
		for _, n := range t.Image {
			byImage[n] = t
		}
		if t.Prog != "" {
			progs = append(progs, progRule{regexp.MustCompile(`(?i)` + t.Prog), t})
		}
		if t.Run != nil {
			for _, e := range t.Run.Exe {
				byExe[strings.ToLower(e)] = t
			}
		}
	}
}

// Get returns a tool by id, or nil.
func Get(id string) *Tool { return byID[id] }

// Npm, Pip, Ext, Image and Exe look a tool up by what a scanner found.
func Npm(name string) *Tool { return byNpm[name] }
func Pip(name string) *Tool { return byPip[NormPip(name)] }
func Ext(id string) *Tool   { return byExt[strings.ToLower(id)] }
func Exe(name string) *Tool { return byExe[strings.ToLower(name)] }

// Image matches a container image reference such as "n8nio/n8n:latest".
func Image(ref string) *Tool {
	ref = strings.TrimPrefix(ref, "docker.io/")
	ref = strings.TrimPrefix(ref, "library/")
	if i := strings.IndexByte(ref, '@'); i > 0 {
		ref = ref[:i]
	}
	if i := strings.LastIndexByte(ref, ':'); i > strings.LastIndexByte(ref, '/') {
		ref = ref[:i]
	}
	return byImage[ref]
}

// Prog matches a name from Apps & features.
func Prog(name string) *Tool {
	for _, p := range progs {
		if p.re.MatchString(name) {
			return p.t
		}
	}
	return nil
}

// Msix matches a Store package name.
func Msix(pkg string) *Tool {
	for _, t := range Tools {
		for _, m := range t.Msix {
			if stem, open := strings.CutSuffix(m, "*"); strings.EqualFold(pkg, m) || open && len(pkg) >= len(stem) && strings.EqualFold(pkg[:len(stem)], stem) {
				return t
			}
		}
	}
	return nil
}

// NormPip normalises a Python package name the way PyPI does.
func NormPip(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if r == '-' || r == '_' || r == '.' {
			dash = true
			continue
		}
		if dash && b.Len() > 0 {
			b.WriteByte('-')
		}
		dash = false
		b.WriteRune(r)
	}
	return b.String()
}
