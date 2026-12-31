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
	"strings"
	"time"

	"ximium/internal/catalog"
	"ximium/internal/docker"
	"ximium/internal/proc"
	"ximium/internal/scan"
	"ximium/internal/shell"
	"ximium/internal/sys"
	"ximium/internal/tasks"
	"ximium/internal/ver"
	"ximium/internal/winget"
)

// Names that reach a command line must look like names. Everything the window
// sends is checked against these before it is used.
var (
	reNpmName    = regexp.MustCompile(`^(@[a-z0-9~][a-z0-9._~-]*/)?[a-z0-9~][a-z0-9._~-]*$`)
	rePyName     = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?$`)
	reWingetID   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_-]{1,127}$`)
	reModelName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,200}(:[A-Za-z0-9._-]{1,80})?$`)
	reExtension  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	reVersionArg = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]*$`)
)

func check(re *regexp.Regexp, s string) error {
	if !re.MatchString(s) || strings.Contains(s, "..") {
		return fmt.Errorf("%q is not a valid name", s)
	}
	return nil
}

// Plan is what an install will do, for the person to agree to when it is more
// than it seems.
type Plan struct {
	Steps []string `json:"steps"`
	Ask   bool     `json:"ask"`
	Stop  string   `json:"stop,omitempty"` // why it cannot be done
}

func (a *App) plan(t *catalog.Tool) Plan {
	if len(t.Install) == 0 {
		return Plan{Stop: t.Name + " has to be installed from its own site"}
	}
	a.Sys.RefreshEnv()
	m := t.Install[0]
	var p Plan
	noWinget := a.winget() == ""
	need := func(what string) {
		p.Steps = append(p.Steps, "Install "+what)
		p.Ask = true
		if noWinget {
			p.Stop = needWinget
		}
	}
	switch m.Via {
	case "winget":
		if noWinget {
			p.Stop = needWinget
		}
	case "npm":
		node := a.Sys.Which("node")
		if node == "" {
			need("Node.js, which " + t.Name + " runs on")
		} else if v := a.nodeVersion(node); v != "" && !ver.Satisfies(v, m.Node) {
			if by := a.managedNode(node); by != "" {
				p.Stop = fmt.Sprintf("%s needs Node.js %s. This PC uses %s through %s. Switch to a newer one there and try again.", t.Name, plainRange(m.Node), v, by)
				break
			}
			need(fmt.Sprintf("a newer Node.js: %s needs %s and this PC has %s. Other npm tools will use the new one too", t.Name, plainRange(m.Node), v))
		}
	case "uv":
		if a.uv() == "" {
			need("uv, which keeps " + t.Name + " and its Python apart from the rest of the PC")
		}
	case "docker":
		if !docker.Up(a.ctx) {
			if a.dockerDesktop() == "" {
				need("Docker Desktop. It is large, asks for administrator rights and usually needs a restart")
			} else {
				p.Steps = append(p.Steps, "Start Docker Desktop")
			}
		}
	}
	p.Steps = append(p.Steps, "Install "+t.Name)
	return p
}

const needWinget = `This needs winget, which comes with "App Installer" from the Microsoft Store. Install or update that and try again.`

// managedNode names the version manager a node.exe belongs to.
func (a *App) managedNode(node string) string {
	real := sys.Real(node)
	for _, p := range []string{strings.ToLower(node), strings.ToLower(real)} {
		for _, n := range []string{"nvm", "fnm", "volta", "scoop"} {
			if strings.Contains(p, string(filepath.Separator)+n+string(filepath.Separator)) || strings.Contains(p, n+"4w") {
				return n
			}
		}
	}
	return ""
}

func (a *App) nodeVersion(node string) string {
	v := scan.FileVersion(node)
	if v == "" {
		v = a.askVersion(a.ctx, node, "--version")
	}
	return v
}

func (a *App) winget() string {
	if p := filepath.Join(a.Sys.Local, "Microsoft", "WindowsApps", "winget.exe"); lexists(p) {
		return p
	}
	return a.Sys.Which("winget")
}

func lexists(p string) bool { _, err := os.Lstat(p); return err == nil }

func (a *App) uv() string {
	if p := a.Sys.Which("uv"); p != "" {
		return p
	}
	for _, d := range []string{filepath.Join(a.Sys.Home, ".local", "bin"), filepath.Join(a.Sys.Home, ".cargo", "bin"), filepath.Join(a.Sys.Local, "Microsoft", "WinGet", "Links")} {
		if p := filepath.Join(d, "uv.exe"); sys.Exists(p) {
			return p
		}
	}
	return ""
}

func (a *App) dockerDesktop() string {
	for _, it := range a.Eng.Items() {
		if it.Tool == "docker" && it.X["exe"] != "" {
			return it.X["exe"]
		}
	}
	if p := filepath.Join(a.Sys.ProgramFiles, "Docker", "Docker", "Docker Desktop.exe"); sys.Exists(p) {
		return p
	}
	return ""
}

// install queues a tool from the catalogue.
func (a *App) install(t *catalog.Tool) (tasks.Task, error) {
	if len(t.Install) == 0 {
		return tasks.Task{}, errors.New(t.Name + " has to be installed from its own site")
	}
	m := t.Install[0]
	return a.Tasks.Add(tasks.Spec{Kind: "install", Title: t.Name, Tool: t.ID, Lane: "install", Run: func(ctx context.Context, r *tasks.Run) error {
		a.Sys.RefreshEnv()
		var err error
		switch m.Via {
		case "winget":
			r.Step("Asking winget for %s", t.Name)
			err = a.wingetRun(ctx, r, t.Name, "install", "--id", m.Pkg, "-e", "--source", "winget", "--accept-package-agreements", "--accept-source-agreements", "--silent", "--disable-interactivity")
		case "npm":
			if err = a.needNode(ctx, r, m.Node); err == nil {
				r.Step("Installing %s", t.Name)
				err = a.npmInstall(ctx, r, m.Pkg, "", m.Scripts)
			}
		case "uv":
			if err = a.needUV(ctx, r); err == nil {
				r.Step("Installing %s", t.Name)
				args := []string{"tool", "install", m.Pkg}
				if m.Python != "" {
					args = append(args, "--python", m.Python)
				}
				err = a.uvRun(ctx, r, args...)
			}
		case "docker":
			err = a.dockerInstall(ctx, r, t, m)
		default:
			err = errors.New("Ximium cannot install this")
		}
		a.Sys.RefreshEnv()
		a.Eng.Scan(a.ctx)
		a.wake()
		if err != nil {
			return err
		}
		for _, it := range a.Eng.Items() {
			if it.Tool == t.ID && it.Source != "extension" {
				r.Item(it.ID)
				return nil
			}
		}
		if m.Via == "winget" {
			return nil // some installers finish on their own a moment later
		}
		return errors.New("the installer finished, but " + t.Name + " is nowhere to be found. The log may say why")
	}}), nil
}

// installPackage queues something found by searching.
func (a *App) installPackage(via, name string) (tasks.Task, error) {
	var run func(context.Context, *tasks.Run) error
	switch via {
	case "winget":
		if err := check(reWingetID, name); err != nil {
			return tasks.Task{}, err
		}
		run = func(ctx context.Context, r *tasks.Run) error {
			r.Step("Asking winget for %s", name)
			return a.wingetRun(ctx, r, name, "install", "--id", name, "-e", "--source", "winget", "--accept-package-agreements", "--accept-source-agreements", "--silent", "--disable-interactivity")
		}
	case "npm":
		if err := check(reNpmName, name); err != nil {
			return tasks.Task{}, err
		}
		run = func(ctx context.Context, r *tasks.Run) error {
			if err := a.needNode(ctx, r, ">=20"); err != nil {
				return err
			}
			r.Step("Installing %s", name)
			return a.npmInstall(ctx, r, name, "", nil)
		}
	case "uv":
		if err := check(rePyName, name); err != nil {
			return tasks.Task{}, err
		}
		run = func(ctx context.Context, r *tasks.Run) error {
			if err := a.needUV(ctx, r); err != nil {
				return err
			}
			r.Step("Installing %s", name)
			return a.uvRun(ctx, r, "tool", "install", name)
		}
	case "ollama":
		return a.pull(name)
	default:
		return tasks.Task{}, errors.New("Ximium cannot install this")
	}
	return a.Tasks.Add(tasks.Spec{Kind: "install", Title: name, Lane: "install", Run: func(ctx context.Context, r *tasks.Run) error {
		a.Sys.RefreshEnv()
		err := run(ctx, r)
		a.Sys.RefreshEnv()
		a.Eng.Scan(a.ctx)
		a.wake()
		if err == nil && via != "winget" { // winget does not say what it is called in the list
			for _, it := range a.Eng.Items() {
				if it.Source == via && it.X["pkg"] == name {
					r.Item(it.ID)
				}
			}
		}
		return err
	}}), nil
}

// allowScripts repeats an npm install with its set-up steps allowed.
func (a *App) allowScripts(pkg string, scripts []string) (tasks.Task, error) {
	if err := check(reNpmName, pkg); err != nil {
		return tasks.Task{}, err
	}
	for _, s := range scripts {
		if err := check(reNpmName, s); err != nil {
			return tasks.Task{}, err
		}
	}
	return a.Tasks.Add(tasks.Spec{Kind: "install", Title: pkg, Lane: "install", Run: func(ctx context.Context, r *tasks.Run) error {
		r.Step("Running the set-up steps of %s", pkg)
		err := a.npmInstall(ctx, r, pkg, "", scripts)
		a.Eng.Scan(a.ctx, "npm")
		return err
	}}), nil
}

func (a *App) needNode(ctx context.Context, r *tasks.Run, want string) error {
	node := a.Sys.Which("node")
	if node != "" {
		v := a.nodeVersion(node)
		if v == "" || want == "" || ver.Satisfies(v, want) {
			return nil
		}
		if by := a.managedNode(node); by != "" {
			return fmt.Errorf("this needs Node.js %s, and %s has %s selected. Switch to a newer one there and try again", plainRange(want), by, v)
		}
		r.Step("Updating Node.js")
	} else {
		r.Step("Installing Node.js")
	}
	if err := a.wingetRun(ctx, r, "Node.js", "install", "--id", "OpenJS.NodeJS.LTS", "-e", "--source", "winget", "--accept-package-agreements", "--accept-source-agreements", "--silent", "--disable-interactivity"); err != nil {
		return fmt.Errorf("Node.js could not be installed: %w", err)
	}
	a.Sys.RefreshEnv()
	if node = a.Sys.Which("node"); node == "" {
		return errors.New("Node.js was installed but Windows does not find it yet. Restart Ximium and try again")
	}
	if v := a.nodeVersion(node); v != "" && want != "" && !ver.Satisfies(v, want) {
		return fmt.Errorf("this needs Node.js %s, and %s is still first in line. Remove the older one and try again", plainRange(want), v)
	}
	return nil
}

func (a *App) needUV(ctx context.Context, r *tasks.Run) error {
	if a.uv() != "" {
		return nil
	}
	r.Step("Installing uv")
	if err := a.wingetRun(ctx, r, "uv", "install", "--id", "astral-sh.uv", "-e", "--source", "winget", "--accept-package-agreements", "--accept-source-agreements", "--silent", "--disable-interactivity"); err != nil {
		return fmt.Errorf("uv could not be installed: %w", err)
	}
	a.Sys.RefreshEnv()
	if a.uv() == "" {
		return errors.New("uv was installed but Windows does not find it yet. Restart Ximium and try again")
	}
	return nil
}

// wingetRun runs winget and explains what went wrong when it does.
func (a *App) wingetRun(ctx context.Context, r *tasks.Run, name string, args ...string) error {
	exe := a.winget()
	if exe == "" {
		return errors.New(needWinget)
	}
	r.Detail("Looking up " + name)
	phase := 0
	err := r.Exec(ctx, proc.Job{Exe: exe, Args: args, Env: a.Sys.Environ(nil), Dir: a.Sys.Home, Console: true}, func(l string) bool {
		if f, text, ok := tasks.ParseProgress(l); ok && strings.Contains(text, "/") {
			phase = 1
			if f >= 1 {
				phase = 2
			}
			r.Progress(f)
			r.Detail("Downloading " + name + " · " + strings.Join(strings.Fields(text), " "))
			return true
		}
		if phase == 2 && strings.TrimSpace(l) != "" && !strings.ContainsAny(l, "█▒") {
			phase = 3
			r.Progress(-1)
			r.Detail("Installing " + name + " · Windows may ask for permission")
		}
		return false
	})
	return wingetErr(err)
}

func wingetErr(err error) error {
	var e *proc.ExitError
	if !errors.As(err, &e) {
		return err
	}
	if winget.Fine(e.Code) {
		return nil
	}
	if s := winget.Explain(e.Code); s != "" {
		return errors.New(s)
	}
	switch e.Code {
	case 1602, 1223: // MSI and Windows: cancelled by the person
		return errors.New("the installer was cancelled")
	case 1618:
		return errors.New("another installer is running. Wait for it to finish and try again")
	}
	return err
}

func (a *App) npmPrefix() string { return scan.NpmPrefix(a.Sys) }

// npm finds the npm program itself. Running it through node directly avoids
// npm.cmd, which adds a layer that swallows signals and quoting.
func (a *App) npm() (node, cli, version string, err error) {
	node = a.Sys.Which("node")
	if node == "" {
		return "", "", "", errors.New("Node.js is not installed")
	}
	for _, d := range []string{scan.NpmPrefix(a.Sys), filepath.Dir(node)} {
		dir := filepath.Join(d, "node_modules", "npm")
		cli = filepath.Join(dir, "bin", "npm-cli.js")
		if sys.Exists(cli) {
			var p struct{ Version string }
			if b, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
				_ = json.Unmarshal(b, &p)
			}
			return node, cli, p.Version, nil
		}
	}
	return "", "", "", errors.New("Node.js is here, but npm is not. Reinstalling Node.js fixes that")
}

var reHeld = regexp.MustCompile(`^npm warn install-scripts\s+((?:@[^/\s]+/)?[^@\s]+)@\S+ \(`)

// npmInstall installs the latest version of a global package. prefix is the
// folder an existing copy lives under.
func (a *App) npmInstall(ctx context.Context, r *tasks.Run, pkg, prefix string, scripts []string) error {
	node, cli, v, err := a.npm()
	if err != nil {
		return err
	}
	args := []string{cli, "install", "--global", pkg + "@latest", "--no-fund", "--no-audit", "--no-progress", "--no-update-notifier", "--loglevel=http"}
	if prefix != "" {
		args = append(args, "--prefix", prefix)
	}
	if len(scripts) > 0 && ver.Compare(v, "11.16.0") >= 0 {
		args = append(args, "--allow-scripts="+strings.Join(scripts, ","))
	}
	var held []string
	n := 0
	err = a.npmExec(ctx, r, node, args, func(l string) bool {
		if m := reHeld.FindStringSubmatch(l); m != nil {
			held = append(held, m[1])
		}
		if strings.HasPrefix(l, "npm http ") {
			n++
			if n%5 == 0 {
				r.Detail(fmt.Sprintf("Downloading %s · %d parts so far", pkg, n))
			}
			return true
		}
		if strings.HasPrefix(l, "added ") || strings.HasPrefix(l, "changed ") {
			r.Detail("Finishing")
		}
		return false
	})
	if err != nil {
		return err
	}
	if len(held) > 0 {
		slices.Sort(held)
		held = slices.Compact(held)
		r.Note("npm held back a set-up step of "+strings.Join(held, ", ")+". Many tools work without it; run it only if you trust them.",
			&tasks.Fix{Label: "Run set-up steps", Method: "install.scripts", Args: map[string]any{"pkg": pkg, "scripts": held}})
	}
	return nil
}

// npmExec runs npm and turns its usual complaints into plain language.
func (a *App) npmExec(ctx context.Context, r *tasks.Run, node string, args []string, watch func(string) bool) error {
	var code, reason string
	env := map[string]string{"NO_COLOR": "1", "PATH": filepath.Dir(node) + string(os.PathListSeparator) + a.Sys.Env("PATH")}
	err := r.Exec(ctx, proc.Job{Exe: node, Args: args, Env: a.Sys.Environ(env), Dir: a.Sys.Home}, func(l string) bool {
		if c, ok := strings.CutPrefix(l, "npm error code "); ok {
			code = strings.TrimSpace(c)
		} else if m, ok := strings.CutPrefix(l, "npm error "); ok && reason == "" && !strings.HasPrefix(m, "errno") && !strings.HasPrefix(m, "syscall") && !strings.HasPrefix(m, "path") {
			reason = strings.TrimSpace(m)
		}
		return watch != nil && watch(l)
	})
	if err == nil || ctx.Err() != nil {
		return err
	}
	switch code {
	case "EPERM", "EBUSY", "EACCES":
		return errors.New("a file is in use or protected. Close anything that is using it and try again")
	case "E404":
		return errors.New("npm has no package with that name")
	case "ENOSPC":
		return errors.New("there is not enough free space on the drive")
	case "ENOTFOUND", "ETIMEDOUT", "ECONNRESET", "ECONNREFUSED", "EAI_AGAIN", "ERR_SOCKET_TIMEOUT":
		return errors.New("npm could not reach the internet. Check the connection and try again")
	case "EBADENGINE":
		return errors.New("it needs a different version of Node.js")
	}
	if reason != "" {
		return fmt.Errorf("npm: %s", reason)
	}
	return err
}

func (a *App) uvRun(ctx context.Context, r *tasks.Run, args ...string) error {
	uv := a.uv()
	if uv == "" {
		return errors.New("uv is not installed")
	}
	last := ""
	err := r.Exec(ctx, proc.Job{Exe: uv, Args: args, Env: a.Sys.Environ(map[string]string{"NO_COLOR": "1", "UV_NO_PROGRESS": "1"}), Dir: a.Sys.Home}, func(l string) bool {
		t := strings.TrimSpace(l)
		if w, _, _ := strings.Cut(t, " "); w == "Downloading" || w == "Building" || w == "Resolved" || w == "Prepared" || w == "Installed" {
			r.Detail(t)
		}
		if m, ok := strings.CutPrefix(t, "error: "); ok {
			last = m
		} else if strings.HasPrefix(t, "×") && last == "" {
			last = strings.TrimSpace(strings.TrimPrefix(t, "×"))
		}
		return false
	})
	if err == nil && len(args) > 1 && args[1] == "install" {
		bin := filepath.Join(a.Sys.Home, ".local", "bin")
		if !slices.ContainsFunc(a.Sys.PathDirs(), func(d string) bool { return sys.SamePath(d, bin) }) {
			_ = r.Exec(ctx, proc.Job{Exe: uv, Args: []string{"tool", "update-shell"}, Env: a.Sys.Environ(nil), Dir: a.Sys.Home}, nil)
		}
	}
	if err != nil && last != "" && ctx.Err() == nil {
		return errors.New(last)
	}
	return err
}

func (a *App) dockerInstall(ctx context.Context, r *tasks.Run, t *catalog.Tool, m catalog.Method) error {
	if !docker.Up(ctx) {
		if a.dockerDesktop() == "" {
			r.Step("Installing Docker Desktop")
			if err := a.wingetRun(ctx, r, "Docker Desktop", "install", "--id", "Docker.DockerDesktop", "-e", "--source", "winget", "--accept-package-agreements", "--accept-source-agreements", "--silent", "--disable-interactivity"); err != nil {
				return fmt.Errorf("Docker Desktop could not be installed: %w", err)
			}
			a.Eng.Scan(a.ctx, "programs")
		}
		r.Step("Starting Docker Desktop")
		exe := a.dockerDesktop()
		if exe == "" {
			return errors.New("Docker Desktop is installed, but needs a restart of Windows first")
		}
		if err := shell.Launch(exe, a.Sys.Environ(nil)); err != nil {
			return err
		}
		for start := time.Now(); !docker.Up(ctx); {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if time.Since(start) > 3*time.Minute {
				return errors.New("Docker Desktop did not come up. Open it once to finish its set-up, restart Windows if it asks, and try again")
			}
			time.Sleep(time.Second)
		}
	}
	r.Step("Downloading %s", t.Name)
	if err := docker.Pull(ctx, m.Pkg, func(f float64, line string) {
		if f >= 0 {
			r.Progress(f)
		}
		if line != "" {
			r.Line(line)
		}
	}); err != nil {
		return dockerErr(err)
	}
	r.Step("Starting %s", t.Name)
	id, err := docker.Create(ctx, docker.Spec{Name: t.ID, Image: m.Pkg, Ports: m.Docker.Ports, Volumes: m.Docker.Volumes, Env: m.Docker.Env})
	if err != nil {
		if strings.Contains(err.Error(), "already in use") {
			return fmt.Errorf("there is already a container called %s", t.ID)
		}
		return dockerErr(err)
	}
	if err := docker.Start(ctx, id); err != nil {
		_ = docker.Remove(a.ctx, id)
		if strings.Contains(err.Error(), "port is already allocated") || strings.Contains(err.Error(), "ports are not available") {
			return errors.New("its port is already used by another program")
		}
		return dockerErr(err)
	}
	return nil
}
