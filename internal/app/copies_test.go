//go:build !windows

package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ximium/internal/scan"
)

func (r *rig) searched() {
	r.t.Helper()
	if err := scan.SaveDrives(r.Sys, scan.WalkDrives(r.ctx, r.Sys, false, false)); err != nil {
		r.t.Fatal(err)
	}
	r.Eng.Scan(r.ctx, "files")
}

// copyNames lists the sets of copies as "name in source, name in source".
func (r *rig) copyNames() []string {
	out := []string{}
	for _, g := range r.copyGroups() {
		var l []string
		for _, id := range g {
			it := r.item(id)
			l = append(l, it.Name+" in "+it.Source)
		}
		slices.Sort(l)
		out = append(out, strings.Join(l, ", "))
	}
	slices.Sort(out)
	return out
}

func TestCopies(t *testing.T) {
	r := newRig(t)
	r.searched()
	expect := func(want ...string) {
		t.Helper()
		r.findCopies(r.ctx)
		if got := r.copyNames(); !slices.Equal(got, want) {
			t.Errorf("got  %q\nwant %q", got, want)
		}
	}
	voice := "Kokoro-82M-ONNX in file, kokoro-v1 in file"
	expect(voice, "gpt-oss-20b-Q4_K_M in file, gpt-oss-20b-Q4_K_M in lmstudio")

	// They are there at once the next time, without reading the files again.
	again := New(r.Sys)
	if len(again.copyGroups()) != 2 || len(again.copies.Prints) != 5 {
		t.Errorf("remembered %d sets and %d files", len(again.copyGroups()), len(again.copies.Prints))
	}

	// A file with two names is one file.
	loose := filepath.Join(r.root, "Models", "gpt-oss-20b-Q4_K_M.gguf")
	if err := os.Remove(loose); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(r.byName("gpt-oss-20b-Q4_K_M", "lmstudio").Path, loose); err != nil {
		t.Fatal(err)
	}
	r.searched()
	expect(voice)

	// A change in the middle makes it another model.
	f, err := os.OpenFile(filepath.Join(r.root, "Projects", "audiobook", "models", "kokoro-v1", "onnx", "model.onnx"), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := f.Stat()
	at := st.Size() * 7 / 15
	if _, err := f.WriteAt([]byte("trained some more"), at-at%4096); err != nil {
		t.Fatal(err)
	}
	f.Close()
	expect()
}

func TestRecycleLinks(t *testing.T) {
	r := newRig(t)
	away := filepath.Join(r.root, "Moved")
	moved := func(dir string) string {
		t.Helper()
		to := filepath.Join(away, filepath.Base(dir))
		if err := os.MkdirAll(away, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(dir, to); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(to, dir); err != nil {
			t.Fatal(err)
		}
		return to
	}
	gone := func(p string, want bool) {
		t.Helper()
		if _, err := os.Lstat(p); (err != nil) != want {
			t.Errorf("%s gone: %v, want %v", p, err != nil, want)
		}
	}
	hub := scan.HFCache(r.Sys)

	// A download that lives on another drive goes with its link.
	flux := filepath.Join(hub, "models--black-forest-labs--FLUX.2-klein-4B")
	to := moved(flux)
	r.Eng.Scan(r.ctx, "hf")
	r.finish(r.call("act", map[string]any{"id": r.byName("FLUX.2-klein-4B", "huggingface").ID, "action": "delete"}))
	gone(to, true)
	gone(flux, true)
	gone(away, false)

	// The whole of LM Studio's folder on another drive.
	models := scan.LMStudioModels(r.Sys)[0]
	moved(models)
	r.Eng.Scan(r.ctx, "lmstudio")
	r.finish(r.call("act", map[string]any{"id": r.byName("gpt-oss-20b-Q4_K_M", "lmstudio").ID, "action": "delete"}))
	gone(filepath.Join(away, "models", "unsloth", "gpt-oss-20b-GGUF"), true)
	gone(models, false)

	// A file that LM Studio only borrows from another tool stays there.
	theirs := filepath.Join(r.root, "Models", "Mistral-Small-3.2-24B-Instruct-Q4_K_M.gguf")
	mine := filepath.Join(models, "local", "Mistral", "borrowed.gguf")
	if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(theirs, mine); err != nil {
		t.Fatal(err)
	}
	r.Eng.Scan(r.ctx, "lmstudio")
	it := r.byName("borrowed", "lmstudio")
	if it.Size < 14<<30 {
		t.Errorf("a linked model of %d bytes", it.Size)
	}
	r.finish(r.call("act", map[string]any{"id": it.ID, "action": "delete"}))
	gone(mine, true)
	gone(theirs, false)

	// A link must not lead past what may be deleted.
	trap := filepath.Join(hub, "models--evil--trap")
	if err := os.Symlink(r.Sys.Home, trap); err != nil {
		t.Fatal(err)
	}
	if r.safeToDelete(trap) {
		t.Error("would delete the home folder through a link")
	}
}
