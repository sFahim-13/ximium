package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"ximium/internal/catalog"
	"ximium/internal/docker"
	"ximium/internal/proc"
	"ximium/internal/scan"
	"ximium/internal/shell"
	"ximium/internal/sys"
	"ximium/internal/tasks"
)

// act does one thing with one item. The window can only ask for things the
// scanner said are possible.
func (a *App) act(id, action, dir string) (any, error) {
	if strings.HasPrefix(id, "proc:") {
		if action != "stop" {
			return nil, errors.New("only stopping is possible here")
		}
		return nil, a.stopOther(id)
	}
	it, err := a.find(id)
	if err != nil {
		return nil, err
	}
	need := action
	switch action {
	case "restart":
		need = "start"
	case "stop":
		if a.state(id) != nil {
			need = "" // whatever runs can be stopped
		}
	case "unload":
		need = "run"
	case "backup":
		need = "start"
	}
	if need != "" && !slices.Contains(it.Can, need) {
		return nil, errors.New("that is not possible with this item")
	}
	switch action {
	case "start":
		return nil, a.startItem(&it)
	case "stop":
		return nil, a.stopItem(&it)
	case "restart":
		return nil, a.restart(&it)
	case "launch":
		return nil, a.launch(&it)
	case "terminal":
		return nil, a.openTerminal(&it, dir)
	case "reveal":
		return nil, shell.Reveal(it.Path)
	case "web":
		if !strings.HasPrefix(it.Web, "https://") && !strings.HasPrefix(it.Web, "http://") {
			return nil, errors.New("it has no web page")
		}
		return nil, shell.Open(it.Web)
	case "config":
		return nil, a.openConfig(&it)
	case "settings":
		return nil, shell.Open("ms-settings:appsfeatures")
	case "run":
		return nil, a.runModel(&it)
	case "unload":
		return nil, a.unload(it.X["model"])
	case "backup":
		return a.backupN8n(&it)
	case "update":
		return a.update(&it)
	case "uninstall", "delete":
		return a.remove(&it)
	}
	return nil, errors.New("Ximium does not know that action")
}

func (a *App) launch(it *scan.Item) error {
	if a.Sys.Unix() {
		return a.unixLaunch(it)
	}
	if it.Source == "store" {
		return shell.Open(`shell:AppsFolder\` + it.X["aumid"])
	}
	var env map[string]string
	if a.hold() && it.Kind == catalog.Service {
		env = gpuOff
	}
	exe := it.X["exe"]
	if shell.Console(exe) {
		env, note := a.quiet()
		return shell.Terminal(a.Sys.Home, env, note, []string{exe})
	}
	return shell.Launch(exe, a.Sys.Environ(env))
}

func (a *App) openConfig(it *scan.Item) error {
	if it.Source == "mcp" {
		return shell.Reveal(it.X["config"])
	}
	t := catalog.Get(it.Tool)
	if t != nil {
		for _, c := range t.Config {
			if p := filepath.Join(a.Sys.Home, filepath.FromSlash(c)); sys.Exists(p) {
				return shell.Reveal(p)
			}
		}
	}
	return errors.New("it has no settings folder yet. It appears once the tool has run")
}

func (a *App) task(it *scan.Item, kind, title string, run func(context.Context, *tasks.Run) error) tasks.Task {
	src := sourceOf(it)
	return a.Tasks.Add(tasks.Spec{Kind: kind, Title: title, Item: it.ID, Tool: it.Tool, Lane: "install", Run: func(ctx context.Context, r *tasks.Run) error {
		a.Sys.RefreshEnv()
		err := run(ctx, r)
		a.Sys.RefreshEnv()
		a.Eng.Scan(a.ctx, src...)
		a.wake()
		if err == nil && kind == "update" {
			a.recheck(it.ID)
		}
		return err
	}})
}

// paused stops an item that is running, does the work, and starts it again.
// Windows locks the files of running programs, so replacing them would fail,
// and elsewhere the old version would go on running without its files.
func (a *App) paused(r *tasks.Run, it *scan.Item, again bool, work func() error) error {
	st := a.state(it.ID)
	if st == nil || len(st.Procs) == 0 || distroSource[it.Source] { // the system looks after its own services
		return work()
	}
	r.Step("Stopping %s", it.Name)
	a.setPending(it.ID, &pending{state: "stopping", since: time.Now()})
	err := a.end(it, st.Procs)
	a.setPending(it.ID, nil)
	if err != nil {
		return fmt.Errorf("%s has to stop first, but did not: %w", it.Name, err)
	}
	a.look(a.ctx)
	err = work()
	t := catalog.Get(it.Tool)
	if again && t != nil && t.Run != nil && slices.Contains(it.Can, "start") {
		a.Eng.Scan(a.ctx, sourceOf(it)...)
		r.Step("Starting %s again", it.Name)
		now := *it
		if fresh, ok := a.Eng.Find(it.ID); ok {
			now = fresh
		}
		if e := a.startItem(&now); e != nil && err == nil {
			r.Line(e.Error())
			r.Note(it.Name+" is updated but did not start again: "+e.Error(), nil)
		}
	}
	return err
}

func (a *App) update(it *scan.Item) (tasks.Task, error) {
	pkg := it.X["pkg"]
	var run func(ctx context.Context, r *tasks.Run) error
	env := func() []string { return a.Sys.Environ(map[string]string{"NO_COLOR": "1"}) }
	tool := func(exe string, args ...string) func(ctx context.Context, r *tasks.Run) error {
		return func(ctx context.Context, r *tasks.Run) error {
			p := a.Sys.Which(exe)
			if p == "" {
				return fmt.Errorf("%s is not on this PC any more", exe)
			}
			return r.Exec(ctx, proc.Job{Exe: p, Args: args, Env: env(), Dir: a.Sys.Home}, nil)
		}
	}
	switch it.Source {
	case "npm", "pnpm", "bun", "yarn", "volta":
		if err := check(reNpmName, pkg); err != nil {
			return tasks.Task{}, err
		}
		switch it.Source {
		case "npm":
			run = func(ctx context.Context, r *tasks.Run) error {
				var scripts []string
				if t := catalog.Npm(pkg); t != nil && len(t.Install) > 0 && t.Install[0].Via == "npm" { // the same on every system
					scripts = t.Install[0].Scripts
				}
				return a.npmInstall(ctx, r, pkg, a.prefixArg(it), scripts)
			}
		case "yarn":
			run = tool("yarn", "global", "upgrade", pkg, "--latest")
		case "volta":
			run = tool("volta", "install", pkg+"@latest")
		default:
			run = tool(it.Source, "add", "-g", pkg+"@latest")
		}
	case "uv":
		if err := check(rePyName, pkg); err != nil {
			return tasks.Task{}, err
		}
		run = func(ctx context.Context, r *tasks.Run) error { return a.uvRun(ctx, r, "tool", "upgrade", pkg) }
		if m := uvWay(it.Tool); m != nil && m.With != "" && catalog.NormPip(pkg) == catalog.NormPip(m.With) {
			run = a.renew(it, m)
		}
	case "pipx":
		if err := check(rePyName, pkg); err != nil {
			return tasks.Task{}, err
		}
		run = tool("pipx", "upgrade", pkg)
	case "pip":
		if err := check(rePyName, pkg); err != nil {
			return tasks.Task{}, err
		}
		run = func(ctx context.Context, r *tasks.Run) error { return a.pip(ctx, r, it, "install", "--upgrade", pkg) }
	case "ollama":
		return a.pull(it.X["model"])
	case "windows":
		id := a.wingetID(it.ID)
		if id == "" {
			return tasks.Task{}, errors.New("winget has no update for this program")
		}
		run = func(ctx context.Context, r *tasks.Run) error {
			return a.wingetRun(ctx, r, it.Name, "upgrade", "--id", id, "-e", "--source", "winget", "--accept-package-agreements", "--accept-source-agreements", "--silent", "--disable-interactivity")
		}
	case "standalone":
		if it.X["script"] != "" {
			run, _ = a.unixUpdate(it)
			break
		}
		run = func(ctx context.Context, r *tasks.Run) error {
			return r.Exec(ctx, proc.Job{Exe: it.X["exe"], Args: strings.Fields(it.X["selfupdate"]), Env: env(), Dir: a.Sys.Home}, nil)
		}
	case "scoop":
		if err := check(reExtension, pkg); err != nil {
			return tasks.Task{}, err
		}
		run = tool("scoop", "update", pkg)
	case "dotnet":
		if err := check(reExtension, pkg); err != nil {
			return tasks.Task{}, err
		}
		run = tool("dotnet", "tool", "update", "--global", pkg)
	default:
		var err error
		if run, err = a.unixUpdate(it); err != nil {
			return tasks.Task{}, errors.New("Ximium cannot update this kind of install")
		}
	}
	if pySource[it.Source] {
		run = a.keeping(it, run)
	}
	return a.task(it, "update", it.Name, func(ctx context.Context, r *tasks.Run) error {
		return a.paused(r, it, true, func() error {
			r.Step("Updating %s", it.Name)
			return run(ctx, r)
		})
	}), nil
}

// prefixArg names the folder an npm package lives under when it is not the
// one npm would pick by itself.
func (a *App) prefixArg(it *scan.Item) string {
	p := it.X["prefix"]
	if p == "" || sys.SamePath(p, scan.NpmPrefix(a.Sys)) {
		return ""
	}
	return p
}

func (a *App) pip(ctx context.Context, r *tasks.Run, it *scan.Item, args ...string) error {
	last := ""
	cmd := append([]string{"-m", "pip", "--disable-pip-version-check", "--no-input", "--no-color"}, args[0])
	if it.X["managed"] != "" { // the distribution wants to be asked for packages, but this one came from pip
		cmd = append(cmd, "--break-system-packages")
	}
	if it.X["user"] != "" && args[0] == "install" {
		cmd = append(cmd, "--user")
	}
	cmd = append(cmd, args[1:]...)
	see := func(l string) bool {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "Downloading ") || strings.HasPrefix(t, "Collecting ") {
			r.Detail(t)
		}
		if m, ok := strings.CutPrefix(t, "ERROR: "); ok {
			last = m
		}
		return false
	}
	var err error
	if it.X["root"] != "" {
		err = a.asRoot(ctx, r, "This copy belongs to the system, which asks for your password", see, append([]string{it.X["python"]}, cmd...)...)
	} else {
		err = r.Exec(ctx, proc.Job{Exe: it.X["python"], Args: cmd, Env: a.Sys.Environ(map[string]string{"PYTHONUTF8": "1", "PIP_PROGRESS_BAR": "off"}), Dir: a.Sys.Home}, see)
	}
	if err != nil && last != "" && ctx.Err() == nil {
		return errors.New(last)
	}
	return err
}

// remove uninstalls or deletes an item. The window has asked by now.
func (a *App) remove(it *scan.Item) (tasks.Task, error) {
	pkg := it.X["pkg"]
	tool := func(exe string, args ...string) func(ctx context.Context, r *tasks.Run) error {
		return func(ctx context.Context, r *tasks.Run) error {
			p := a.Sys.Which(exe)
			if p == "" {
				return fmt.Errorf("%s is not on this PC any more", exe)
			}
			return r.Exec(ctx, proc.Job{Exe: p, Args: args, Env: a.Sys.Environ(map[string]string{"NO_COLOR": "1"}), Dir: a.Sys.Home}, nil)
		}
	}
	quick := func(f func(ctx context.Context) error) (tasks.Task, error) {
		return a.Tasks.Add(tasks.Spec{Kind: "delete", Title: it.Name, Item: it.ID, Lane: "files", Run: func(ctx context.Context, r *tasks.Run) error {
			r.Step("Deleting %s", it.Name)
			err := f(ctx)
			a.Eng.Scan(a.ctx, sourceOf(it)...)
			return err
		}}), nil
	}
	var run func(ctx context.Context, r *tasks.Run) error
	switch it.Source {
	case "npm", "pnpm", "bun", "yarn", "volta":
		if err := check(reNpmName, pkg); err != nil {
			return tasks.Task{}, err
		}
		switch it.Source {
		case "npm":
			run = func(ctx context.Context, r *tasks.Run) error {
				node, cli, _, err := a.npm()
				if err != nil {
					return err
				}
				args := []string{cli, "uninstall", "--global", pkg, "--no-fund", "--no-audit", "--no-progress", "--no-update-notifier"}
				if p := a.prefixArg(it); p != "" {
					args = append(args, "--prefix", p)
				}
				return a.npmExec(ctx, r, node, args, a.Sys.Unix() && !sys.Writable(filepath.Dir(it.Path)), nil)
			}
		case "yarn":
			run = tool("yarn", "global", "remove", pkg)
		case "volta":
			run = tool("volta", "uninstall", pkg)
		default:
			run = tool(it.Source, "remove", "-g", pkg)
		}
	case "uv", "pipx", "pip":
		if err := check(rePyName, pkg); err != nil {
			return tasks.Task{}, err
		}
		switch it.Source {
		case "uv":
			run = func(ctx context.Context, r *tasks.Run) error { return a.uvRun(ctx, r, "tool", "uninstall", pkg) }
		case "pipx":
			run = tool("pipx", "uninstall", pkg)
		default:
			run = func(ctx context.Context, r *tasks.Run) error { return a.pip(ctx, r, it, "uninstall", "--yes", pkg) }
		}
	case "uv-python":
		if !rePython.MatchString(pkg) {
			return tasks.Task{}, errors.New("its name looks wrong")
		}
		run = func(ctx context.Context, r *tasks.Run) error {
			if g := a.pythonGoes(it); g.Stop != "" {
				return errors.New(g.Stop)
			}
			return a.uvRun(ctx, r, "python", "uninstall", pkg)
		}
	case "windows", "python.org":
		run = func(ctx context.Context, r *tasks.Run) error { return a.uninstallProgram(ctx, r, it) }
	case "standalone":
		// Claude Code puts itself into two places. Settings and chats lie elsewhere.
		dir := it.X["own"]
		if dir == "" || !a.safeToDelete(dir) {
			return tasks.Task{}, errors.New("Ximium cannot remove this kind of install")
		}
		run = func(ctx context.Context, r *tasks.Run) error {
			r.Line("Removing " + it.Path + " and " + dir)
			return recycle(it.Path, dir)
		}
	case "store":
		run = func(ctx context.Context, r *tasks.Run) error {
			full := it.X["fullname"]
			if reUnsafe.MatchString(full) {
				return errors.New("its package name looks wrong")
			}
			ps := filepath.Join(a.Sys.SystemRoot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
			return r.Exec(ctx, proc.Job{Exe: ps, Args: []string{"-NoProfile", "-NonInteractive", "-Command", "Remove-AppxPackage -Package '" + full + "' -ErrorAction Stop"}, Env: a.Sys.Environ(nil)}, nil)
		}
	case "extension":
		if err := check(reExtension, it.X["ext"]); err != nil {
			return tasks.Task{}, err
		}
		run = tool(it.X["editor"], "--uninstall-extension", it.X["ext"])
	case "cargo":
		if err := check(reExtension, pkg); err != nil {
			return tasks.Task{}, err
		}
		run = tool("cargo", "uninstall", pkg)
	case "scoop":
		if err := check(reExtension, pkg); err != nil {
			return tasks.Task{}, err
		}
		run = tool("scoop", "uninstall", pkg)
	case "dotnet":
		if err := check(reExtension, pkg); err != nil {
			return tasks.Task{}, err
		}
		run = tool("dotnet", "tool", "uninstall", "--global", pkg)
	case "ollama":
		return quick(func(ctx context.Context) error { return a.deleteModel(ctx, it.X["model"]) })
	case "lmstudio", "file":
		var files []string
		_ = json.Unmarshal([]byte(it.X["files"]), &files)
		if len(files) == 0 {
			return tasks.Task{}, errGone
		}
		return quick(func(context.Context) error {
			err := recycle(files...)
			if err == nil && it.Source == "lmstudio" {
				a.pruneEmpty(filepath.Dir(files[0]))
			}
			return err
		})
	case "huggingface", "venv":
		dir := it.X["dir"]
		if !a.safeToDelete(dir) {
			return tasks.Task{}, errors.New("Ximium will not delete that folder")
		}
		return quick(func(context.Context) error { return recycle(dir) })
	case "container":
		return quick(func(ctx context.Context) error {
			_ = docker.Stop(ctx, it.X["container"])
			return dockerErr2(docker.Remove(ctx, it.X["container"]))
		})
	case "image":
		return quick(func(ctx context.Context) error { return dockerErr2(docker.RemoveImage(ctx, it.X["image"])) })
	default:
		var err error
		if run, err = a.unixRemove(it); err != nil {
			return tasks.Task{}, errors.New("Ximium cannot remove this kind of install")
		}
	}
	if pySource[it.Source] {
		run = a.keeping(it, run)
	}
	return a.task(it, "uninstall", it.Name, func(ctx context.Context, r *tasks.Run) error {
		return a.paused(r, it, false, func() error {
			r.Step("Uninstalling %s", it.Name)
			return run(ctx, r)
		})
	}), nil
}

// Tools in Python that manage themselves in folders of their own.
var pySource = map[string]bool{"uv": true, "pipx": true, "pip": true}

// The folders uv keeps its copies of Python in, such as
// cpython-3.13.18-linux-x86_64-gnu.
var rePython = regexp.MustCompile(`^cpython-[0-9][0-9a-z.+_-]*$`)

// pythonGoes finds out who runs with a copy of Python that uv manages.
func (a *App) pythonGoes(py *scan.Item) Goes {
	g := Goes{Also: []string{}}
	var users []string
	for _, it := range a.Eng.Items() {
		dir := it.Path
		switch it.Source {
		case "uv", "pipx":
		case "venv":
			dir = it.X["dir"]
		default:
			continue
		}
		if home := scan.VenvHome(dir); home != "" && sys.Under(sys.Real(home), sys.Real(py.Path)) {
			users = append(users, it.Name)
		}
	}
	if len(users) > 0 {
		slices.Sort(users)
		g.Stop = some(users) + map[bool]string{true: " runs", false: " run"}[len(users) == 1] + " with this Python and would stop working"
	}
	return g
}

func some(names []string) string {
	if len(names) > 4 {
		return strings.Join(names[:3], ", ") + " and " + strconv.Itoa(len(names)-3) + " others"
	}
	if len(names) > 1 {
		return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	}
	return strings.Join(names, "")
}

func dockerErr2(err error) error {
	if err == nil {
		return nil
	}
	return dockerErr(err)
}

// recycle moves things to the Recycle Bin. A folder that was moved to another
// drive goes from there, and so does the link it left behind. Of a linked file
// only the link goes: the file belongs to another tool.
func recycle(paths ...string) error {
	var real, links []string
	for _, p := range paths {
		at := filepath.Join(sys.Real(filepath.Dir(p)), filepath.Base(p))
		if to := sys.Real(at); !sys.SamePath(to, at) {
			links = append(links, at)
			if !sys.IsDir(to) {
				continue
			}
			at = to
		}
		real = append(real, at)
	}
	if err := shell.Recycle(real...); err != nil {
		return err
	}
	for _, l := range links {
		if err := os.Remove(l); err != nil {
			return err
		}
	}
	return nil
}

// safeToDelete refuses anything that is not clearly one item's own folder.
func (a *App) safeToDelete(dir string) bool {
	if real := sys.Real(dir); filepath.IsAbs(dir) && !sys.SamePath(real, dir) && !a.safeToDelete(real) {
		return false
	}
	if !filepath.IsAbs(dir) || !sys.IsDir(dir) || strings.Count(filepath.ToSlash(filepath.Clean(dir)), "/") < 2 {
		return false
	}
	s := a.Sys
	for _, p := range []string{s.Home, s.Roaming, s.Local, s.ProgramData, s.ProgramFiles, s.ProgramFiles86, s.SystemRoot, scan.HFCache(s), scan.OllamaModels(s), s.DataDir} {
		if p != "" && sys.Under(p, dir) { // the folder contains something important
			return false
		}
	}
	if s.Unix() {
		for _, p := range []string{"/bin", "/boot", "/dev", "/etc", "/lib", "/proc", "/run", "/sbin", "/snap", "/sys", "/usr", "/var", "/System", "/Library", "/Applications"} {
			if sys.Under(dir, s.At(p)) {
				return false
			}
		}
		return true
	}
	return !sys.Under(dir, s.SystemRoot)
}

// pruneEmpty removes the model and publisher folders LM Studio leaves behind.
func (a *App) pruneEmpty(dir string) {
	for _, root := range scan.LMStudioModels(a.Sys) {
		for d := dir; sys.Under(d, root) && !sys.SamePath(d, root); d = filepath.Dir(d) {
			if os.Remove(d) != nil { // refuses folders that hold anything
				break
			}
		}
	}
}

// uninstallProgram runs the uninstaller a program registered with Windows.
func (a *App) uninstallProgram(ctx context.Context, r *tasks.Run, it *scan.Item) error {
	if m := rePortable.FindStringSubmatch(it.X["uninstall"]); m != nil {
		return a.removePortable(ctx, r, it, m[1])
	}
	exe, args := "", ""
	switch {
	case it.X["msi"] != "":
		exe, args = "msiexec.exe", "/x "+it.X["msi"]+" /passive /norestart"
	case it.X["quiet"] != "":
		exe, args = shell.SplitCommand(it.X["quiet"], sys.Exists)
	case it.X["uninstall"] != "":
		exe, args = shell.SplitCommand(it.X["uninstall"], sys.Exists)
		if strings.HasPrefix(strings.ToLower(filepath.Base(exe)), "msiexec") {
			args = strings.Replace(strings.Replace(args, "/I", "/X", 1), "/i", "/X", 1) + " /passive /norestart"
		}
	default:
		return errors.New("this program did not register an uninstaller")
	}
	r.Line("> " + exe + " " + args)
	r.Detail("Its own uninstaller is running · Windows may ask for permission")
	code, err := shell.Run(ctx, exe, args, false, false)
	if err != nil {
		return err
	}
	r.Line(fmt.Sprintf("The uninstaller ended with code %d", code))
	switch code {
	case 1602, 1223:
		return errors.New("the uninstaller was cancelled")
	case 1618:
		return errors.New("another installer is running. Wait for it to finish and try again")
	}
	// Many uninstallers copy themselves elsewhere and leave at once, so look
	// at the result rather than the exit code.
	for start := time.Now(); ; {
		if !scan.Registered(a.Sys, it) {
			return nil
		}
		if time.Since(start) > 2*time.Minute || time.Since(start) > 8*time.Second && !a.uninstallerRunning() {
			return fmt.Errorf("%s is still installed. Its uninstaller was closed or did not finish", it.Name)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(700 * time.Millisecond):
		}
	}
}

// rePortable is the command that winget registers for programs that it only
// unpacked, such as Codex or Goose.
var rePortable = regexp.MustCompile(`(?i)^"?winget(?:\.exe)?"? uninstall --product-code "?([\w.+-]+)"?$`)

// removePortable gives winget the answers it would ask for in a window of its
// own: yes to the terms of its sources, and yes to a program that has changed
// its own files, as those that update themselves do.
func (a *App) removePortable(ctx context.Context, r *tasks.Run, it *scan.Item, code string) error {
	args := []string{"uninstall", "--product-code", code, "--accept-source-agreements", "--silent", "--disable-interactivity", "--force"}
	if strings.HasSuffix(strings.ToLower(code), "_microsoft.winget.source_8wekyb3d8bbwe") {
		args = append(args, "--source", "winget") // no need to ask the Store
	}
	if err := a.wingetRun(ctx, r, it.Name, args...); err != nil {
		return err
	}
	if scan.Registered(a.Sys, it) {
		return fmt.Errorf("%s is still installed", it.Name)
	}
	return nil
}

// uninstallerRunning looks for the usual second stages of uninstallers.
func (a *App) uninstallerRunning() bool {
	ps, _ := a.table.List()
	for _, p := range ps {
		n := strings.ToLower(p.Name)
		if strings.HasPrefix(n, "unins") || strings.HasPrefix(n, "_iu") || strings.HasPrefix(n, "au_") || strings.HasPrefix(n, "un_") || strings.Contains(n, "uninstall") {
			return true
		}
	}
	return false
}
