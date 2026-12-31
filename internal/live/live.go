// Package live works out which of the installed tools are running, from the
// list of running programs and open ports.
package live

import (
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"ximium/internal/catalog"
	"ximium/internal/proc"
	"ximium/internal/scan"
	"ximium/internal/sys"
)

// State describes one running thing.
type State struct {
	State  string   `json:"state"` // running, starting, stopping
	Ports  []int    `json:"ports,omitempty"`
	Open   bool     `json:"open,omitempty"` // other computers can reach it
	URL    string   `json:"url,omitempty"`
	PID    int      `json:"pid,omitempty"`
	Count  int      `json:"count,omitempty"` // separate copies running
	CPU    float64  `json:"cpu"`             // percent of the whole processor
	Mem    uint64   `json:"mem"`
	Since  int64    `json:"since,omitempty"`
	Mine   bool     `json:"mine,omitempty"` // started by Ximium
	Held   bool     `json:"held,omitempty"` // started without access to the GPU
	Loaded []Loaded `json:"loaded,omitempty"`

	Procs []proc.Proc `json:"-"`
}

// Loaded is a model Ollama has in memory.
type Loaded struct {
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	VRAM  int64  `json:"vram"`
	Until int64  `json:"until,omitempty"`
}

// Other is a running server that belongs to no installed item, such as a
// development server started from a project folder.
type Other struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Tool  string `json:"tool,omitempty"`
	Brand string `json:"brand,omitempty"`
	Path  string `json:"path,omitempty"`
	State
}

// Meter turns processor time into percentages between two looks.
type Meter struct {
	at   time.Time
	used map[[2]int64]int64
}

// Read returns the share of the whole processor each program used since the
// last call.
func (m *Meter) Read(ps []proc.Proc) map[int]float64 {
	now := time.Now()
	gone := now.Sub(m.at).Microseconds()
	next := make(map[[2]int64]int64, len(ps))
	out := make(map[int]float64, len(ps))
	for _, p := range ps {
		k := [2]int64{int64(p.PID), p.Start}
		next[k] = p.CPU
		if was, ok := m.used[k]; ok && gone > 0 && p.CPU > was {
			out[p.PID] = min(100, float64(p.CPU-was)/float64(gone)/float64(runtime.NumCPU())*100)
		}
	}
	m.at, m.used = now, next
	return out
}

func lower(p string) string { return strings.ToLower(strings.ReplaceAll(p, `\`, "/")) }

func base(p string) string {
	p = lower(p)
	return p[strings.LastIndexByte(p, '/')+1:]
}

// Programs that run scripts of JavaScript.
var scripted = map[string]bool{"node": true, "bun": true, "deno": true}

// python is what a copy of Python goes by. On a Mac the program that runs is
// another file than the one that was started.
func python(p string) string {
	p = lower(sys.Real(p))
	if at := strings.Index(p, "/python.framework/versions/"); at >= 0 {
		rest := p[at+len("/python.framework/versions/"):]
		v, _, _ := strings.Cut(rest, "/")
		return p[:at] + "/python.framework/versions/" + v
	}
	return p
}

type owner struct {
	dir  string // lower case, forward slashes, ends in /
	item int
}

// Match assigns running programs to items. The result is keyed by item ID.
// set holds the ports of tools that are set to another one than usual, own the
// programs that Ximium started itself and what for.
func Match(items []scan.Item, ps []proc.Proc, ls []proc.Listener, cpu map[int]float64, sysRoot string, set map[string]int, own map[int]string) (map[string]*State, []Other) {
	var dirs []owner
	exes := map[string]int{}
	pyTools := map[string]int{} // interpreter + NUL + command -> item
	titles := map[string]int{}  // command -> item, for programs that change what they are called
	exe := func(p string, i int) {
		exes[lower(p)] = i
		if real := sys.Real(p); real != p {
			exes[lower(real)] = i
		}
	}
	for i := range items {
		it := &items[i]
		t := catalog.Get(it.Tool)
		if t == nil || it.Kind != catalog.Service && it.Kind != catalog.Agent || it.Source == "container" || it.Source == "extension" {
			continue
		}
		dir := it.Path
		switch it.Source {
		case "standalone":
			exe(it.X["exe"], i)
			continue
		case "npm", "pnpm", "bun", "yarn", "volta":
			if n := t.Bin(); n != "" {
				titles[n] = i
			}
		case "pip":
			for _, n := range []string{it.X["pkg"], t.Bin()} {
				if n != "" {
					pyTools[python(it.X["python"])+"\x00"+catalog.NormPip(n)] = i
				}
			}
			continue
		case "folder":
			if it.X["python"] != "" {
				pyTools[python(it.X["python"])+"\x00main"] = i
			}
			dir = "" // its Python may live next to it, or be shared
		}
		if dir != "" && len(dir) > 3 {
			dirs = append(dirs, owner{strings.TrimSuffix(lower(dir), "/") + "/", i})
		}
		if e := it.X["exe"]; e != "" {
			exe(e, i)
		}
	}
	// The most specific folder wins.
	sort.SliceStable(dirs, func(a, b int) bool { return len(dirs[a].dir) > len(dirs[b].dir) })
	under := func(p string) int {
		p = lower(p)
		for _, d := range dirs {
			if strings.HasPrefix(p, d.dir) {
				return d.item
			}
		}
		return -1
	}

	mine := make(map[int]int, 64) // PID -> item
	byPID := make(map[int]int, len(ps))
	for i := range ps {
		byPID[ps[i].PID] = i
	}
	for i := range ps {
		p := &ps[i]
		if p.Exe == "" {
			continue
		}
		if k, ok := exes[lower(p.Exe)]; ok {
			mine[p.PID] = k
			continue
		}
		if k := under(p.Exe); k >= 0 {
			mine[p.PID] = k
			continue
		}
		switch b := base(p.Exe); {
		case scripted[strings.TrimSuffix(b, ".exe")]:
			for _, a := range p.Args[min(1, len(p.Args)):] {
				if strings.HasPrefix(a, "/") && !strings.Contains(a, "node_modules/") {
					a = sys.Real(a) // ~/.local/bin/n8n is a link to the script
				}
				if strings.Contains(lower(a), "node_modules/") {
					if k := under(a); k >= 0 {
						mine[p.PID] = k
					}
					break
				}
			}
			if len(p.Args) == 1 { // "node-red" or "n8n start" is all that is left of its command line
				name, _, _ := strings.Cut(strings.TrimSpace(p.Args[0]), " ")
				k, ok := titles[name]
				if m := reRole.FindStringSubmatch(name); !ok && m != nil {
					k, ok = titles[m[1]]
				}
				if ok {
					mine[p.PID] = k
				}
			}
		case strings.HasPrefix(b, "python"):
			// On Linux and Mac an environment only has a link to its Python.
			if len(p.Args) > 0 && strings.HasPrefix(p.Args[0], "/") {
				if k := under(p.Args[0]); k >= 0 {
					mine[p.PID] = k
					continue
				}
			}
			if n := pyCommand(p.Args); n != "" {
				if k, ok := pyTools[python(p.Exe)+"\x00"+catalog.NormPip(n)]; ok {
					mine[p.PID] = k
				} else if k := under(p.Args[1]); k >= 0 {
					mine[p.PID] = k
				}
			}
		}
	}
	for pid, id := range own {
		if _, ok := mine[pid]; !ok && byPID[pid] < len(ps) && ps[byPID[pid]].PID == pid {
			if k := slices.IndexFunc(items, func(it scan.Item) bool { return it.ID == id }); k >= 0 {
				mine[pid] = k
			}
		}
	}
	// What a service starts is part of it. What an editor or an agent starts
	// may be anything, so that only counts when it is recognised by itself.
	var parent func(pid, depth int) int
	parent = func(pid, depth int) int {
		if k, ok := mine[pid]; ok {
			return k
		}
		i, ok := byPID[pid]
		if !ok || depth > 12 {
			return -1
		}
		p := &ps[i]
		j, ok := byPID[p.PPID]
		if !ok || ps[j].Start > p.Start {
			return -1
		}
		k := parent(p.PPID, depth+1)
		if k >= 0 {
			if t := catalog.Get(items[k].Tool); items[k].Kind != catalog.Service || t.Run != nil && t.Run.App {
				return -1
			}
		}
		return k
	}
	for i := range ps {
		if _, ok := mine[ps[i].PID]; !ok {
			if k := parent(ps[i].PID, 0); k >= 0 {
				mine[ps[i].PID] = k
			}
		}
	}

	out := map[string]*State{}
	ports := map[int][]proc.Listener{}
	for _, l := range ls {
		ports[l.PID] = append(ports[l.PID], l)
	}
	for i := range ps {
		p := ps[i]
		k, ok := mine[p.PID]
		if !ok {
			continue
		}
		st := out[items[k].ID]
		if st == nil {
			st = &State{State: "running"}
			out[items[k].ID] = st
		}
		add(st, p, cpu[p.PID], ports[p.PID])
		if q, ok := mine[p.PPID]; (!ok || q != k) && base(p.Exe) != "conhost.exe" {
			st.Count++
		}
	}
	for id, st := range out {
		for i := range items {
			if items[i].ID == id {
				st.finish(catalog.Get(items[i].Tool), set[items[i].Tool])
			}
		}
	}

	var others []Other
	for i := range ps {
		p := ps[i]
		if _, ok := mine[p.PID]; ok || len(ports[p.PID]) == 0 {
			continue
		}
		if o, ok := describe(p, sysRoot); ok {
			o.State.State = "running"
			add(&o.State, p, cpu[p.PID], ports[p.PID])
			o.State.finish(catalog.Get(o.Tool), set[o.Tool])
			o.Count = 0
			others = append(others, o)
		}
	}
	sort.Slice(others, func(a, b int) bool { return others[a].Ports[0] < others[b].Ports[0] })
	return out, others
}

func add(st *State, p proc.Proc, cpu float64, ls []proc.Listener) {
	st.CPU += cpu
	st.Mem += p.Mem
	st.Procs = append(st.Procs, p)
	if st.Since == 0 || p.Start < st.Since {
		st.Since, st.PID = p.Start, p.PID
	}
	for _, l := range ls {
		st.Ports = append(st.Ports, l.Port)
		st.Open = st.Open || l.Open
	}
}

func (st *State) finish(t *catalog.Tool, set int) {
	st.Ports = proc.SortPorts(st.Ports)
	st.CPU = float64(int(st.CPU*10+0.5)) / 10
	if port := st.Main(t, set); port > 0 && (t == nil || t.Run != nil && !t.Run.NoUI && !t.Run.App || t.ID == "comfyui") {
		st.URL = "http://localhost:" + strconv.Itoa(port)
		if t != nil && t.Run != nil {
			st.URL += t.Run.Path
		}
	}
}

// Main picks the port people would open. set is the port the tool is set to,
// or 0 for its usual one.
func (st *State) Main(t *catalog.Tool, set int) int {
	if len(st.Ports) == 0 {
		return 0
	}
	if t != nil && t.Run != nil {
		if set == 0 {
			set = t.Run.Port
		}
		for _, p := range st.Ports {
			if p == set {
				return p
			}
		}
		if t.Run.App {
			return 0 // some private port
		}
	}
	return st.Ports[0]
}

// pyCommand returns the module or script a Python command line runs.
func pyCommand(args []string) string {
	for i := 1; i < len(args); i++ {
		a := args[i]
		if a == "-m" {
			if i+1 < len(args) {
				return args[i+1]
			}
			return ""
		}
		if a == "-c" {
			return ""
		}
		if strings.HasPrefix(a, "-") {
			if a == "-X" || a == "-W" {
				i++
			}
			continue
		}
		b := base(a)
		for _, s := range []string{"-script.py", ".exe", ".pyw", ".py"} {
			b = strings.TrimSuffix(b, s)
		}
		return b
	}
	return ""
}

// Programs that usually mean "somebody is running a server".
var servers = map[string][2]string{
	"node": {"Node.js", "nodedotjs"}, "bun": {"Bun", "bun"}, "deno": {"Deno", "deno"}, "python": {"Python", "python"}, "pythonw": {"Python", "python"},
	"java": {"Java", "openjdk"}, "dotnet": {".NET", "dotnet"}, "ruby": {"Ruby", ""}, "php": {"PHP", ""}, "go": {"Go", "go"},
	"postgres": {"PostgreSQL", "postgresql"}, "redis-server": {"Redis", "redis"}, "mysqld": {"MySQL", ""}, "mongod": {"MongoDB", ""},
	"nginx": {"nginx", ""}, "caddy": {"Caddy", ""}, "cloudflared": {"Cloudflare Tunnel", ""}, "ngrok": {"ngrok", ""}, "qdrant": {"Qdrant", "qdrant"},
	"llama-server": {"llama.cpp server", ""}, "koboldcpp": {"KoboldCpp", ""}, "uv": {"uv", "uv"}, "uvicorn": {"uvicorn", "python"},
	"com.docker.backend": {"Docker", "docker"}, "dockerd": {"Docker", "docker"}, "caddy_windows_amd64": {"Caddy", ""}, "ollama": {"Ollama", "ollama"}, "lms": {"LM Studio", "lmstudio"},
}

// What some services add to their name in the list of programs.
var reRole = regexp.MustCompile(`^(.+)[-:](gateway|server|worker|daemon|main)$`)

var rePkg = regexp.MustCompile(`(?i)^(.*?)[\\/]node_modules[\\/](?:.*[\\/]node_modules[\\/])?((?:@[^\\/]+[\\/])?[^\\/]+)`)

func describe(p proc.Proc, sysRoot string) (Other, bool) {
	name := strings.TrimSuffix(base(p.Exe), ".exe")
	if len(name) > 6 && strings.HasPrefix(name, "python3") {
		name = "python"
	}
	s, ok := servers[name]
	if !ok || sysRoot != "" && strings.HasPrefix(lower(p.Exe), lower(sysRoot)+"/") {
		return Other{}, false
	}
	o := Other{ID: "proc:" + strconv.Itoa(p.PID) + ":" + strconv.FormatInt(p.Start, 36), Name: s[0], Brand: s[1], Path: p.Exe}
	switch name {
	case "node", "bun", "deno":
		for _, a := range p.Args[min(1, len(p.Args)):] {
			if strings.HasPrefix(a, "-") {
				continue
			}
			if m := rePkg.FindStringSubmatch(a); m != nil {
				pkg := strings.ReplaceAll(m[2], `\`, "/")
				if t := catalog.Npm(pkg); t != nil {
					o.Name, o.Tool, o.Brand = t.Name, t.ID, t.Brand
				} else {
					o.Name = pkg
					if dir := base(m[1]); dir != "" && !strings.Contains(lower(m[1]), "_npx") {
						o.Name += " in " + m[1][len(m[1])-len(dir):]
					}
				}
				o.Path = a
			} else if strings.ContainsAny(a, `./\`) {
				o.Name, o.Path = baseName(a), a
			}
			break
		}
	case "python", "pythonw":
		if n := pyCommand(p.Args); n != "" {
			if t := catalog.Pip(n); t != nil {
				o.Name, o.Tool, o.Brand = t.Name, t.ID, t.Brand
			} else {
				o.Name = n
			}
		}
	}
	return o, true
}

func baseName(p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	return p[strings.LastIndexByte(p, '/')+1:]
}
