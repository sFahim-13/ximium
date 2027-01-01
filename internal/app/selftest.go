package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"ximium/internal/live"
	"ximium/internal/proc"
	"ximium/internal/scan"
	"ximium/internal/shell"
	"ximium/internal/sys"
)

// SelfTest looks at this PC the way the window would and writes down what it
// sees. It starts nothing but a harmless echo and changes nothing.
func SelfTest(w io.Writer) int {
	bad := 0
	say := func(f string, a ...any) { fmt.Fprintf(w, f+"\n", a...) }
	check := func(ok bool, f string, a ...any) {
		mark := "ok  "
		if !ok {
			mark = "FAIL"
			bad++
		}
		say("%s %s", mark, fmt.Sprintf(f, a...))
	}
	s := sys.Current()
	s.RefreshEnv()
	a := New(s)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	say("Ximium %s", Version)
	for _, d := range s.DriveList() {
		say("drive %s %s fixed=%v %s free of %s", d.Root, d.FS, d.Fixed, bytesText(int64(d.Free)), bytesText(int64(d.Total)))
	}
	say("memory %s, graphics %+v", bytesText(int64(sys.Memory())), a.gpus)
	for i := range 2 {
		start := time.Now()
		a.Eng.Scan(ctx)
		say("scan %d: %d items in %d ms", i+1, len(a.Eng.Items()), time.Since(start).Milliseconds())
	}
	a.Eng.Scan(ctx, "files") // what the last drive search found
	for _, r := range a.Eng.Results() {
		check(r.Err == "", "%-28s %5d items %7.1f ms %s", r.Label, len(r.Items), r.Ms, r.Err)
	}

	ps, err := a.table.List()
	self := slices.ContainsFunc(ps, func(p proc.Proc) bool { return p.PID == os.Getpid() && p.Exe != "" })
	check(err == nil && self, "%d programs running (%v)", len(ps), err)
	named, args := 0, 0
	for _, p := range ps {
		if p.Exe != "" {
			named++
		}
		if len(p.Args) > 0 {
			args++
		}
	}
	check(named > len(ps)/4 && args > len(ps)/4, "%d with a path, %d with a command line", named, args)
	ls := proc.Listeners()
	owned := 0
	for _, l := range ls {
		if l.PID > 0 {
			owned++
		}
	}
	check(len(ls) == 0 || owned > 0, "%d open ports, %d with an owner", len(ls), owned)
	items := a.Eng.Items()
	now, others := live.Match(items, ps, ls, nil, s.SystemRoot, a.setPorts(), nil)
	for _, it := range items {
		if st := now[it.ID]; st != nil {
			say("     running: %s %s pid %d ports %v %s", it.Name, it.Version, st.PID, st.Ports, st.URL)
		}
	}
	for _, o := range others {
		say("     other server: %s ports %v %s", o.Name, o.Ports, o.Path)
	}

	echo, wait, count := []string{s.SystemRoot + `\System32\cmd.exe`, "/c", "echo", "hello"}, s.SystemRoot+`\System32\ping.exe`, "-n"
	if s.Unix() {
		echo, wait, count = []string{"/bin/sh", "-c", "echo hello"}, "/bin/sh", ""
	}
	for _, console := range []bool{false, true} {
		var out []string
		err = proc.Run(ctx, proc.Job{Exe: echo[0], Args: echo[1:], Console: console, Line: func(l string, _ bool) { out = append(out, l) }})
		check(err == nil && strings.Contains(strings.Join(out, "|"), "hello"), "runs a command (console %v): %q %v", console, out, err)
	}
	pinged := []string{count, "20", "127.0.0.1"}
	if s.Unix() {
		pinged = []string{"-c", "echo 127.0.0.1; sleep 20; echo late"}
	}
	pid, err := proc.Start(proc.Spec{Exe: wait, Args: pinged, Env: s.Environ(nil), Log: a.file("logs/selftest.log")})
	check(err == nil, "starts a background program (%v)", err)
	if err == nil {
		time.Sleep(500 * time.Millisecond)
		err = proc.Ask(pid)
		time.Sleep(500 * time.Millisecond)
		ps, _ = a.table.List()
		left := proc.Tree(ps, pid)
		check(err == nil && len(left) == 0, "it ends when it is asked to (%v, %d left)", err, len(left))
		for _, p := range left {
			_ = proc.Kill(p)
		}
		check(strings.Contains(tail(a.file("logs/selftest.log"), 1<<16), "127.0.0.1"), "its output is in the log")
		_ = os.Remove(a.file("logs/selftest.log"))
	}

	icons, tried, slow := 0, 0, 0
	for _, it := range items {
		if it.Icon && it.X["icon"] != "" && tried < 60 {
			tried++
			p, n := splitIcon(it.X["icon"])
			if b, err := shell.Icon(p, n, 48); err == nil && len(b) > 100 {
				icons++
			} else if errors.Is(err, shell.ErrSlow) {
				slow++ // some virtual Macs draw none, not even for the Finder
			} else {
				say("     no icon: %s (%s)", it.Name, it.X["icon"])
			}
		}
	}
	check(tried == slow || icons > (tried-slow)/2, "%d of %d program icons, %d without an answer", icons, tried, slow)
	if s.Unix() {
		_, packages := a.distroTool()
		say("     packages of the system: %s, Homebrew: %s, more places to search: %v", packages, a.brew(), a.shops())
		say("     shell %s, PATH %s", os.Getenv("SHELL"), s.Env("PATH"))
	} else {
		check(a.winget() != "", "winget: %s", a.winget())
	}
	if w, err := a.workflows(); err == nil {
		say("     n8n workflows: %d", len(w))
	} else {
		say("     n8n workflows: %v", err)
	}
	if !s.Unix() {
		junction(ctx, s, check, say)
	}
	start := time.Now()
	twice := compare(ctx, items, copyFile{})
	say("     models kept more than once: %d, compared in %d ms", len(twice.Groups), time.Since(start).Milliseconds())
	for _, g := range twice.Groups {
		for i, id := range g {
			it, _ := a.Eng.Find(id)
			say("       %d  %-40s %9s  %s", i+1, it.Name, bytesText(it.Size), it.Path)
		}
	}
	say("     node %s, npm prefix in use: %s, uv %s, ollama %s at %s", s.Which("node"), a.npmPrefix(), a.uv(), a.ollamaExe(), a.ollamaURL())
	b, _ := json.Marshal(a.boot())
	say("     first screen: %s of data", bytesText(int64(len(b))))

	say("")
	sort.SliceStable(items, func(i, j int) bool { return items[i].Kind+items[i].Source < items[j].Kind+items[j].Source })
	for _, it := range items {
		more := ""
		if it.Dep {
			more = " (dependency)"
		}
		for _, k := range []string{"pkg", "regname"} { // as it is called by its installer
			if n := it.X[k]; n != "" && n != it.Name {
				more += " = " + n + " "
			}
		}
		say("%-8s %-12s %-44s %-18s %9s  %s%s  [%s]", it.Kind, it.Source, it.Name, it.Version, bytesText(it.Size), it.Tool, more, strings.Join(it.Can, " "))
	}
	say("")
	say("%d problems", bad)
	return min(bad, 1)
}

// junction checks that Ximium sees through the links people leave behind when
// they move a folder to another drive. It works on a folder made for this.
func junction(ctx context.Context, s *sys.System, check func(bool, string, ...any), say func(string, ...any)) {
	tmp, err := os.MkdirTemp("", "ximium-check")
	if err != nil {
		return
	}
	defer os.RemoveAll(tmp)
	real, link := filepath.Join(tmp, "real"), filepath.Join(tmp, "link")
	file := filepath.Join(real, "model.gguf")
	_ = os.Mkdir(real, 0o755)
	_ = os.WriteFile(file, []byte("GGUF"), 0o644)
	if err := proc.Run(ctx, proc.Job{Exe: s.SystemRoot + `\System32\cmd.exe`, Args: []string{"/c", "mklink", "/J", link, real}}); err != nil || !sys.Exists(link) {
		say("     no junction could be made (%v)", err)
		return
	}
	n := 0
	scan.FilesIn(link, func(string, fs.DirEntry) { n++ })
	check(sys.SamePath(sys.Real(link), sys.Real(real)) && n == 1, "sees through a junction (%d file, %s)", n, sys.Real(link))
	err = os.Remove(link)
	check(err == nil && !sys.Exists(link) && sys.Exists(file), "removes a junction and leaves its files (%v)", err)
}
