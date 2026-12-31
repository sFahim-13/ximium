package scan

import (
	"bufio"
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"ximium/internal/catalog"
	"ximium/internal/sys"
	"ximium/internal/ver"
)

// scanCommands finds catalogue tools that were installed by a script or by
// hand: a program on PATH that none of the package managers account for.
func scanCommands(_ context.Context, s *sys.System) ([]Item, error) {
	if s.Unix() {
		return unixCommands(s), nil
	}
	owned := ownedDirs(s)
	shims := map[string]bool{}
	for _, d := range uvShims(s) {
		shims[strings.ToLower(d)] = true
	}
	progs := map[string]bool{}
	for _, e := range uninstallEntries(s) {
		if t := catalog.Prog(e.name); t != nil {
			progs[t.ID] = true
		}
	}
	var tools []*catalog.Tool
	for _, t := range catalog.Tools {
		if t.Cmd != "" && t.Kind != catalog.Runtime && !progs[t.ID] {
			tools = append(tools, t)
		}
	}
	return gather(tools, func(t *catalog.Tool) []Item {
		cmd := strings.Fields(t.Cmd)[0]
		p := s.Which(cmd)
		if p == "" && t.ID == "claude-code" {
			if q := filepath.Join(s.Home, ".local", "bin", "claude.exe"); sys.Exists(q) {
				p = q
			}
		}
		if p == "" || !strings.EqualFold(filepath.Ext(p), ".exe") || shims[strings.ToLower(p)] {
			return nil
		}
		for _, d := range owned {
			if sys.Under(p, d) {
				return nil
			}
		}
		if s.Windows && sys.Under(p, s.SystemRoot) || sys.IsStoreStub(p) {
			return nil
		}
		it := Item{ID: "cmd:" + t.ID, Name: t.Name, Source: "standalone", Path: p, When: modTime(p), Size: fileSize(p)}
		it.use(t)
		if PyLauncher(p) { // in an environment of its own that is on PATH
			it.Version, it.Size = packageVersion(s, p, t.Pip), 0
		} else {
			it.Version = FileVersion(p)
			it.x("probe", "--version")
		}
		if t.ID == "claude-code" {
			it.Version = first(claudeVersion(s), it.Version)
			it.x("selfupdate", "update")
			it.x("own", claudeOwn(s, p))
		}
		it.x("exe", p)
		return []Item{it}
	}), nil
}

// claudeVersion is the newest version Claude Code has fetched for itself.
func claudeVersion(s *sys.System) string {
	ents, _ := os.ReadDir(filepath.Join(s.Home, ".local", "share", "claude", "versions"))
	best := ""
	for _, e := range ents {
		if v := e.Name(); v != "" && v[0] >= '0' && v[0] <= '9' && (best == "" || ver.Compare(v, best) > 0) {
			best = v
		}
	}
	return best
}

// claudeOwn is the folder where Claude Code keeps its versions, if its own
// installer has put this copy in place.
func claudeOwn(s *sys.System, exe string) string {
	dir := filepath.Join(s.Home, ".local", "share", "claude")
	if !sys.SamePath(filepath.Dir(exe), filepath.Join(s.Home, ".local", "bin")) || !sys.IsDir(filepath.Join(dir, "versions")) {
		return ""
	}
	if real := sys.Real(exe); s.Unix() && !sys.Under(real, sys.Real(dir)) {
		return ""
	}
	return dir
}

// ownedDirs are places whose programs other sources already list.
func ownedDirs(s *sys.System) []string {
	choco := s.Env("ChocolateyInstall")
	if choco == "" {
		choco = filepath.Join(s.ProgramData, "chocolatey")
	}
	out := []string{
		NpmPrefix(s), filepath.Join(s.Roaming, "npm"), scoopDir(s), choco,
		filepath.Join(s.Local, "Microsoft", "WinGet"), filepath.Join(s.ProgramFiles, "WinGet"),
		filepath.Join(s.Home, ".cargo", "bin"), filepath.Join(s.Local, "Volta"), filepath.Join(s.Home, ".bun", "install"),
		UVTools(s), filepath.Join(s.Home, "go", "bin"),
	}
	return append(append(out, pipxDirs(s)...), pyScripts(s)...)
}

// uvShims lists the launchers uv and pipx put in ~/.local/bin.
func uvShims(s *sys.System) []string {
	var out []string
	bin := filepath.Join(s.Home, ".local", "bin")
	for _, m := range glob(UVTools(s), "*", "uv-receipt.toml") {
		for _, line := range strings.Split(string(readSmall(m, 1<<20)), "\n") {
			// entrypoints = [ { name = "x", install-path = "C:/..." }, ... ]
			for {
				i := strings.Index(line, "install-path")
				if i < 0 {
					break
				}
				line = line[i+len("install-path"):]
				q := strings.IndexAny(line, `"'`)
				if q < 0 {
					break
				}
				end := strings.IndexByte(line[q+1:], line[q])
				if end < 0 {
					break
				}
				v := line[q+1 : q+1+end]
				if line[q] == '"' {
					v = strings.ReplaceAll(v, `\\`, `\`)
				}
				out = append(out, filepath.Clean(filepath.FromSlash(v)))
				line = line[q+1+end:]
			}
		}
	}
	for _, pd := range pipxDirs(s) {
		for _, m := range glob(pd, "*", "pipx_metadata.json") {
			var f struct {
				Main struct {
					Apps []string `json:"apps"`
				} `json:"main_package"`
			}
			if readJSON(m, &f) {
				for _, a := range f.Main.Apps {
					out = append(out, filepath.Join(bin, a))
				}
			}
		}
	}
	return out
}

// Where each client keeps its list of MCP servers.
func mcpFiles(s *sys.System) []struct{ client, path, key string } {
	h, r := s.Home, s.Roaming
	out := []struct{ client, path, key string }{
		{"Claude", filepath.Join(r, "Claude", "claude_desktop_config.json"), "mcpServers"},
		{"Claude Code", filepath.Join(h, ".claude.json"), "mcpServers"},
		{"Cursor", filepath.Join(h, ".cursor", "mcp.json"), "mcpServers"},
		{"Devin Desktop", filepath.Join(h, ".codeium", "windsurf", "mcp_config.json"), "mcpServers"},
		{"VS Code", filepath.Join(r, "Code", "User", "mcp.json"), "servers"},
		{"Gemini CLI", filepath.Join(h, ".gemini", "settings.json"), "mcpServers"},
		{"Antigravity", filepath.Join(h, ".gemini", "antigravity", "mcp_config.json"), "mcpServers"},
		{"LM Studio", filepath.Join(h, ".lmstudio", "mcp.json"), "mcpServers"},
		{"Kiro", filepath.Join(h, ".kiro", "settings", "mcp.json"), "mcpServers"},
		{"Codex", filepath.Join(h, ".codex", "config.toml"), "mcp_servers"},
	}
	for _, p := range glob(s.Local, "Packages", "Claude_*", "LocalCache", "Roaming", "Claude", "claude_desktop_config.json") {
		out = append(out, struct{ client, path, key string }{"Claude", p, "mcpServers"})
	}
	return out
}

type mcpServer struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
	URL     string   `json:"url"`
	HTTPURL string   `json:"httpUrl"`
	Off     bool     `json:"disabled"`
}

func scanMCP(_ context.Context, s *sys.System) ([]Item, error) {
	type found struct {
		srv     mcpServer
		clients []string
		files   []string
	}
	all := map[string]*found{}
	add := func(client, file, name string, v mcpServer) {
		if v.URL == "" {
			v.URL = v.HTTPURL
		}
		if name == "" || v.Command == "" && v.URL == "" {
			return
		}
		f := all[name]
		if f == nil {
			f = &found{srv: v}
			all[name] = f
		}
		for _, c := range f.clients {
			if c == client {
				return
			}
		}
		f.clients = append(f.clients, client)
		f.files = append(f.files, file)
	}
	for _, m := range mcpFiles(s) {
		if strings.HasSuffix(m.path, ".toml") {
			for n, v := range tomlServers(m.path, m.key) {
				add(m.client, m.path, n, v)
			}
			continue
		}
		var doc map[string]json.RawMessage
		b := readSmall(m.path, 64<<20)
		if b == nil || json.Unmarshal(stripJSONC(b), &doc) != nil {
			continue
		}
		read := func(raw json.RawMessage) {
			var list map[string]json.RawMessage
			if json.Unmarshal(raw, &list) != nil {
				return
			}
			for n, r := range list {
				var v mcpServer
				if json.Unmarshal(r, &v) == nil {
					add(m.client, m.path, n, v)
				}
			}
		}
		read(doc[m.key])
		if m.client == "Claude Code" { // and one list per project folder
			var projects map[string]struct {
				Servers json.RawMessage `json:"mcpServers"`
			}
			if json.Unmarshal(doc["projects"], &projects) == nil {
				for _, p := range projects {
					read(p.Servers)
				}
			}
		}
	}
	var out []Item
	for n, f := range all {
		sort.Strings(f.clients)
		it := Item{ID: "mcp:" + n, Kind: catalog.Agent, Name: n, Source: "mcp", Brand: "mcp", Path: f.files[0], Tags: "mcp server " + strings.Join(f.clients, " ")}
		it.Blurb = "MCP server used by " + strings.Join(f.clients, ", ")
		it.fact("Used by", strings.Join(f.clients, ", "))
		it.fact("Runs", describeServer(f.srv))
		if f.srv.Off {
			it.fact("State", "Turned off in its settings")
		}
		it.x("config", f.files[0])
		out = append(out, it)
	}
	return out, nil
}

// describeServer says what a server is without repeating arguments, which
// often hold keys.
func describeServer(v mcpServer) string {
	if v.URL != "" {
		u, err := url.Parse(v.URL)
		if err != nil || u.Host == "" {
			return "a web address"
		}
		return u.Scheme + "://" + u.Host
	}
	cmd := path.Base(filepath.ToSlash(strings.ReplaceAll(v.Command, `\`, "/")))
	runner := strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(cmd), ".exe"), ".cmd")
	switch runner {
	case "npx", "uvx", "bunx", "pnpx", "cmd", "npm", "uv", "node", "python", "docker":
		for _, a := range v.Args {
			if looksLikePackage(a) {
				return cmd + " " + a
			}
		}
	}
	return cmd
}

func looksLikePackage(a string) bool {
	if a == "" || len(a) > 80 || a[0] == '-' || a[0] == '/' || strings.ContainsAny(a, `=\: `) {
		return false
	}
	switch strings.ToLower(a) {
	case "run", "npx", "uvx", "exec", "dlx", "tool", "mcp":
		return false
	}
	if a[0] != '@' && strings.Contains(a, "/") {
		return false
	}
	// Long unbroken strings are more likely to be a token than a name.
	run := 0
	for _, r := range a {
		if r == '-' || r == '/' || r == '@' || r == '.' || r == '_' {
			run = 0
			continue
		}
		if run++; run > 20 {
			return false
		}
	}
	return true
}

// tomlServers reads [mcp_servers.name] tables, which is as much TOML as
// Codex's settings need.
func tomlServers(file, table string) map[string]mcpServer {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	out := map[string]mcpServer{}
	name := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			name = ""
			t := strings.Trim(line, "[] ")
			if rest, ok := strings.CutPrefix(t, table+"."); ok {
				if strings.HasPrefix(rest, `"`) {
					if i := strings.IndexByte(rest[1:], '"'); i >= 0 && i+2 == len(rest) {
						name = rest[1 : 1+i]
					}
				} else if !strings.Contains(rest, ".") {
					name = rest
				}
			}
			continue
		}
		if name == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		s := out[name]
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "command":
			s.Command = tomlString(v)
		case "url":
			s.URL = tomlString(v)
		case "enabled":
			s.Off = v == "false"
		case "args":
			var a []string
			if json.Unmarshal([]byte(strings.ReplaceAll(v, "'", `"`)), &a) == nil {
				s.Args = a
			}
		}
		out[name] = s
	}
	return out
}

func tomlString(v string) string {
	if strings.HasPrefix(v, "'") {
		if i := strings.IndexByte(v[1:], '\''); i >= 0 {
			return v[1 : 1+i]
		}
	}
	if strings.HasPrefix(v, `"`) {
		for i := 1; i < len(v); i++ {
			if v[i] == '\\' {
				i++
			} else if v[i] == '"' {
				var s string
				if json.Unmarshal([]byte(v[:i+1]), &s) == nil {
					return s
				}
				return ""
			}
		}
	}
	return ""
}

// stripJSONC removes comments and trailing commas, which editors allow in
// their settings files.
func stripJSONC(b []byte) []byte {
	b = []byte(strings.TrimPrefix(string(b), "\ufeff"))
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		c := b[i]
		if c == '"' {
			j := i + 1
			for j < len(b) && b[j] != '"' {
				if b[j] == '\\' {
					j++
				}
				j++
			}
			out = append(out, b[i:min(j+1, len(b))]...)
			i = j
			continue
		}
		if c == '/' && i+1 < len(b) && b[i+1] == '/' {
			for i < len(b) && b[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(b) && b[i+1] == '*' {
			i += 2
			for i+1 < len(b) && !(b[i] == '*' && b[i+1] == '/') {
				i++
			}
			i++
			continue
		}
		if c == '}' || c == ']' {
			k := len(out) - 1
			for k >= 0 && (out[k] == ' ' || out[k] == '\n' || out[k] == '\r' || out[k] == '\t') {
				k--
			}
			if k >= 0 && out[k] == ',' {
				out = append(out[:k], out[k+1:]...)
			}
		}
		out = append(out, c)
	}
	return out
}
