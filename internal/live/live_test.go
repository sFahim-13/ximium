package live

import (
	"testing"

	"ximium/internal/proc"
	"ximium/internal/scan"
)

func item(id, kind, tool, source, path string, x map[string]string) scan.Item {
	return scan.Item{ID: id, Kind: kind, Tool: tool, Source: source, Path: path, X: x}
}

func TestMatch(t *testing.T) {
	npm := `C:\Users\a\AppData\Roaming\npm\node_modules`
	prog := `C:\Users\a\AppData\Local\Programs`
	items := []scan.Item{
		item("n8n", "service", "n8n", "npm", npm+`\n8n`, nil),
		item("codex", "agent", "codex", "npm", npm+`\@openai\codex`, nil),
		item("ollama", "service", "ollama", "windows", prog+`\Ollama`, map[string]string{"exe": prog + `\Ollama\ollama.exe`}),
		item("claude", "agent", "claude-desktop", "windows", `C:\Users\a\AppData\Local\AnthropicClaude`, nil),
		item("cc", "agent", "claude-code", "standalone", `C:\Users\a\.local\bin\claude.exe`, map[string]string{"exe": `C:\Users\a\.local\bin\claude.exe`}),
		item("code", "agent", "vscode", "windows", prog+`\Microsoft VS Code`, nil),
		item("webui", "service", "open-webui", "uv", `C:\Users\a\AppData\Roaming\uv\tools\open-webui`, nil),
		item("jl", "service", "jupyterlab", "pip", `C:\Py\Lib\site-packages\jupyterlab-4.dist-info`, map[string]string{"python": `C:\Py\python.exe`, "pkg": "jupyterlab"}),
		item("comfy", "service", "comfyui", "folder", `X:\AI\ComfyUI`, map[string]string{"python": `X:\AI\python_embeded\python.exe`}),
		item("plain", "package", "", "npm", npm+`\typescript`, nil),
	}
	node := `C:\Program Files\nodejs\node.exe`
	ps := []proc.Proc{
		{PID: 10, PPID: 1, Exe: `C:\Windows\explorer.exe`, Start: 1},
		{PID: 20, PPID: 10, Exe: node, Args: []string{"node", npm + `\n8n\bin\n8n`, "start"}, Start: 100, Mem: 400},
		{PID: 21, PPID: 20, Exe: node, Args: []string{"node", `C:/Users/a/AppData/Roaming/npm/node_modules/n8n/node_modules/@n8n/task-runner/dist/start.js`}, Start: 110, Mem: 80},
		{PID: 22, PPID: 20, Exe: `C:\Windows\System32\conhost.exe`, Start: 101, Mem: 5},
		{PID: 30, PPID: 10, Exe: prog + `\Ollama\ollama app.exe`, Start: 50, Mem: 30},
		{PID: 31, PPID: 30, Exe: prog + `\Ollama\ollama.exe`, Args: []string{"ollama", "serve"}, Start: 51, Mem: 60},
		{PID: 40, PPID: 10, Exe: `C:\Users\a\AppData\Local\AnthropicClaude\app-1.9\Claude.exe`, Start: 60},
		{PID: 41, PPID: 40, Exe: node, Args: []string{"node", `C:\Users\a\AppData\Local\npm-cache\_npx\ab\node_modules\@playwright\mcp\cli.js`}, Start: 61},
		{PID: 50, PPID: 10, Exe: prog + `\Microsoft VS Code\Code.exe`, Start: 70},
		{PID: 51, PPID: 50, Exe: `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, Start: 71},
		{PID: 52, PPID: 51, Exe: `C:\Users\a\.local\bin\claude.exe`, Start: 72},
		{PID: 53, PPID: 51, Exe: node, Args: []string{"node", `X:\web\shop\node_modules\vite\bin\vite.js`}, Start: 73},
		{PID: 54, PPID: 10, Exe: `C:\Users\a\.local\bin\claude.exe`, Start: 74},
		{PID: 60, PPID: 10, Exe: `C:\Users\a\AppData\Roaming\uv\tools\open-webui\Scripts\python.exe`, Args: []string{"python", `x`}, Start: 80},
		{PID: 61, PPID: 60, Exe: `C:\Users\a\AppData\Roaming\uv\python\cpython-3.11\python.exe`, Args: []string{"python", `x`, "serve"}, Start: 81},
		{PID: 70, PPID: 10, Exe: `C:\Py\python.exe`, Args: []string{"python", `C:\Py\Scripts\jupyter-lab.exe`}, Start: 90},
		{PID: 71, PPID: 10, Exe: `C:\Py\python.exe`, Args: []string{"python", "-m", "http.server", "8000"}, Start: 91},
		{PID: 80, PPID: 10, Exe: `X:\AI\python_embeded\python.exe`, Args: []string{`.\python_embeded\python.exe`, "-s", `ComfyUI\main.py`}, Start: 92},
		{PID: 90, PPID: 1, Exe: `C:\Windows\System32\svchost.exe`, Start: 5},
		{PID: 95, PPID: 10, Exe: node, Args: []string{"node", `C:\Users\a\AppData\Local\npm-cache\_npx\cd\node_modules\n8n\bin\n8n`}, Start: 96},
		// Its number was used by n8n's parent before; it is not a child.
		{PID: 97, PPID: 20, Exe: `C:\Games\game.exe`, Start: 20, Mem: 9000},
	}
	ls := []proc.Listener{{Port: 5679, PID: 20}, {Port: 5678, PID: 20}, {Port: 11434, PID: 31}, {Port: 5173, PID: 53}, {Port: 8080, PID: 61, Open: true},
		{Port: 8888, PID: 70}, {Port: 8000, PID: 71}, {Port: 135, PID: 90, Open: true}, {Port: 8188, PID: 80}, {Port: 9999, PID: 95}, {Port: 445, PID: 4}, {Port: 27036, PID: 97}}
	got, others := Match(items, ps, ls, map[int]float64{20: 1.26, 21: 2}, `C:\Windows`, nil, nil)

	check := func(id string, pids, count int, url string) *State {
		t.Helper()
		st := got[id]
		if st == nil {
			t.Errorf("%s is not running", id)
			return &State{}
		}
		if len(st.Procs) != pids || st.Count != count || st.URL != url {
			t.Errorf("%s: %d programs, count %d, url %q", id, len(st.Procs), st.Count, st.URL)
		}
		return st
	}
	n := check("n8n", 3, 1, "http://localhost:5678")
	if n.PID != 20 || n.Mem != 485 || n.CPU != 3.3 || n.Since != 100 || len(n.Ports) != 2 {
		t.Errorf("n8n: %+v", n)
	}
	check("ollama", 2, 1, "")
	check("claude", 1, 1, "")
	check("cc", 2, 2, "")
	check("code", 1, 1, "")
	if w := check("webui", 2, 1, "http://localhost:8080"); !w.Open {
		t.Error("Open WebUI is reachable from outside")
	}
	check("jl", 1, 1, "http://localhost:8888")
	check("comfy", 1, 1, "http://localhost:8188")
	if len(got) != 8 {
		t.Errorf("%d running items", len(got))
	}
	var names string
	for _, o := range others {
		names += o.Name + "|" + o.Tool + ";"
	}
	if want := "vite in shop|;http.server|;n8n|n8n;"; names != want {
		t.Errorf("others %q, want %q", names, want)
	}
}

func TestMeter(t *testing.T) {
	var m Meter
	m.Read([]proc.Proc{{PID: 1, Start: 1, CPU: 1000}})
	if got := m.Read([]proc.Proc{{PID: 1, Start: 1, CPU: 1e9}, {PID: 2, Start: 1, CPU: 50}}); got[1] != 100 || got[2] != 0 {
		t.Errorf("%v", got)
	}
	if got := m.Read([]proc.Proc{{PID: 1, Start: 2, CPU: 2e9}}); got[1] != 0 {
		t.Error("a new program with an old number inherited its processor time")
	}
}

// Node.js programs can change what they are called, and then nothing is left of
// their command line.
func TestTitles(t *testing.T) {
	node := "/home/a/.local/opt/node/bin/node"
	items := []scan.Item{
		{ID: "n8n", Kind: "service", Tool: "n8n", Source: "npm", Path: "/home/a/.local/lib/node_modules/n8n"},
		{ID: "claw", Kind: "service", Tool: "openclaw", Source: "npm", Path: "/home/a/.local/lib/node_modules/openclaw"},
		{ID: "red", Kind: "service", Tool: "node-red", Source: "npm", Path: "/home/a/.local/lib/node_modules/node-red"},
	}
	ps := []proc.Proc{
		{PID: 10, PPID: 1, Exe: node, Args: []string{"n8n start"}, Start: 1},
		{PID: 11, PPID: 10, Exe: node, Args: []string{"n8n task-runner"}, Start: 2},
		{PID: 20, PPID: 1, Exe: node, Args: []string{"openclaw-gateway"}, Start: 3},
		{PID: 30, PPID: 1, Exe: node, Args: []string{"something else"}, Start: 4},
		{PID: 31, PPID: 30, Exe: "/usr/bin/helper", Start: 5},
		{PID: 40, PPID: 1, Exe: node, Args: []string{"claude-code-router"}, Start: 6},
	}
	ls := []proc.Listener{{Port: 5678, PID: 10}, {Port: 1880, PID: 31}}
	got, _ := Match(items, ps, ls, nil, "", nil, map[int]string{30: "red", 99: "claw"})
	if st := got["n8n"]; st == nil || st.PID != 10 || len(st.Procs) != 2 || st.URL != "http://localhost:5678" {
		t.Errorf("n8n: %+v", st)
	}
	if st := got["claw"]; st == nil || st.PID != 20 {
		t.Errorf("openclaw: %+v", st)
	}
	if st := got["red"]; st == nil || st.PID != 30 || len(st.Procs) != 2 || st.URL != "http://localhost:1880" {
		t.Errorf("started by Ximium: %+v", st)
	}
	if len(got) != 3 {
		t.Errorf("too much was recognised: %+v", got)
	}
}
