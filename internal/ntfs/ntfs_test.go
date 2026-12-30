package ntfs

import (
	"bytes"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// These tests build a real NTFS volume with ntfs-3g, fill it, and compare the
// table reader with an ordinary walk of the mounted folder.
func volume(t *testing.T, args []string, size string, fill func(dir string)) (img string, want map[string]int64) {
	t.Helper()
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
	run("truncate", "-s", size, img)
	run("mkntfs", append(append([]string{"-F", "-q", "-Q"}, args...), img)...)
	run("ntfs-3g", img, mnt)
	mounted := true
	defer func() {
		if mounted {
			exec.Command("fusermount", "-u", mnt).Run()
		}
	}()
	fill(mnt)
	want = map[string]int64{}
	filepath.WalkDir(mnt, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			fi, _ := d.Info()
			rel, _ := filepath.Rel(mnt, p)
			want[rel] = fi.Size()
		}
		return nil
	})
	run("fusermount", "-u", mnt)
	mounted = false
	exec.Command("sync", img).Run()
	return img, want
}

func compare(t *testing.T, img string, want map[string]int64) *Volume {
	t.Helper()
	f, err := os.Open(img)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	v, err := Read(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, x := range v.Find("/", func([]byte, int64) bool { return true }) {
		got[strings.TrimPrefix(x.Path, "/")] = x.Size
	}
	bad := 0
	for p, n := range want {
		if g, ok := got[p]; !ok || g != n {
			if bad++; bad < 5 {
				t.Errorf("%q: got %d (%v), want %d", p, g, ok, n)
			}
		}
		delete(got, p)
	}
	for p := range got {
		if !strings.HasPrefix(p, "$") && p != "sym" { // links are files to the table
			t.Errorf("made up %q", p)
			break
		}
	}
	return v
}

func fillMixed(dir string) {
	r := rand.New(rand.NewSource(1))
	dirs := []string{dir}
	for i := 0; i < 300; i++ {
		d := filepath.Join(dirs[r.Intn(len(dirs))], []string{"folder", "मॉडल", "a b c", "数据", "Ünï", "x"}[r.Intn(6)]+fmt.Sprint(i))
		if os.Mkdir(d, 0o755) == nil {
			dirs = append(dirs, d)
		}
	}
	for i := 0; i < 3000; i++ {
		n := []string{"file", "model-Q4_K_M", strings.Repeat("long-name-", 18), "🦙 llama", "é"}[r.Intn(5)] + fmt.Sprint(i) + []string{".gguf", ".txt", ".safetensors", ""}[r.Intn(4)]
		os.WriteFile(filepath.Join(dirs[r.Intn(len(dirs))], n), make([]byte, r.Intn(3)*r.Intn(3000)), 0o644)
	}
	for i := 0; i < 60; i++ { // several names for one file
		src := filepath.Join(dir, fmt.Sprintf("orig%d.bin", i))
		os.WriteFile(src, make([]byte, 5000), 0o644)
		for k := 0; k < i%9; k++ {
			os.Link(src, filepath.Join(dirs[r.Intn(len(dirs))], fmt.Sprintf("link-%s-%d-%d.bin", strings.Repeat("n", 100), i, k)))
		}
	}
	for i := 0; i < 400; i++ { // holes in the table
		os.Remove(filepath.Join(dir, fmt.Sprintf("file%d.txt", r.Intn(3000))))
	}
	os.Symlink("folder0", filepath.Join(dir, "sym"))
	big, _ := os.Create(filepath.Join(dir, "sparse.gguf"))
	big.Truncate(9 << 30)
	big.WriteAt([]byte("GGUF"), 0)
	big.Close()
}

func TestAgainstMountedVolume(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
	}{
		{"4k clusters", nil},
		{"512-byte clusters", []string{"-c", "512"}},
		{"64k clusters", []string{"-c", "65536"}},
		{"4k sectors", []string{"-s", "4096"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			img, want := volume(t, c.args, "300M", fillMixed)
			if len(want) < 2500 {
				t.Fatalf("only %d files to compare", len(want))
			}
			v := compare(t, img, want)
			if v.Files < 2500 || v.Dirs < 200 {
				t.Errorf("%d files, %d dirs", v.Files, v.Dirs)
			}
		})
	}
}

// The table grows in between other files, so it ends up in many pieces.
func TestFragmentedTable(t *testing.T) {
	t.Parallel()
	img, want := volume(t, []string{"-z", "1"}, "120M", func(dir string) {
		os.Mkdir(filepath.Join(dir, "d"), 0o755)
		for i := 0; ; i++ {
			// Fill the disk with small non-resident files, then free every
			// second one: later table growth has to use the gaps.
			if os.WriteFile(filepath.Join(dir, "d", fmt.Sprintf("fill%06d", i)), make([]byte, 4096), 0o644) != nil {
				for k := 0; k < i; k += 2 {
					os.Remove(filepath.Join(dir, "d", fmt.Sprintf("fill%06d", k)))
				}
				break
			}
		}
		for i := 0; i < 15000; i++ {
			if os.WriteFile(filepath.Join(dir, fmt.Sprintf("tiny%06d.gguf", i)), []byte("x"), 0o644) != nil {
				break
			}
		}
	})
	compare(t, img, want)
	f, _ := os.Open(img)
	defer f.Close()
	g, _ := readBoot(f)
	rs, _, err := mftRuns(f, g)
	t.Logf("%d files, table in %d pieces, %v", len(want), len(rs), err)
}

func TestSizes(t *testing.T) {
	t.Parallel()
	img, want := volume(t, nil, "200M", fillMixed)
	f, _ := os.Open(img)
	defer f.Close()
	v, err := Read(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	sums := map[string]int64{}
	for p, n := range want {
		// Extra links count once, under their first name; skip those folders.
		for d := filepath.Dir(p); ; d = filepath.Dir(d) {
			sums[d] += n
			if strings.HasPrefix(filepath.Base(p), "link-") {
				sums[d] = -1 << 60
			}
			if d == "." {
				break
			}
		}
	}
	var dirs []string
	for d, n := range sums {
		if n >= 0 {
			dirs = append(dirs, d)
		}
	}
	sort.Strings(dirs)
	got := v.Sizes(append(dirs, "not there"))
	for _, d := range dirs {
		if got[d] != sums[d] {
			t.Errorf("%s: %d want %d", d, got[d], sums[d])
		}
	}
	if _, ok := got["not there"]; ok || len(dirs) < 50 {
		t.Error("missing folder or too few folders", len(dirs))
	}
}

func TestDamage(t *testing.T) {
	t.Parallel()
	img, _ := volume(t, nil, "20M", func(dir string) {
		for i := 0; i < 200; i++ {
			os.WriteFile(filepath.Join(dir, fmt.Sprint("f", i)), []byte("x"), 0o644)
		}
	})
	orig, _ := os.ReadFile(img)
	g, err := readBoot(bytes.NewReader(orig))
	if err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewSource(2))
	for i := 0; i < 150; i++ {
		b := bytes.Clone(orig)
		for k := 0; k < 40; k++ {
			b[g.mft+int64(r.Intn(300<<10))] = byte(r.Intn(256))
		}
		if i%3 == 0 {
			b[r.Intn(0x50)] = byte(r.Intn(256))
		}
		if v, err := Read(bytes.NewReader(b), nil); err == nil {
			v.Find("/", func([]byte, int64) bool { return true })
			v.Sizes([]string{"a", ""})
		}
	}
	if _, err := Read(bytes.NewReader(make([]byte, 8192)), nil); err == nil {
		t.Error("zeros are not a volume")
	}
}
