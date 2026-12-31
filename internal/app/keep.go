package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"ximium/internal/catalog"
	"ximium/internal/scan"
	"ximium/internal/sys"
	"ximium/internal/tasks"
)

// Open WebUI saves chats and Langflow saves flows in their own program folder,
// where an uninstall takes them along, and so does an update that goes wrong.
// Ximium gives a fresh install a folder outside, and moves out what lies inside
// before it changes one.
type inside struct {
	name  string                             // what it is, for people
	files string                             // where it lies, below site-packages
	to    func(s *sys.System) string         // the folder outside for it
	env   func(dir string) map[string]string // makes the tool use that one
	set   []string                           // with one of these the person has chosen a place
}

var insides = map[string]inside{
	"open-webui": {
		name: "chats", files: "open_webui/data/*",
		to:  func(s *sys.System) string { return filepath.Join(s.Home, ".open-webui") }, // as its makers suggest
		env: func(dir string) map[string]string { return map[string]string{"DATA_DIR": dir} },
		set: []string{"DATA_DIR"},
	},
	"langflow": {
		name: "flows", files: "langflow/langflow*.db*", to: langflowDir, // next to its key and its settings
		env: func(string) map[string]string { return map[string]string{"LANGFLOW_SAVE_DB_IN_CONFIG_DIR": "true"} },
		set: []string{"LANGFLOW_SAVE_DB_IN_CONFIG_DIR", "LANGFLOW_DATABASE_URL"},
	},
}

func langflowDir(s *sys.System) string {
	switch {
	case s.Env("LANGFLOW_CONFIG_DIR") != "":
		return s.Env("LANGFLOW_CONFIG_DIR")
	case s.On("windows"):
		return filepath.Join(s.Local, "langflow", "langflow", "Cache")
	case s.On("darwin"):
		return filepath.Join(s.Home, "Library", "Caches", "langflow")
	case s.Env("XDG_CACHE_HOME") != "":
		return filepath.Join(s.Env("XDG_CACHE_HOME"), "langflow")
	}
	return filepath.Join(s.Home, ".cache", "langflow")
}

// made lists what somebody has made with the tool in a site-packages folder.
func (in inside) made(site string) []string {
	var out []string
	all, _ := filepath.Glob(filepath.Join(site, filepath.FromSlash(in.files)))
	for _, p := range all {
		if filepath.Base(p) != "readme.txt" { // came with the program
			out = append(out, p)
		}
	}
	return out
}

// siteOf is the site-packages folder of a Python tool.
func (a *App) siteOf(it *scan.Item) string {
	if it.Source == "pip" {
		return filepath.Dir(it.Path)
	}
	return a.Sys.PySite(it.Path)
}

// outside makes a tool that has nothing in its program folder yet save into the
// folder outside.
func (a *App) outside(it *scan.Item, env map[string]string) {
	in, ok := insides[it.Tool]
	if !ok || len(in.made(a.siteOf(it))) > 0 {
		return
	}
	for _, k := range in.set {
		if a.Sys.Env(k) != "" {
			return
		}
	}
	for k, v := range in.env(in.to(a.Sys)) {
		env[k] = v
	}
}

// keep moves what somebody made with a tool out of its program folder. back
// puts it in there again, and does nothing once the program is gone.
func (a *App) keep(r *tasks.Run, tool, site string) (back func(site string), err error) {
	in := insides[tool]
	var files []string
	if in.files != "" {
		files = in.made(site)
	}
	if len(files) == 0 {
		return func(string) {}, nil
	}
	dir, note := in.to(a.Sys), ". When Ximium starts "+catalog.Get(tool).Name+" again, it finds them there."
	for n := 2; holds(dir, files); n++ {
		dir, note = in.to(a.Sys)+"-"+strconv.Itoa(n), "."
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	r.Line("Moving its " + in.name + " from " + filepath.Dir(files[0]) + " to " + dir)
	if err := moveAll(files, dir); err != nil {
		return nil, fmt.Errorf("its %s could not be moved out of the program folder, so nothing was changed: %w", in.name, err)
	}
	r.Note("Your "+in.name+" are kept in "+dir+note, nil)
	return func(site string) {
		program, _, _ := strings.Cut(in.files, "/")
		into := filepath.Dir(filepath.Join(site, filepath.FromSlash(in.files)))
		if !sys.IsDir(filepath.Join(site, program)) || os.MkdirAll(into, 0o755) != nil || holds(into, files) {
			return
		}
		r.Line("Moving its " + in.name + " back")
		out := make([]string, len(files))
		for i, f := range files {
			out[i] = filepath.Join(dir, filepath.Base(f))
		}
		if moveAll(out, into) == nil {
			_ = os.Remove(dir) // only if it is empty
			r.Note("", nil)
		}
	}, nil
}

// moveAll moves files into a folder, all of them or none.
func moveAll(files []string, dir string) error {
	for i, f := range files {
		if err := move(f, filepath.Join(dir, filepath.Base(f))); err != nil {
			for _, f := range files[:i] {
				_ = move(filepath.Join(dir, filepath.Base(f)), f)
			}
			return err
		}
	}
	return nil
}

func holds(dir string, files []string) bool {
	for _, f := range files {
		if _, err := os.Lstat(filepath.Join(dir, filepath.Base(f))); err == nil {
			return true
		}
	}
	return false
}

// keeping wraps work on a Python tool, so that nothing somebody made is lost.
// It lies where it was before when the tool is still there afterwards.
func (a *App) keeping(it *scan.Item, work work) work {
	if _, ok := insides[it.Tool]; !ok {
		return work
	}
	return func(ctx context.Context, r *tasks.Run) error {
		back, err := a.keep(r, it.Tool, a.siteOf(it))
		if err != nil {
			return err
		}
		err = work(ctx, r)
		site := a.siteOf(it)
		if m := uvWay(it.Tool); !sys.IsDir(site) && it.Source == "uv" && m != nil { // see renew
			site = a.Sys.PySite(filepath.Join(filepath.Dir(it.Path), m.Pkg))
		}
		back(site)
		return err
	}
}

// renew installs a tool under the package that has its command by now, and then
// drops the old one: uv throws a tool away that has no command any more.
func (a *App) renew(it *scan.Item, m *catalog.Method) work {
	return func(ctx context.Context, r *tasks.Run) error {
		if err := a.uvInstall(ctx, r, *m, "--force"); err != nil {
			return err
		}
		if !sys.Exists(filepath.Join(it.Path, "uv-receipt.toml")) || !a.safeToDelete(it.Path) {
			return nil
		}
		return os.RemoveAll(it.Path)
	}
}

// uvWay is how uv installs a tool, or nil.
func uvWay(tool string) *catalog.Method {
	if t := catalog.Get(tool); t != nil {
		for _, m := range t.Install {
			if m.Via == "uv" {
				return &m
			}
		}
	}
	return nil
}

// move renames a file or folder, or copies it when it has to go to another
// drive.
func move(from, to string) error {
	err := os.Rename(from, to)
	var n syscall.Errno
	if err == nil || !errors.As(err, &n) || n != syscall.EXDEV && (runtime.GOOS != "windows" || n != 17) {
		return err
	}
	if err = copyAll(from, to); err != nil {
		_ = os.RemoveAll(to)
		return err
	}
	return os.RemoveAll(from)
}

func copyAll(from, to string) error {
	fi, err := os.Stat(from)
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return os.CopyFS(to, os.DirFS(from))
	}
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fi.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err = io.Copy(dst, src); err != nil {
		dst.Close()
		return err
	}
	return dst.Close()
}
