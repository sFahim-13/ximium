package app

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"ximium/internal/scan"
	"ximium/internal/sys"
)

// rawDisk behaves like a Windows volume opened for raw reads: every offset
// and length has to be a multiple of the sector size.
type rawDisk struct {
	r io.ReaderAt
	t *testing.T
}

func (d rawDisk) ReadAt(p []byte, off int64) (int, error) {
	if off%4096 != 0 || len(p)%4096 != 0 {
		d.t.Errorf("read of %d bytes at %d is not aligned", len(p), off)
		return 0, errors.New("the parameter is incorrect")
	}
	return d.r.ReadAt(p, off)
}

func TestReadTableFromRawDisk(t *testing.T) {
	for _, c := range []string{"mkntfs", "ntfs-3g", "fusermount"} {
		if _, err := exec.LookPath(c); err != nil {
			t.Skip(c + " not installed")
		}
	}
	dir := t.TempDir()
	img, mnt := filepath.Join(dir, "disk.img"), filepath.Join(dir, "m")
	os.Mkdir(mnt, 0o755)
	run := func(n string, a ...string) {
		if out, err := exec.Command(n, a...).CombinedOutput(); err != nil {
			t.Skipf("%s: %v %s", n, err, out)
		}
	}
	run("truncate", "-s", "200M", img)
	run("mkntfs", "-F", "-q", "-Q", img)
	run("ntfs-3g", img, mnt)
	put := func(rel string, size int64) {
		p := filepath.Join(mnt, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		f.Truncate(size)
		f.Close()
	}
	put("AI/models/llama-3-8b-Q4_K_M.gguf", 5<<30)
	put("AI/ComfyUI/models/checkpoints/sdxl.safetensors", 6<<30)
	put("AI/ComfyUI/comfyui_version.py", 30)
	put("Projects/मॉडल/.venv/pyvenv.cfg", 100)
	put("Projects/web/node_modules/x/tiny.gguf", 5<<20) // inside a folder that is left out
	put("$RECYCLE.BIN/S-1-5/old.gguf", 5<<30)
	put("Projects/notes.txt", 100)
	put("Projects/small.safetensors", 100)
	run("fusermount", "-u", mnt)

	f, err := os.Open(img)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var d scan.DriveScan
	if err := readTable(rawDisk{f, t}, `C:\`, &d); err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, h := range d.Hits {
		got[h.Path] = h.Size
	}
	want := map[string]int64{
		`C:\AI\models\llama-3-8b-Q4_K_M.gguf`:               5 << 30,
		`C:\AI\ComfyUI\models\checkpoints\sdxl.safetensors`: 6 << 30,
		`C:\AI\ComfyUI\comfyui_version.py`:                  30,
		`C:\Projects\मॉडल\.venv\pyvenv.cfg`:                 100,
	}
	for p, n := range want {
		if got[p] != n {
			t.Errorf("%s: got %d, want %d", p, got[p], n)
		}
		delete(got, p)
	}
	if len(got) > 0 {
		t.Errorf("not wanted: %v", got)
	}
	if d.Files < 8 || d.Dirs < 8 {
		t.Errorf("counted %d files and %d folders", d.Files, d.Dirs)
	}
}

func TestAlignedReads(t *testing.T) {
	data := make([]byte, 20000)
	for i := range data {
		data[i] = byte(i * 7)
	}
	src := filepath.Join(t.TempDir(), "x")
	os.WriteFile(src, data, 0o644)
	f, _ := os.Open(src)
	defer f.Close()
	a := aligned{rawDisk{f, t}}
	for _, c := range []struct{ off, n int }{{0, 1}, {0, 4096}, {1, 4095}, {4095, 2}, {4096, 8192}, {5000, 9000}, {12288, 7712}, {19999, 1}} {
		b := make([]byte, c.n)
		if n, err := a.ReadAt(b, int64(c.off)); n != c.n || err != nil {
			t.Errorf("%v: %d %v", c, n, err)
		} else if string(b) != string(data[c.off:c.off+c.n]) {
			t.Errorf("%v: wrong bytes", c)
		}
	}
	b := make([]byte, 100)
	if n, err := a.ReadAt(b, 19990); n != 10 || err == nil {
		t.Errorf("past the end: %d %v", n, err)
	}
	if n, err := a.ReadAt(b, 30000); n != 0 || err == nil {
		t.Errorf("far past the end: %d %v", n, err)
	}
}

func TestOllamaAddress(t *testing.T) {
	s := sys.Current()
	for in, want := range map[string]string{
		"": "http://127.0.0.1:11434", "0.0.0.0": "http://127.0.0.1:11434", "0.0.0.0:11500": "http://127.0.0.1:11500", ":11500": "http://127.0.0.1:11500",
		"[::]:11434": "http://127.0.0.1:11434", "[::1]:11434": "http://[::1]:11434", "::": "http://127.0.0.1:11434", "https://box.local/": "https://box.local:11434", "http://10.0.0.2:80": "http://10.0.0.2:80",
	} {
		s.SetEnv(map[string]string{"OLLAMA_HOST": in})
		if got := (&App{Sys: s}).ollamaURL(); got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
}
