package scan

import (
	"context"
	"debug/buildinfo"
	"encoding/xml"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"ximium/internal/catalog"
	"ximium/internal/sys"
	"ximium/internal/ver"
)

// scanOther covers the package managers with small, simple records.
func scanOther(_ context.Context, s *sys.System) ([]Item, error) {
	var out []Item
	if !s.Unix() {
		out = append(out, scoop(s)...)
		out = append(out, choco(s)...)
	}
	out = append(out, cargo(s)...)
	out = append(out, gobin(s)...)
	out = append(out, dotnetTools(s)...)
	return out, nil
}

func scoopDir(s *sys.System) string {
	if d := s.Env("SCOOP"); d != "" {
		return d
	}
	return filepath.Join(s.Home, "scoop")
}

func scoop(s *sys.System) []Item {
	root := filepath.Join(scoopDir(s), "apps")
	return gather(subdirs(root), func(n string) []Item {
		if n == "scoop" {
			return nil
		}
		dir := filepath.Join(root, n, "current")
		var m struct {
			Version, Description, Homepage string
		}
		if !readJSON(filepath.Join(dir, "manifest.json"), &m) || m.Version == "" {
			return nil
		}
		it := Item{ID: "scoop:" + n, Kind: catalog.Package, Name: n, Version: m.Version, Blurb: oneLine(m.Description), Source: "scoop", Path: dir, When: modTime(dir), Web: webURL(m.Homepage)}
		it.x("pkg", n)
		return []Item{it}
	})
}

func choco(s *sys.System) []Item {
	root := s.Env("ChocolateyInstall")
	if root == "" {
		root = filepath.Join(s.ProgramData, "chocolatey")
	}
	root = filepath.Join(root, "lib")
	return gather(subdirs(root), func(n string) []Item {
		var spec struct {
			Meta struct {
				ID      string `xml:"id"`
				Version string `xml:"version"`
				Title   string `xml:"title"`
				Summary string `xml:"summary"`
				URL     string `xml:"projectUrl"`
			} `xml:"metadata"`
		}
		b := readSmall(filepath.Join(root, n, n+".nuspec"), 4<<20)
		if b == nil || xml.Unmarshal(b, &spec) != nil || spec.Meta.Version == "" {
			return nil
		}
		it := Item{ID: "choco:" + n, Kind: catalog.Package, Name: spec.Meta.Title, Version: spec.Meta.Version, Blurb: oneLine(spec.Meta.Summary), Source: "choco", Path: filepath.Join(root, n), When: modTime(filepath.Join(root, n)), Web: webURL(spec.Meta.URL)}
		if it.Name == "" {
			it.Name = n
		}
		it.x("pkg", n)
		return []Item{it}
	})
}

func cargo(s *sys.System) []Item {
	home := s.Env("CARGO_HOME")
	if home == "" {
		home = filepath.Join(s.Home, ".cargo")
	}
	var f struct {
		Installs map[string]struct {
			Bins []string `json:"bins"`
		} `json:"installs"`
	}
	if !readJSON(filepath.Join(home, ".crates2.json"), &f) {
		return nil
	}
	var out []Item
	for k, v := range f.Installs {
		p := strings.Fields(k)
		if len(p) < 2 {
			continue
		}
		it := Item{ID: "cargo:" + p[0], Kind: catalog.Package, Name: p[0], Version: p[1], Source: "cargo", Path: filepath.Join(home, "bin"), Web: "https://crates.io/crates/" + p[0]}
		it.fact("Commands", joinSome(append([]string(nil), v.Bins...), 4))
		for _, b := range v.Bins {
			it.When = max(it.When, modTime(filepath.Join(home, "bin", b)))
		}
		it.x("pkg", p[0])
		out = append(out, it)
	}
	return out
}

func gobin(s *sys.System) []Item {
	dir := s.Env("GOBIN")
	if dir == "" {
		gp := s.Env("GOPATH")
		if gp == "" {
			gp = filepath.Join(s.Home, "go")
		}
		sep := ";"
		if s.Unix() {
			sep = ":"
		}
		dir = filepath.Join(strings.Split(gp, sep)[0], "bin")
	}
	pattern := "*.exe"
	if s.Unix() {
		pattern = "*"
	}
	return gather(glob(dir, pattern), func(p string) []Item {
		bi, err := buildinfo.ReadFile(p)
		if err != nil || bi.Main.Path == "" {
			return nil
		}
		name := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
		it := Item{ID: "go:" + name, Kind: catalog.Package, Name: name, Version: strings.TrimPrefix(bi.Main.Version, "v"), Source: "go", Path: p, When: modTime(p), Web: "https://pkg.go.dev/" + bi.Main.Path}
		it.fact("Module", bi.Path)
		it.x("pkg", bi.Path)
		return []Item{it}
	})
}

func dotnetTools(s *sys.System) []Item {
	root := filepath.Join(s.Home, ".dotnet", "tools", ".store")
	var out []Item
	for _, n := range subdirs(root) {
		vs := subdirs(filepath.Join(root, n))
		if n == ".stage" || len(vs) == 0 {
			continue
		}
		sort.Slice(vs, func(i, j int) bool { return ver.Compare(vs[i], vs[j]) > 0 })
		it := Item{ID: "dotnet:" + n, Kind: catalog.Package, Name: n, Version: vs[0], Source: "dotnet", Path: filepath.Join(root, n), When: modTime(filepath.Join(root, n)), Web: "https://www.nuget.org/packages/" + n}
		it.x("pkg", n)
		out = append(out, it)
	}
	return out
}

// Editors that keep extensions the way VS Code does.
var editors = []struct{ dir, name, cmd string }{
	{".vscode", "VS Code", "code"}, {".vscode-insiders", "VS Code Insiders", "code-insiders"},
	{".cursor", "Cursor", "cursor"}, {".devin", "Devin Desktop", "devin-desktop"}, {".windsurf", "Windsurf", "windsurf"},
	{".antigravity", "Antigravity", "antigravity"}, {".antigravity-ide", "Antigravity IDE", "antigravity-ide"},
	{".trae", "Trae", "trae"}, {".kiro", "Kiro", "kiro"}, {".vscode-oss", "VSCodium", "codium"},
}

func scanExtensions(_ context.Context, s *sys.System) ([]Item, error) {
	var out []Item
	for _, ed := range editors {
		dir := filepath.Join(s.Home, ed.dir, "extensions")
		var list []struct {
			Identifier struct{ ID string } `json:"identifier"`
			Version    string              `json:"version"`
			Relative   string              `json:"relativeLocation"`
			Metadata   struct {
				Publisher string `json:"publisherDisplayName"`
				Installed int64  `json:"installedTimestamp"`
				Builtin   bool   `json:"isBuiltin"`
			} `json:"metadata"`
		}
		if !readJSON(filepath.Join(dir, "extensions.json"), &list) {
			continue
		}
		items := make([]Item, len(list))
		each(len(list), func(i int) {
			x := list[i]
			if x.Metadata.Builtin || x.Identifier.ID == "" {
				return
			}
			d := filepath.Join(dir, x.Relative)
			it := Item{ID: "ext:" + ed.dir + ":" + strings.ToLower(x.Identifier.ID), Kind: catalog.Package, Name: x.Identifier.ID, Version: x.Version, Source: "extension", Publisher: x.Metadata.Publisher, Path: d, When: x.Metadata.Installed / 1000}
			var p struct {
				DisplayName, Description string
				Repository               any
			}
			if readJSON(filepath.Join(d, "package.json"), &p) {
				if p.DisplayName != "" && !strings.HasPrefix(p.DisplayName, "%") {
					it.Name = p.DisplayName
				}
				if !strings.HasPrefix(p.Description, "%") {
					it.Blurb = oneLine(p.Description)
				}
			}
			it.Web = "https://marketplace.visualstudio.com/items?itemName=" + x.Identifier.ID
			if t := catalog.Ext(x.Identifier.ID); t != nil {
				it.Tool, it.Brand, it.Kind = t.ID, t.Brand, catalog.Agent
			} else if aiExtension(x.Identifier.ID, it.Name) {
				it.Kind = catalog.Agent
			}
			it.fact("Editor", ed.name)
			it.Tags = x.Identifier.ID + " " + ed.name
			it.x("ext", x.Identifier.ID)
			it.x("editor", ed.cmd)
			items[i] = it
		})
		out = append(out, items...)
	}
	return out, nil
}

var aiExt = map[string]bool{
	"continue.continue": true, "rooveterinaryinc.roo-cline": true, "augment.vscode-augment": true, "codeium.codeium": true,
	"tabnine.tabnine-vscode": true, "supermaven.supermaven": true, "amazonwebservices.amazon-q-vscode": true, "qodo.qodo-gen": true,
	"google.gemini-cli-vscode-ide-companion": true, "ms-windows-ai-studio.windows-ai-studio": true, "zencoderai.zencoder": true,
	"bito.bito": true, "blackboxapp.blackbox": true, "sourcegraph.cody-ai": true, "visualstudioexptteam.vscodeintellicode": true,
}

func aiExtension(id, name string) bool {
	if aiExt[strings.ToLower(id)] {
		return true
	}
	for _, w := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return r == ' ' || r == '-' || r == ':' || r == '(' || r == ')' }) {
		switch w {
		case "ai", "copilot", "agent", "gpt", "chatgpt", "claude", "gemini", "ollama", "llm":
			return true
		}
	}
	return false
}

func scanWSL(_ context.Context, s *sys.System) ([]Item, error) {
	const key = `Software\Microsoft\Windows\CurrentVersion\Lxss`
	var out []Item
	for _, k := range s.Reg.Keys("HKCU", key, sys.View64) {
		v := s.Reg.Values("HKCU", key+`\`+k, sys.View64)
		n := sys.Str(v, "DistributionName")
		if n == "" {
			continue
		}
		base := strings.TrimPrefix(sys.Str(v, "BasePath"), `\\?\`)
		it := Item{ID: "wsl:" + n, Kind: catalog.Runtime, Name: n, Source: "wsl", Path: base, Brand: "linux", Blurb: "Linux on Windows (WSL)", Tags: "linux wsl"}
		if strings.Contains(strings.ToLower(n), "ubuntu") {
			it.Brand = "ubuntu"
		}
		if strings.HasPrefix(n, "docker-desktop") {
			it.Brand, it.Dep, it.Blurb = "docker", true, "Used by Docker Desktop"
		}
		if ver := sys.Num(v, "Version"); ver > 0 {
			it.fact("WSL version", strconv.Itoa(int(ver)))
		}
		for _, f := range []string{sys.Str(v, "VhdFileName"), "ext4.vhdx"} {
			if f != "" && it.Size == 0 {
				it.Size = fileSize(filepath.Join(base, f))
			}
		}
		it.x("distro", n)
		out = append(out, it)
	}
	return out, nil
}
