package shell

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, p, text string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTrash(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "share"))
	can := filepath.Join(root, "share", "Trash")
	for i, want := range []string{"model 1.gguf", "model 1.2.gguf"} {
		p := put(t, filepath.Join(root, "models", "model 1.gguf"), strings.Repeat("x", i+1))
		if err := Recycle(p); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(p); err == nil {
			t.Fatal("still there")
		}
		if b, err := os.ReadFile(filepath.Join(can, "files", want)); err != nil || len(b) != i+1 {
			t.Fatalf("%s: %q %v", want, b, err)
		}
		note, _ := os.ReadFile(filepath.Join(can, "info", want+".trashinfo"))
		if !strings.HasPrefix(string(note), "[Trash Info]\nPath="+root+"/models/model%201.gguf\nDeletionDate=2") {
			t.Errorf("note %q", note)
		}
	}
	dir := filepath.Dir(put(t, filepath.Join(root, "folder", "a", "b"), "x"))
	if err := Recycle(filepath.Dir(dir)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(can, "files", "folder", "a", "b")); err != nil {
		t.Error(err)
	}
	if err := Recycle(filepath.Join(root, "nothing")); err == nil {
		t.Error("no error for something that is not there")
	}
	if err := Recycle("folder"); err == nil {
		t.Error("took a short path")
	}
}

func TestScript(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "it's here")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	Scripts = filepath.Join(dir, "windows")
	env := append(os.Environ(), "ODD=a 'b' $HOME `x`", "BASH_FUNC_x%%=() { :; }")
	p, err := writeScript(script(dir, env, "Hold is on: $HOME isn't \"seen\"", []string{"/usr/bin/env", "printf", "%s|", "two words", "$ODD", "'"}, `echo; pwd; echo "$ODD"`), ".sh")
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(p).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	want := "Hold is on: $HOME isn't \"seen\"\ntwo words|$ODD|'|\n" + dir + "\na 'b' $HOME `x`\n"
	if string(out) != want {
		t.Errorf("got  %q\nwant %q", out, want)
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("the script is still there")
	}
}

func TestFindTerminal(t *testing.T) {
	for _, c := range []struct{ have, desktop, set, want string }{
		{"gnome-terminal x-terminal-emulator xterm", "ubuntu:GNOME", "", "/gnome-terminal --"},
		{"konsole xterm", "KDE", "", "/konsole -e"},
		{"konsole kitty xterm", "KDE", "/usr/bin/kitty", "//usr/bin/kitty"},
		{"xterm x-terminal-emulator", "i3", "", "/x-terminal-emulator -e"},
		{"xdg-terminal-exec konsole", "KDE", "", "/xdg-terminal-exec"},
		{"foot", "sway", "", "/foot"},
		{"", "GNOME", "", ""},
	} {
		got := findTerminal(func(n string) string {
			for _, h := range strings.Fields(c.have) {
				if h == filepath.Base(n) {
					return "/" + n
				}
			}
			return ""
		}, func(k string) string {
			return map[string]string{"XDG_CURRENT_DESKTOP": c.desktop, "TERMINAL": c.set}[k]
		})
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%+v: %q", c, s)
		}
	}
}

func TestFindIcon(t *testing.T) {
	r := t.TempDir()
	for _, p := range []string{"hicolor/16x16/apps/code.png", "hicolor/64x64/apps/code.png", "hicolor/512x512/apps/code.png", "hicolor/24x24/apps/small.png",
		"hicolor/scalable/apps/tool.svg", "hicolor/48x48/apps/tool.png", "breeze/apps/48/kate.svg", "breeze/apps/16/kate.svg", "plain.png"} {
		put(t, filepath.Join(r, p), "x")
	}
	for name, want := range map[string]string{"code": "hicolor/64x64/apps/code.png", "code.png": "hicolor/64x64/apps/code.png", "small": "hicolor/24x24/apps/small.png",
		"tool": "hicolor/scalable/apps/tool.svg", "kate": "breeze/apps/48/kate.svg", "plain": "plain.png", "gone": "", "co*": ""} {
		got := strings.TrimPrefix(findIcon(name, 48, []string{r}, []string{"hicolor", "breeze"}), r+"/")
		if got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}
