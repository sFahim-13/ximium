//go:build !windows

package scan

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"ximium/internal/sys"
)

// People move their models to another drive and leave a link behind. Everything
// is still listed then, once and with its size.
func TestMovedModels(t *testing.T) {
	s := machine(t)
	list := func() []string {
		t.Helper()
		if err := SaveDrives(s, WalkDrives(context.Background(), s, false, false)); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, src := range All(s) {
			if !slices.Contains([]string{"ollama", "lmstudio", "hf", "files"}, src.ID) {
				continue
			}
			items, err := src.Scan(context.Background(), s)
			if err != nil {
				t.Fatal(err)
			}
			for _, it := range items {
				out = append(out, fmt.Sprintf("%s  %s  %d  %s", it.Source, it.Name, it.Size, it.ID))
			}
		}
		slices.Sort(out)
		return out
	}
	before := list()

	away := filepath.Join(s.DriveList()[0].Root, "Moved")
	for _, dir := range []string{
		LMStudioModels(s)[0],
		OllamaModels(s),
		filepath.Join(HFCache(s), "models--black-forest-labs--FLUX.2-klein-4B"),
	} {
		to := filepath.Join(away, filepath.Base(filepath.Dir(dir)), filepath.Base(dir))
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(dir, to); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(to, dir); err != nil {
			t.Fatal(err)
		}
	}
	after := list()
	for _, l := range before {
		if !slices.Contains(after, l) {
			t.Error("gone after the move: ", l)
		}
	}
	for _, l := range after {
		if !slices.Contains(before, l) {
			t.Error("new after the move:  ", l)
		}
	}
}

func TestVenvTitle(t *testing.T) {
	s := sys.Fake("/pc")
	local, roaming := s.Local, s.Roaming
	for dir, want := range map[string]string{
		"/work/scraper/.venv":             "scraper",
		"/work/scraper/venv":              "scraper",
		"/work/scraper/app/.venv":         "scraper",
		"/work/unsloth_studio":            "unsloth_studio",
		"/work/skills/_tools/venv":        "_tools",
		"/work/skills/eclipse/tools/venv": "eclipse",
		"/work/basalt/backend/.venv":      "basalt",
		"/Models/Hermes/home/installs/45bb7b451a412252/environments/5382d67cd99b47d2aa395a00240c487e/venv":      "Hermes",
		"/Models/Hermes/home/installs/45bb7b451a412252/pm-runtime/generations/e83d57d0c7cd4bad9d89bace36730a5a": "Hermes",
		roaming + "/VoiceStudio/runtime/project/.venv":                                                          "VoiceStudio",
		local + "/runtime/.venv": ".venv",
		"/venv":                  "venv",
	} {
		if got := venvTitle(s, filepath.FromSlash(dir)); got != want {
			t.Errorf("%s: %q, want %q", dir, got, want)
		}
	}
}
