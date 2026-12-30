package walk

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func put(t testing.TB, root, p string, size int64) {
	f := filepath.Join(root, p)
	os.MkdirAll(filepath.Dir(f), 0o755)
	h, err := os.Create(f)
	if err != nil {
		t.Fatal(err)
	}
	h.Truncate(size)
	h.Close()
}

func TestWalk(t *testing.T) {
	root := t.TempDir()
	const big = 50 << 20
	for _, p := range []string{"models/a.gguf", "deep/er/still/B.SafeTensors", "Windows/x.gguf", "p/node_modules/q/x.onnx", "proj/.venv/pyvenv.cfg",
		"proj/.venv/lib/y.pt", "known/z.gguf", "ComfyUI/comfyui_version.py", "ComfyUI/models/loras/l.safetensors", "a/Windows/ok.gguf", "readme.txt"} {
		put(t, root, p, big)
	}
	put(t, root, "tiny/t.onnx", 10)
	var st Stats
	hits := Walk(context.Background(), []string{root}, []string{filepath.Join(root, "KNOWN")}, false, &st)
	var got []string
	for _, h := range hits {
		r, _ := filepath.Rel(root, h.Path)
		got = append(got, filepath.ToSlash(r))
	}
	sort.Strings(got)
	want := "ComfyUI/comfyui_version.py ComfyUI/models/loras/l.safetensors a/Windows/ok.gguf deep/er/still/B.SafeTensors models/a.gguf proj/.venv/pyvenv.cfg"
	if strings.Join(got, " ") != want {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
	if SkipPath(`Users\x\node_modules\a.gguf`) != true || SkipPath(`Windows\a.gguf`) != true || SkipPath(`Users\Windows\a.gguf`) || SkipPath(`node_modules`) {
		t.Error("SkipPath")
	}
}

func TestSkip(t *testing.T) {
	for _, p := range []string{`Users\a\.vscode\extensions\x`, `Users\a\AppData\Local\uv\cache\x`, `Tools\Miniconda3\pkgs\x`, `Users\a\AppData\Local\Android\Sdk\x`, `X\Windows Kits\y`, `Windows\x`} {
		if !SkipPath(p) {
			t.Error("went into", p)
		}
	}
	for _, p := range []string{`extensions\x`, `ComfyUI\extensions\x`, `ai\cache\x`, `Android\models\x`, `pkgs\x`, `x.gguf`, ``} {
		if SkipPath(p) {
			t.Error("left out", p)
		}
	}
}

func TestStops(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 200; i++ {
		os.MkdirAll(filepath.Join(root, fmt.Sprint(i%10), fmt.Sprint(i)), 0o755)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan bool)
	go func() { Walk(ctx, []string{root}, nil, true, &Stats{}); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("did not stop")
	}
	Walk(context.Background(), nil, nil, false, &Stats{})
	Walk(context.Background(), []string{filepath.Join(root, "missing")}, nil, false, &Stats{})
}

func BenchmarkUsr(b *testing.B) {
	for b.Loop() {
		var st Stats
		Walk(context.Background(), []string{"/usr", "/opt"}, nil, false, &st)
		b.ReportMetric(float64(st.Files.Load()), "files")
	}
}
