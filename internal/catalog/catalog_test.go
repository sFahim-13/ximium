package catalog

import "testing"

func TestMsix(t *testing.T) {
	for pkg, want := range map[string]string{
		"Claude":                     "claude-desktop",
		"claude":                     "claude-desktop",
		"ClaudeCompanion":            "",
		"OpenAI.Codex":               "chatgpt",
		"5319275A.WhatsAppDesktop":   "",
		"Microsoft.WindowsTerminal":  "terminal",
		"OpenAI.ChatGPT-Desktop":     "chatgpt",
		"Example.OpenAI.ChatGPT-Fan": "",
	} {
		got := ""
		if x := Msix(pkg); x != nil {
			got = x.ID
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", pkg, got, want)
		}
	}
}

// A name must never lead to another tool than its own.
func TestProg(t *testing.T) {
	for name, want := range map[string]string{
		"Windsurf (User)":                     "devin",
		"Devin":                               "devin",
		"Antigravity":                         "antigravity",
		"Antigravity IDE":                     "antigravity-ide",
		"Antigravity IDE (User)":              "antigravity-ide",
		"Microsoft Visual Studio Code (User)": "vscode",
		"Ollama version 0.13.5":               "ollama",
		"Node.js":                             "node",
		"Node.js Companion Tools":             "",
		"Notepad++ (64-bit x64)":              "",
	} {
		got := ""
		if x := Prog(name); x != nil {
			got = x.ID
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

func TestIDs(t *testing.T) {
	seen := map[string]bool{}
	for _, x := range Tools {
		if seen[x.ID] || x.Name == "" || x.Blurb == "" {
			t.Errorf("%s: listed twice, or without a name or a text", x.ID)
		}
		seen[x.ID] = true
	}
}
