package scan

import (
	"context"
	"path/filepath"
	"slices"

	"ximium/internal/catalog"
	"ximium/internal/sys"
)

// programs lists the sources that only one kind of system has.
func programs(s *sys.System) []*Source {
	brew := &Source{ID: "brew", Label: "Homebrew", Scan: scanBrew, Watch: func(s *sys.System) []string {
		if p := BrewPrefix(s); p != "" {
			return []string{filepath.Join(p, "Cellar"), filepath.Join(p, "Caskroom"), filepath.Join(p, "opt")}
		}
		return nil
	}}
	switch s.OS {
	case "linux":
		return []*Source{
			{ID: "programs", Label: "Programs", Scan: scanLinuxPrograms, Watch: func(s *sys.System) []string {
				return []string{s.At("/var/lib/dpkg"), s.At("/var/lib/pacman/local"), s.At("/usr/lib/sysimage/rpm"), s.At("/var/lib/rpm"), s.At("/usr/share/applications"), filepath.Join(s.Local, "applications")}
			}},
			{ID: "flatpak", Label: "Flatpak", Scan: scanFlatpak, Watch: func(s *sys.System) []string {
				var out []string
				for _, r := range flatpakRoots(s) {
					out = append(out, filepath.Join(r, "app"), filepath.Join(r, "exports/share/applications"))
				}
				return out
			}},
			{ID: "snap", Label: "Snaps", Scan: scanSnap, Watch: func(s *sys.System) []string { return []string{snapRoot(s)} }},
			{ID: "appimages", Label: "AppImages", Scan: scanAppImages, Watch: imageDirs},
			brew,
		}
	case "darwin":
		return []*Source{{ID: "programs", Label: "Apps", Scan: scanMacApps, Watch: appDirs}, brew}
	}
	return []*Source{
		{ID: "programs", Label: "Windows programs", Scan: scanPrograms},
		{ID: "store", Label: "Store apps", Scan: scanStore},
		{ID: "wsl", Label: "Linux on Windows", Scan: scanWSL},
	}
}

// All returns every source for a system.
func All(s *sys.System) []*Source {
	other := "Cargo, Go, Scoop, Chocolatey"
	if s.Unix() {
		other = "Cargo, Go, .NET"
	}
	list := append(programs(s), []*Source{
		{ID: "npm", Label: "npm and friends", Scan: scanNpm, Watch: watchNpm},
		{ID: "python", Label: "Python", Scan: scanPython, Watch: func(s *sys.System) []string {
			var out []string
			for _, e := range pythonEnvs(s) {
				if e.sites == nil {
					out = append(out, filepath.Join(e.dir, "Lib", "site-packages"))
				}
				out = append(out, e.sites...)
			}
			return out
		}},
		{ID: "pytools", Label: "uv and pipx tools", Scan: scanPyTools, Watch: func(s *sys.System) []string { return append(pipxDirs(s), UVTools(s)) }},
		{ID: "ollama", Label: "Ollama models", Scan: scanOllama, Tree: true, Watch: func(s *sys.System) []string {
			return []string{filepath.Join(OllamaModels(s), "manifests")}
		}},
		{ID: "lmstudio", Label: "LM Studio models", Scan: scanLMStudio, Tree: true, Watch: LMStudioModels},
		{ID: "hf", Label: "Hugging Face cache", Scan: scanHF, Watch: func(s *sys.System) []string { return []string{HFCache(s)} }},
		{ID: "commands", Label: "Standalone tools", Scan: scanCommands, Watch: func(s *sys.System) []string {
			if s.Unix() {
				return []string{s.Bin(), s.Opt(), s.At("/usr/local/bin")}
			}
			return []string{s.Bin()}
		}},
		{ID: "extensions", Label: "Editor extensions", Scan: scanExtensions, Watch: func(s *sys.System) []string {
			var out []string
			for _, e := range editors {
				out = append(out, filepath.Join(s.Home, e.dir, "extensions"))
			}
			return out
		}},
		{ID: "mcp", Label: "MCP servers", Scan: scanMCP},
		{ID: "runtimes", Label: "Runtimes", Scan: scanRuntimes},
		{ID: "other", Label: other, Scan: scanOther, Watch: func(s *sys.System) []string {
			return []string{filepath.Join(scoopDir(s), "apps"), filepath.Join(s.Home, "go", "bin"), filepath.Join(s.Home, ".cargo")}
		}},
		{ID: "docker", Label: "Docker", Scan: scanDocker},
		{ID: "files", Label: "Files on your drives", Scan: scanFiles, Slow: true},
	}...)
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
		if it.X["pinned"] == "" {
			add("update")
		}
		add("uninstall", "reveal")
	case "uv", "pipx":
		if runs && t.Run.Bin != "" {
			add("start")
		}
		if t != nil && t.Cmd != "" {
			add("terminal")
		}
		add("update", "uninstall", "reveal")
	case "pip":
		if it.X["scripts"] != "" {
			if runs && t.Run.Bin != "" {
				add("start")
			}
			if t.Cmd != "" {
				add("terminal")
			}
		}
		if it.X["pinned"] == "" {
			add("update")
		}
		add("uninstall", "reveal")
	case "conda":
		add("reveal")
	case "apt", "rpm", "pacman", "flatpak", "snap", "appimage", "app", "appstore", "cask", "brew", "ximium":
		unixAbilities(it, t, add)
	case "windows":
		if it.Tool == "ollama" {
			add("start")
		} else if it.X["exe"] != "" && (it.Kind != catalog.Runtime) && (t == nil || t.Cmd == "") {
			add("launch")
		}
		if t != nil && t.Cmd != "" {
			add("terminal")
		}
		add("update")
		if it.X["settings"] != "" {
			add("settings")
		} else {
			add("uninstall")
		}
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
		add("update", "delete")
		if it.Path != "" {
			add("reveal")
		}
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
		if it.X["unit"] != "" || it.Tool == "ollama" && it.X["probe"] != "" && t.Run != nil && it.X["exe"] != "" {
			add("start")
		}
		if it.X["selfupdate"] != "" || it.X["script"] != "" {
			add("update")
		}
		if t != nil && t.Cmd != "" {
			add("terminal")
		}
		if it.X["own"] != "" {
			add("uninstall")
		}
		add("reveal")
	case "cargo":
		add("uninstall", "reveal")
	case "scoop", "dotnet":
		add("update", "uninstall", "reveal")
	case "wsl":
		add("terminal", "stop", "reveal")
	case "python.org", "uv-python", "pyenv":
		add("terminal", "reveal")
		if it.X["uninstall"] != "" || it.Source == "uv-python" {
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

// unixAbilities is what can be done with programs on Linux and Mac.
func unixAbilities(it *Item, t *catalog.Tool, add func(...string)) {
	if it.X["runtime"] != "" {
		add("uninstall", "reveal")
		return
	}
	service := it.X["unit"] != "" || t != nil && t.Run != nil && !t.Run.App && (it.X["service"] != "" || len(t.Run.Args) > 0 && t.Run.Bin == "")
	if service && it.X["exe"] != "" {
		add("start")
	} else if it.X["exec"] != "" || it.X["app"] != "" {
		add("launch")
	}
	if t != nil && t.Cmd != "" && it.X["app"] == "" && it.Source != "flatpak" {
		add("terminal")
	}
	switch it.Source {
	case "app", "appstore", "appimage":
		if it.Source == "app" && it.X["app"] != "" && t != nil {
			if _, ok := t.Download("darwin"); ok {
				add("update")
			}
		}
		if it.X["app"] != "" || it.Source == "appimage" {
			add("uninstall")
		}
	case "pacman": // Arch wants everything updated together
		add("uninstall")
	default:
		add("update")
		if it.X["core"] == "" {
			add("uninstall")
		}
	}
	if it.Path != "" {
		add("reveal")
	}
}
