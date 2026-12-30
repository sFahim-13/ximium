package scan

import (
	"context"
	"path/filepath"
	"slices"

	"yapp/internal/catalog"
	"yapp/internal/sys"
)

// All returns every source.
func All() []*Source {
	list := []*Source{
		{ID: "programs", Label: "Windows programs", Scan: scanPrograms},
		{ID: "store", Label: "Store apps", Scan: scanStore},
		{ID: "npm", Label: "npm and friends", Scan: scanNpm, Watch: watchNpm},
		{ID: "python", Label: "Python", Scan: scanPython, Watch: func(s *sys.System) []string {
			var out []string
			for _, e := range pythonEnvs(s) {
				out = append(out, filepath.Join(e.dir, "Lib", "site-packages"))
			}
			return out
		}},
		{ID: "pytools", Label: "uv and pipx tools", Scan: scanPyTools, Watch: func(s *sys.System) []string { return append(pipxDirs(s), uvToolDir(s)) }},
		{ID: "ollama", Label: "Ollama models", Scan: scanOllama, Watch: func(s *sys.System) []string {
			man := filepath.Join(OllamaModels(s), "manifests")
			lib := filepath.Join(man, "registry.ollama.ai", "library")
			out := []string{man, lib}
			for _, d := range subdirs(lib) {
				out = append(out, filepath.Join(lib, d))
			}
			return out
		}},
		{ID: "lmstudio", Label: "LM Studio models", Scan: scanLMStudio, Watch: func(s *sys.System) []string {
			var out []string
			for _, d := range LMStudioModels(s) {
				out = append(out, d)
				for _, p := range subdirs(d) {
					out = append(out, filepath.Join(d, p))
				}
			}
			return out
		}},
		{ID: "hf", Label: "Hugging Face cache", Scan: scanHF, Watch: func(s *sys.System) []string { return []string{HFCache(s)} }},
		{ID: "commands", Label: "Standalone tools", Scan: scanCommands, Watch: func(s *sys.System) []string { return []string{filepath.Join(s.Home, ".local", "bin")} }},
		{ID: "extensions", Label: "Editor extensions", Scan: scanExtensions, Watch: func(s *sys.System) []string {
			var out []string
			for _, e := range editors {
				out = append(out, filepath.Join(s.Home, e.dir, "extensions"))
			}
			return out
		}},
		{ID: "mcp", Label: "MCP servers", Scan: scanMCP},
		{ID: "runtimes", Label: "Runtimes", Scan: scanRuntimes},
		{ID: "wsl", Label: "Linux on Windows", Scan: scanWSL},
		{ID: "other", Label: "Cargo, Go, Scoop, Chocolatey", Scan: scanOther, Watch: func(s *sys.System) []string {
			return []string{filepath.Join(scoopDir(s), "apps"), filepath.Join(s.Home, "go", "bin"), filepath.Join(s.Home, ".cargo")}
		}},
		{ID: "docker", Label: "Docker", Scan: scanDocker},
		{ID: "files", Label: "Files on your drives", Scan: scanFiles, Slow: true},
	}
	for _, src := range list {
		inner := src.Scan
		src.Scan = func(ctx context.Context, s *sys.System) ([]Item, error) {
			items, err := inner(ctx, s)
			for i := range items {
				items[i].Can = abilities(&items[i])
			}
			return items, err
		}
	}
	return list
}

// abilities lists what can be done with an item. The window only ever offers
// these, and the action runner refuses anything else.
func abilities(it *Item) []string {
	var can []string
	add := func(a ...string) {
		for _, x := range a {
			if !slices.Contains(can, x) {
				can = append(can, x)
			}
		}
	}
	t := catalog.Get(it.Tool)
	runs := t != nil && t.Run != nil
	switch it.Source {
	case "npm", "pnpm", "bun", "yarn", "volta":
		if runs && t.Run.Bin != "" {
			add("start")
		}
		if t != nil && t.Cmd != "" {
			add("terminal")
		}
		add("update", "uninstall", "reveal")
	case "uv", "pipx":
		if runs && t.Run.Bin != "" {
			add("start")
		}
		if t != nil && t.Cmd != "" {
			add("terminal")
		}
		add("update", "uninstall", "reveal")
	case "pip":
		add("update", "uninstall", "reveal")
	case "conda":
		add("reveal")
	case "windows":
		if it.Tool == "ollama" {
			add("start")
		} else if it.X["exe"] != "" && (it.Kind != catalog.Runtime) && (t == nil || t.Cmd == "") {
			add("launch")
		}
		if t != nil && t.Cmd != "" {
			add("terminal")
		}
		add("update", "uninstall")
		if it.Path != "" {
			add("reveal")
		}
	case "store":
		if it.X["aumid"] != "" {
			add("launch")
		}
		add("uninstall")
	case "ollama":
		if it.X["cloud"] == "" {
			add("run")
		}
		add("update", "delete", "reveal")
	case "lmstudio", "huggingface", "file":
		add("delete", "reveal")
	case "venv":
		add("terminal", "delete", "reveal")
	case "folder":
		if it.X["python"] != "" {
			add("start")
		}
		add("reveal")
	case "extension":
		add("uninstall", "reveal")
	case "mcp":
		add("config")
	case "standalone":
		if it.X["selfupdate"] != "" {
			add("update")
		}
		if t != nil && t.Cmd != "" {
			add("terminal")
		}
		add("reveal")
	case "cargo", "go", "scoop", "choco", "dotnet":
		if it.Source != "go" {
			add("uninstall")
		}
		add("update", "reveal")
	case "wsl":
		add("terminal", "stop", "reveal")
	case "python.org", "uv-python", "pyenv":
		add("terminal", "reveal")
		if it.X["uninstall"] != "" {
			add("uninstall")
		}
	case "container":
		add("start", "stop", "delete")
	case "image":
		add("delete")
	default:
		if it.Path != "" {
			add("reveal")
		}
	}
	if it.Tool == "python" && it.X["python"] != "" {
		add("terminal", "reveal")
	}
	if t != nil && len(t.Config) > 0 && it.Source != "extension" {
		add("config")
	}
	if it.Web != "" {
		add("web")
	}
	return can
}
