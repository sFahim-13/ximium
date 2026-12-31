package scan

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"ximium/internal/catalog"
	"ximium/internal/sys"
	"ximium/internal/walk"
)

// DriveScan is the saved outcome of looking through the drives.
type DriveScan struct {
	Hits  []walk.Hit `json:"hits"`
	Files int64      `json:"files"`
	Dirs  int64      `json:"dirs"`
	Ms    int64      `json:"ms"`
	At    int64      `json:"at"`
	Table bool       `json:"table"` // read from the file table, not by walking
	Asked bool       `json:"asked"` // by the person, see WalkDrives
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

// SaveDrives stores a drive scan for the "files" source to list. What an
// earlier one found on a drive that is unplugged now is kept until it is back.
func SaveDrives(s *sys.System, d DriveScan) error {
	old := LoadDrives(s)
	d.Rules, d.Asked = driveRules, d.Asked || old.Asked
	for _, h := range old.Hits {
		if !slices.ContainsFunc(s.DriveList(), func(v sys.Drive) bool { return sys.Under(h.Path, v.Root) }) {
			d.Hits = append(d.Hits, h)
		}
	}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return WriteFile(driveFile(s), b)
}

// WalkDrives looks through every fixed drive without admin rights. A Mac asks
// the person before a program may look into some folders, so those are left out
// until the person has started a search themselves.
func WalkDrives(ctx context.Context, s *sys.System, idle, asked bool) DriveScan {
	asked = asked || LoadDrives(s).Asked
	var roots, not []string
	for _, d := range s.DriveList() {
		if d.Fixed {
			in, out := begin(s, d.Root, asked)
			roots, not = append(roots, in...), append(not, out...)
		}
	}
	d := walkRoots(ctx, s, roots, not, idle)
	d.Asked = asked
	return d
}

// WalkRoot looks through one drive.
func WalkRoot(ctx context.Context, s *sys.System, root string) DriveScan {
	return walkRoots(ctx, s, []string{root}, nil, false)
}

func walkRoots(ctx context.Context, s *sys.System, roots, not []string, idle bool) DriveScan {
	start := time.Now()
	var st walk.Stats
	hits := walk.Walk(ctx, roots, append(not, knownStores(s)...), idle, &st)
	return DriveScan{Hits: hits, Files: st.Files.Load(), Dirs: st.Dirs.Load(), Ms: time.Since(start).Milliseconds(), At: time.Now().Unix()}
}

// What lies at the top of a Linux drive and belongs to the system.
var systemDirs = []string{"bin", "boot", "dev", "efi", "etc", "lib", "lib32", "lib64", "libx32", "lost+found", "proc", "run", "sbin", "snap", "sys", "sysroot", "ostree", "tmp", "usr", "var", "nix", "gnu"}

// begin says where to start on a drive, and what to leave out on the way.
func begin(s *sys.System, root string, asked bool) (in, not []string) {
	top := root == s.At("/")
	switch {
	case s.On("linux") && top:
		ents, _ := os.ReadDir(root)
		for _, e := range ents {
			if e.IsDir() && !slices.Contains(systemDirs, e.Name()) {
				in = append(in, filepath.Join(root, e.Name()))
			}
		}
		if !slices.ContainsFunc(in, func(d string) bool { return sys.Under(s.Home, d) }) { // /var/home/...
			in = append(in, s.Home)
		}
		not = s.Apart()
	case s.On("darwin") && top:
		lib := filepath.Join(s.Home, "Library")
		in = []string{s.Home, filepath.Join(lib, "Application Support"), s.At("/Users/Shared"), s.At("/opt")}
		not = append(s.Apart(), lib)
		if !asked {
			for _, d := range []string{"Desktop", "Documents", "Downloads"} {
				not = append(not, filepath.Join(s.Home, d))
			}
		}
	case s.On("darwin") && !asked:
	default:
		in = []string{root}
	}
	return in, not
}

// knownStores are folders whose contents have a source of their own, under
// their own name and under the one a link leads to.
func knownStores(s *sys.System) []string {
	hub := HFCache(s)
	out := append(LMStudioModels(s), OllamaModels(s), hub, UVTools(s), filepath.Join(s.DataDir))
	out = append(out, pipxDirs(s)...)
	if s.Unix() {
		out = append(out, s.Opt())
		if b := BrewPrefix(s); b != "" {
			out = append(out, b)
		}
	}
	ents, _ := os.ReadDir(hub)
	for _, e := range ents { // big ones are moved one by one
		if e.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			out = append(out, filepath.Join(hub, e.Name()))
		}
	}
	for _, d := range out {
		if real := sys.Real(d); !sys.Under(real, d) {
			out = append(out, real)
		}
	}
	return out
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
	var own []string // environments that do not lie in another one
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
			own = append(own, dir)
		case base == "comfyui_version.py":
			out = append(out, comfyItem(s, dir, h.When))
		default:
			for _, e := range envs {
				if sys.Under(h.Path, e) {
					continue next
				}
			}
			models = append(models, modelPath{h.Path, h.Size, h.When})
		}
	}
	out = append(out, venvItems(s, own)...)
	return append(out, modelItems(models, "file")...), nil
}

// venvNote is what the packages of an environment add up to. Asking every one
// of them takes seconds when Windows has not read them for a while, so the
// answer is kept until a package comes or goes.
type venvNote struct {
	At    int64    `json:"at"` // when that last happened
	N     int      `json:"n"`
	Size  int64    `json:"size"`
	Known []string `json:"known,omitempty"` // well-known ones among them
}

func venvItems(s *sys.System, dirs []string) []Item {
	file := filepath.Join(s.DataDir, "environments.json")
	had := map[string]venvNote{}
	readJSON(file, &had)
	notes := make([]venvNote, len(dirs))
	items := make([][]Item, len(dirs))
	each(len(dirs), func(i int) {
		notes[i] = had[dirs[i]]
		if it, ok := venvItem(s, dirs[i], &notes[i]); ok {
			items[i] = []Item{it}
		}
	})
	now := map[string]venvNote{}
	for i, d := range dirs {
		now[d] = notes[i]
	}
	if !reflect.DeepEqual(had, now) {
		if b, err := json.Marshal(now); err == nil {
			_ = WriteFile(file, b)
		}
	}
	return slices.Concat(items...)
}

func venvItem(s *sys.System, dir string, note *venvNote) (Item, bool) {
	py := filepath.Join(s.PyBin(dir), s.Exe("python"))
	if !sys.Exists(py) {
		return Item{}, false
	}
	it := Item{ID: "venv:" + short(dir), Kind: catalog.Runtime, Name: venvTitle(s, dir), Version: venvVersion(dir), Source: "venv", Path: dir,
		When: modTime(filepath.Join(dir, "pyvenv.cfg")), Brand: "python", Tags: "venv virtual environment python"}
	site := s.PySite(dir)
	if at := modMilli(site); at == 0 || at != note.At {
		*note = venvNote{At: at}
		for _, d := range subdirs(site) {
			if !strings.HasSuffix(d, ".dist-info") {
				continue
			}
			pkg, _, _ := strings.Cut(strings.TrimSuffix(d, ".dist-info"), "-")
			switch catalog.NormPip(pkg) {
			case "torch", "tensorflow", "transformers", "diffusers", "langchain", "crewai", "openai", "anthropic", "fastapi", "django", "flask", "ollama", "vllm", "unsloth", "comfyui":
				note.Known = append(note.Known, pkg)
			}
			note.N++
			note.Size += recordSize(filepath.Join(site, d, "RECORD"))
		}
	}
	it.Size = note.Size
	it.fact("Packages", strconv.Itoa(note.N))
	it.fact("Includes", joinSome(note.Known, 6))
	it.Tags += " " + strings.Join(note.Known, " ")
	it.x("python", py)
	it.x("dir", dir)
	return it, true
}

// venvTitle names an environment after what it belongs to: ".venv" says nothing,
// nor does the number a tool gave its folder.
func venvTitle(s *sys.System, dir string) string {
	for d := dir; d != filepath.Dir(d) && !sys.Under(s.Local, d) && !sys.Under(s.Roaming, d); d = filepath.Dir(d) {
		n := filepath.Base(d)
		switch l := strings.ToLower(n); l {
		case ".venv", "venv", "env", ".env", "envs", "virtualenv", "python", "environments", "generations", "pm-runtime", "installs", "install", "installation",
			"runtime", "runtimes", "project", "app", "home", "profile", "tools", "src", "backend", "server":
		default:
			if !reID.MatchString(l) {
				return n
			}
		}
	}
	return filepath.Base(dir)
}

// reID is a name that only a program could like.
var reID = regexp.MustCompile(`^[0-9a-f]{12,64}$|^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func comfyItem(s *sys.System, dir string, when int64) Item {
	it := Item{ID: "comfy:" + short(dir), Name: "ComfyUI", Source: "folder", Path: dir, When: when}
	it.use(catalog.Get("comfyui"))
	if b := readSmall(filepath.Join(dir, "comfyui_version.py"), 64<<10); b != nil {
		it.Version = reDigits.FindString(string(b))
	}
	it.x("main", filepath.Join(dir, "main.py"))
	tries := []string{filepath.Join(filepath.Dir(dir), "python_embeded", "python.exe")}
	for _, d := range []string{dir, filepath.Dir(dir)} {
		for _, n := range []string{".venv", "venv"} {
			tries = append(tries, filepath.Join(s.PyBin(filepath.Join(d, n)), s.Exe("python")))
		}
	}
	for _, p := range tries {
		if sys.Exists(p) {
			it.x("python", p)
			break
		}
	}
	return it
}
