package scan

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"yapp/internal/catalog"
	"yapp/internal/sys"
	"yapp/internal/walk"
)

// DriveScan is the saved outcome of looking through the drives.
type DriveScan struct {
	Hits  []walk.Hit `json:"hits"`
	Files int64      `json:"files"`
	Dirs  int64      `json:"dirs"`
	Ms    int64      `json:"ms"`
	At    int64      `json:"at"`
	Table bool       `json:"table"` // read from the file table, not by walking
	Rules int        `json:"rules"`
}

// driveRules goes up when a search finds or leaves out other things than
// before, so that the first start after an update looks again.
const driveRules = 2

// Due reports whether it is time for the next search. A late one has nobody's
// patience left: it is the first, or the last few were cut short.
func (d *DriveScan) Due() (due, late bool) {
	age := time.Since(time.Unix(d.At, 0))
	late = age > 72*time.Hour
	return late || d.Rules != driveRules || age > 24*time.Hour || age < -time.Hour /* the clock was wrong */, late
}

func driveFile(s *sys.System) string { return filepath.Join(s.DataDir, "drives.json") }

// LoadDrives returns the last drive scan.
func LoadDrives(s *sys.System) (d DriveScan) {
	readJSON(driveFile(s), &d)
	return
}

// SaveDrives stores a drive scan for the "files" source to list.
func SaveDrives(s *sys.System, d DriveScan) error {
	d.Rules = driveRules
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return WriteFile(driveFile(s), b)
}

// WalkDrives looks through every fixed drive without admin rights.
func WalkDrives(ctx context.Context, s *sys.System, idle bool) DriveScan {
	var roots []string
	for _, d := range s.DriveList() {
		if d.Fixed {
			roots = append(roots, d.Root)
		}
	}
	return walkRoots(ctx, s, roots, idle)
}

// WalkRoot looks through one drive.
func WalkRoot(ctx context.Context, s *sys.System, root string) DriveScan {
	return walkRoots(ctx, s, []string{root}, false)
}

func walkRoots(ctx context.Context, s *sys.System, roots []string, idle bool) DriveScan {
	start := time.Now()
	var st walk.Stats
	hits := walk.Walk(ctx, roots, knownStores(s), idle, &st)
	return DriveScan{Hits: hits, Files: st.Files.Load(), Dirs: st.Dirs.Load(), Ms: time.Since(start).Milliseconds(), At: time.Now().Unix()}
}

// knownStores are folders whose contents have a source of their own.
func knownStores(s *sys.System) []string {
	out := append(LMStudioModels(s), OllamaModels(s), HFCache(s), uvToolDir(s), filepath.Join(s.DataDir))
	return append(out, pipxDirs(s)...)
}

// scanFiles lists what the last drive scan found and is still there.
func scanFiles(_ context.Context, s *sys.System) ([]Item, error) {
	d := LoadDrives(s)
	stores := knownStores(s)
	hits := d.Hits
	keep := make([]bool, len(hits))
	each(len(hits), func(i int) {
		h := &hits[i]
		for _, k := range stores {
			if sys.Under(h.Path, k) {
				return
			}
		}
		st, err := os.Stat(h.Path)
		if err != nil || st.IsDir() {
			return
		}
		h.Size, h.When = st.Size(), st.ModTime().Unix()
		keep[i] = true
	})
	var envs []string
	for i, h := range hits {
		if keep[i] && strings.EqualFold(filepath.Base(h.Path), "pyvenv.cfg") {
			envs = append(envs, filepath.Dir(h.Path))
		}
	}
	var models []modelPath
	var out []Item
next:
	for i, h := range hits {
		if !keep[i] {
			continue
		}
		dir := filepath.Dir(h.Path)
		switch base := filepath.Base(h.Path); {
		case strings.EqualFold(base, "pyvenv.cfg"):
			for _, e := range envs {
				if e != dir && sys.Under(dir, e) {
					continue next
				}
			}
			if it, ok := venvItem(s, dir); ok {
				out = append(out, it)
			}
		case base == "comfyui_version.py":
			out = append(out, comfyItem(dir, h.When))
		default:
			for _, e := range envs {
				if sys.Under(h.Path, e) {
					continue next
				}
			}
			models = append(models, modelPath{h.Path, h.Size, h.When})
		}
	}
	return append(out, modelItems(models, "file")...), nil
}

func venvItem(s *sys.System, dir string) (Item, bool) {
	py := filepath.Join(dir, "Scripts", "python.exe")
	if !sys.Exists(py) {
		return Item{}, false
	}
	name := filepath.Base(dir)
	// ".venv" says nothing; the project it belongs to does.
	switch strings.ToLower(name) {
	case ".venv", "venv", "env", ".env", "virtualenv", "python":
		name = filepath.Base(filepath.Dir(dir))
	}
	it := Item{ID: "venv:" + short(dir), Kind: catalog.Runtime, Name: name, Version: venvVersion(dir), Source: "venv", Path: dir,
		When: modTime(filepath.Join(dir, "pyvenv.cfg")), Brand: "python", Blurb: "Python environment", Tags: "venv virtual environment python"}
	n := 0
	var size int64
	var notable []string
	site := filepath.Join(dir, "Lib", "site-packages")
	var infos []string
	for _, d := range subdirs(site) {
		if strings.HasSuffix(d, ".dist-info") {
			infos = append(infos, d)
			pkg, _, _ := strings.Cut(strings.TrimSuffix(d, ".dist-info"), "-")
			switch catalog.NormPip(pkg) {
			case "torch", "tensorflow", "transformers", "diffusers", "langchain", "crewai", "openai", "anthropic", "fastapi", "django", "flask", "ollama", "vllm", "unsloth", "comfyui":
				notable = append(notable, pkg)
			}
			n++
		}
	}
	for _, d := range infos {
		size += recordSize(filepath.Join(site, d, "RECORD"))
	}
	it.Size = size
	it.fact("Packages", strconv.Itoa(n))
	it.fact("Includes", joinSome(notable, 6))
	it.Tags += " " + strings.Join(notable, " ")
	it.x("python", py)
	it.x("dir", dir)
	return it, true
}

func comfyItem(dir string, when int64) Item {
	it := Item{ID: "comfy:" + short(dir), Name: "ComfyUI", Source: "folder", Path: dir, When: when}
	it.use(catalog.Get("comfyui"))
	if b := readSmall(filepath.Join(dir, "comfyui_version.py"), 64<<10); b != nil {
		it.Version = reDigits.FindString(string(b))
	}
	it.x("main", filepath.Join(dir, "main.py"))
	for _, p := range []string{
		filepath.Join(filepath.Dir(dir), "python_embeded", "python.exe"),
		filepath.Join(dir, ".venv", "Scripts", "python.exe"), filepath.Join(dir, "venv", "Scripts", "python.exe"),
		filepath.Join(filepath.Dir(dir), ".venv", "Scripts", "python.exe"), filepath.Join(filepath.Dir(dir), "venv", "Scripts", "python.exe"),
	} {
		if sys.Exists(p) {
			it.x("python", p)
			break
		}
	}
	return it
}
