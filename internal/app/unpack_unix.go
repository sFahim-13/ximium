//go:build !windows

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ximium/internal/catalog"
	"ximium/internal/fetch"
	"ximium/internal/proc"
	"ximium/internal/scan"
	"ximium/internal/shell"
	"ximium/internal/sys"
	"ximium/internal/tasks"
)

// getFile downloads a file, checks it, and returns where it is. The folder it
// lies in is the task's own.
func (a *App) getFile(ctx context.Context, r *tasks.Run, name string, d download) (file string, clean func(), err error) {
	if err := os.MkdirAll(a.file("downloads"), 0o755); err != nil {
		return "", nil, err
	}
	tmp, err := os.MkdirTemp(a.file("downloads"), "get-")
	if err != nil {
		return "", nil, err
	}
	clean = func() { _ = os.RemoveAll(tmp) }
	r.Step("Downloading %s %s", name, d.version)
	r.Line("> " + d.url)
	file = filepath.Join(tmp, "file")
	var speed meter
	var short error
	dctx, stop := context.WithCancel(ctx)
	defer stop()
	asked := false
	sum := d.sum
	if sum == "" && d.app {
		sum = fetch.Unchecked // macOS checks who signed it, see putApp
	}
	err = fetch.File(dctx, big, d.url, sum, file, func(done, total int64) {
		if total <= 0 {
			r.Detail("Downloading " + name + " · " + bytesText(done))
			return
		}
		if !asked {
			asked = true
			if free := a.freeSpace(tmp); free > 0 && uint64(total)*3 > free {
				short = fmt.Errorf("%s needs about %s while it is installed, and the drive has %s free", name, bytesText(total*3), bytesText(int64(free)))
				stop()
				return
			}
		}
		r.Progress(float64(done) / float64(total))
		r.Detail("Downloading " + name + " · " + speed.text(done, total))
	})
	if short != nil {
		err = short
	}
	if err != nil {
		clean()
		return "", nil, err
	}
	if d.sum != "" {
		r.Line("Its SHA-256 sum is right: " + d.sum)
	}
	return file, clean, nil
}

func isImage(name string) bool { return strings.HasSuffix(strings.ToLower(name), ".appimage") }

func isArchive(name string) bool {
	for _, e := range []string{".zip", ".tgz", ".tar.gz", ".tar.zst", ".tar.bz2"} {
		if strings.HasSuffix(strings.ToLower(name), e) {
			return true
		}
	}
	return false
}

// putTool downloads a tool and puts it in its place: an app of a Mac among the
// others, anything else into a folder of its own.
func (a *App) putTool(ctx context.Context, r *tasks.Run, t *catalog.Tool, m catalog.Method) error {
	r.Step("Looking for the newest %s", t.Name)
	d, err := a.lookUp(ctx, t, m)
	if err != nil {
		return err
	}
	if d.app {
		return a.putApp(ctx, r, t, d)
	}
	if d.sum == "" {
		return errors.New("its maker published no checksum, so the download could not be checked")
	}
	file, clean, err := a.getFile(ctx, r, t.Name, d)
	if err != nil {
		return err
	}
	defer clean()
	r.Step("Unpacking %s", t.Name)
	dir := filepath.Join(filepath.Dir(file), t.ID)
	switch {
	case isImage(d.file):
		err = a.openImage(ctx, file, dir)
	case isArchive(d.file):
		err = fetch.Unpack(ctx, file, d.file, dir)
	case t.ID == "claude-code":
		// It is one program that puts itself in place and stays up to date.
		if err := os.Chmod(file, 0o755); err != nil {
			return err
		}
		r.Step("Installing %s", t.Name)
		if err := r.Exec(ctx, proc.Job{Exe: file, Args: []string{"install"}, Dir: a.Sys.Home, Env: a.Sys.Environ(map[string]string{"NO_COLOR": "1"})}, nil); err != nil {
			return err
		}
		return a.onPath(r, "claude")
	default:
		return errors.New("Ximium does not know how to unpack " + d.file)
	}
	if err != nil {
		return err
	}
	return a.moveIn(ctx, r, t, d, dir)
}

// openImage takes an AppImage apart. That way it starts without FUSE, which
// newer systems no longer have.
func (a *App) openImage(ctx context.Context, file, dir string) error {
	if err := os.Chmod(file, 0o755); err != nil {
		return err
	}
	work := filepath.Dir(file)
	last := ""
	if err := proc.Run(ctx, proc.Job{Exe: file, Args: []string{"--appimage-extract"}, Dir: work, Env: a.Sys.Environ(nil), Line: func(l string, _ bool) { last = l }}); err != nil {
		if last != "" && ctx.Err() == nil {
			return fmt.Errorf("it could not be unpacked: %s", last)
		}
		return err
	}
	_ = os.Remove(file)
	return os.Rename(filepath.Join(work, "squashfs-root"), dir)
}

// Programs with a window that are not simply called like their command, and
// where their picture is.
var windows = map[string]struct{ exe, icon, class string }{
	"vscode": {"code", "resources/app/resources/linux/code.png", "Code"},
}

// moveIn moves an unpacked tool to where it stays, with a command or an entry
// in the menu, and notes down what it did.
func (a *App) moveIn(ctx context.Context, r *tasks.Run, t *catalog.Tool, d download, dir string) error {
	rec := scan.Receipt{Tool: t.ID, Version: d.version, When: time.Now().Unix()}
	app := t.Run != nil && t.Run.App
	final := filepath.Join(a.Sys.Opt(), t.ID)
	var entry menuEntry
	if app {
		var err error
		if entry, err = readEntry(dir, t); err != nil {
			return err
		}
		rec.Exe, rec.Args, rec.Icon = entry.exe, entry.args, entry.icon
		if err := a.allowSandbox(ctx, r, t, dir); err != nil {
			return err
		}
	}
	links := map[string]string{} // command -> program below the folder
	for _, c := range t.Commands() {
		if p := findProgram(dir, c); p != "" {
			links[c] = p
			if rec.Exe == "" {
				rec.Exe = p
			}
		}
	}
	if rec.Exe == "" {
		return fmt.Errorf("the download holds no program called %s", strings.Join(t.Commands(), " or "))
	}
	r.Step("Installing %s", t.Name)
	old := filepath.Join(a.Sys.Opt(), t.ID)
	var had scan.Receipt
	if b, err := os.ReadFile(filepath.Join(old, scan.ReceiptName)); err == nil {
		_ = json.Unmarshal(b, &had)
	}
	if err := swapIn(dir, final); err != nil {
		return err
	}
	var skipped []string
	for c, p := range links {
		at, ok := a.link(filepath.Join(final, p), c)
		if ok {
			rec.Links = append(rec.Links, at)
		} else {
			skipped = append(skipped, at)
		}
	}
	if app {
		at, err := a.writeEntry(ctx, t, entry, final)
		if err != nil {
			return err
		}
		rec.Links = append(rec.Links, at)
	}
	slices.Sort(rec.Links)
	for _, l := range had.Links { // a command that the new version no longer has
		if !slices.Contains(rec.Links, l) {
			a.unlink(l)
		}
	}
	b, _ := json.MarshalIndent(rec, "", "  ")
	if err := scan.WriteFile(filepath.Join(final, scan.ReceiptName), b); err != nil {
		return err
	}
	if len(skipped) > 0 {
		r.Note(strings.Join(skipped, " and ")+" was there before and was left alone, so a terminal keeps using that one.", nil)
	}
	if len(links) == 0 {
		return nil
	}
	for c := range links {
		return a.onPath(r, c)
	}
	return nil
}

// swapIn puts a new folder in the place of an old one.
func swapIn(dir, final string) error {
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return err
	}
	old := final + ".old"
	_ = os.RemoveAll(old)
	if _, err := os.Lstat(final); err == nil {
		if err := os.Rename(final, old); err != nil {
			return err
		}
	}
	if err := os.Rename(dir, final); err != nil {
		_ = os.Rename(old, final)
		return err
	}
	_ = os.RemoveAll(old)
	return nil
}

// findProgram looks for a program by name, in the usual places first.
func findProgram(dir, name string) string {
	runs := func(p string) bool {
		st, err := os.Stat(p)
		return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
	}
	for _, p := range []string{"bin/" + name, name, "usr/bin/" + name} {
		if runs(filepath.Join(dir, p)) {
			return p
		}
	}
	best := ""
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		if d.IsDir() {
			if strings.Count(rel, "/") >= 7 || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		// Editors keep the program for terminals in resources/app/bin.
		if d.Name() == name && runs(p) && (filepath.Base(filepath.Dir(p)) == "bin" || strings.Count(rel, "/") <= 1) && (best == "" || len(rel) < len(best)) {
			best = rel
		}
		return nil
	})
	return best
}

// link gives a program a command in ~/.local/bin. What somebody else put there
// stays.
func (a *App) link(to, name string) (at string, ok bool) {
	at = filepath.Join(a.Sys.Bin(), name)
	if _, err := os.Lstat(at); err == nil {
		was, err := os.Readlink(at)
		if err != nil || !sys.Under(was, a.Sys.Opt()) && sys.Exists(at) {
			return at, false
		}
		_ = os.Remove(at)
	}
	if os.MkdirAll(a.Sys.Bin(), 0o755) != nil {
		return at, false
	}
	return at, os.Symlink(to, at) == nil
}

// unlink removes a command or menu entry that Ximium made.
func (a *App) unlink(at string) {
	was, err := os.Readlink(at)
	entry := filepath.Dir(at) == a.menuFolder() && strings.HasPrefix(filepath.Base(at), "ximium-")
	if entry || err == nil && filepath.Dir(at) == a.Sys.Bin() && sys.Under(was, a.Sys.Opt()) {
		_ = os.Remove(at)
	}
}

// removeTool takes away what Ximium unpacked.
func (a *App) removeTool(_ context.Context, r *tasks.Run, it *scan.Item) error {
	dir := filepath.Join(a.Sys.Opt(), it.X["ximium"])
	var rec scan.Receipt
	b, err := os.ReadFile(filepath.Join(dir, scan.ReceiptName))
	if err != nil || json.Unmarshal(b, &rec) != nil || rec.Tool != it.X["ximium"] || catalog.Get(rec.Tool) == nil {
		return errGone
	}
	for _, l := range rec.Links {
		r.Line("Removing " + l)
		a.unlink(l)
	}
	r.Line("Removing " + dir)
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	a.menuChanged()
	return nil
}

// onPath makes sure that a new terminal window finds a command.
func (a *App) onPath(r *tasks.Run, cmd string) error {
	if !a.Sys.Here() {
		return nil
	}
	a.Sys.RefreshEnv()
	if a.Sys.TerminalFinds(cmd) {
		return nil
	}
	file, err := a.Sys.AddToPath()
	what := "the command " + cmd
	if cmd == "" {
		what = "its command"
	}
	if err != nil {
		r.Note("Add "+a.Sys.Bin()+" to PATH to use "+what+" in a terminal. Ximium could not do it: "+err.Error(), nil)
		return nil
	}
	r.Line("Added " + a.Sys.Bin() + " to PATH in " + file)
	r.Note("Terminal windows that are open already do not know "+what+" yet. New ones do.", nil)
	a.Sys.RefreshEnv()
	return nil
}

// installNode unpacks Node.js. Its npm gets another folder for global tools,
// because this one is replaced as a whole when a new version comes.
func (a *App) installNode(ctx context.Context, r *tasks.Run, want string) error {
	r.Step("Looking for the newest Node.js")
	d, err := a.fromNode(ctx, want)
	if err != nil {
		return err
	}
	file, clean, err := a.getFile(ctx, r, "Node.js", d)
	if err != nil {
		return err
	}
	defer clean()
	r.Step("Installing Node.js")
	dir := filepath.Join(filepath.Dir(file), "node")
	if err := fetch.Unpack(ctx, file, d.file, dir); err != nil {
		return err
	}
	if err := a.nodeRuns(ctx, r, filepath.Join(dir, "bin", "node")); err != nil {
		return err
	}
	npm := filepath.Join(dir, "lib", "node_modules", "npm")
	if err := os.WriteFile(filepath.Join(npm, "npmrc"), []byte("prefix="+filepath.Join(a.Sys.Home, ".local")+"\n"), 0o644); err != nil {
		return err
	}
	final := filepath.Join(a.Sys.Opt(), "node")
	if err := swapIn(dir, final); err != nil {
		return err
	}
	rec := scan.Receipt{Tool: "node", Version: d.version, Exe: "bin/node", When: time.Now().Unix()}
	for _, c := range []string{"node", "npm", "npx"} {
		if at, ok := a.link(filepath.Join(final, "bin", c), c); ok {
			rec.Links = append(rec.Links, at)
		}
	}
	b, _ := json.MarshalIndent(rec, "", "  ")
	if err := scan.WriteFile(filepath.Join(final, scan.ReceiptName), b); err != nil {
		return err
	}
	return a.onPath(r, "node")
}

// nodeRuns tries a new Node.js. Since version 25 it needs a small library that
// not every Linux system brings along.
func (a *App) nodeRuns(ctx context.Context, r *tasks.Run, node string) error {
	if !a.Sys.On("linux") {
		return nil
	}
	said, err := a.said(ctx, node, "--version")
	if err == nil || !strings.Contains(said, "libatomic") {
		return nil
	}
	name := a.named("libatomic1 libatomic libatomic")
	if a.Sys.Which("zypper") != "" {
		name = []string{"libatomic1"}
	}
	r.Step("Installing libatomic, which Node.js needs")
	if err := a.distroRun(ctx, r, "install", name...); err != nil {
		return fmt.Errorf("Node.js needs the package %s of your system: %w", strings.Join(append(name, "libatomic1")[:1], ""), err)
	}
	return nil
}

// menuEntry is how a program with a window starts from the menu.
type menuEntry struct {
	exe, icon, class, mime string
	args                   []string
}

func (a *App) menuFolder() string { return filepath.Join(a.Sys.Local, "applications") }

// readEntry takes over what a program's own menu entry says.
func readEntry(dir string, t *catalog.Tool) (menuEntry, error) {
	var e menuEntry
	image := sys.Exists(filepath.Join(dir, "AppRun"))
	name := ""
	for _, p := range []string{"*.desktop", "share/applications/*.desktop", "usr/share/applications/*.desktop"} {
		if all, _ := filepath.Glob(filepath.Join(dir, p)); len(all) > 0 {
			keys, cmd := scan.DesktopEntry(all[0])
			name, e.class, e.mime = keys["Icon"], keys["StartupWMClass"], keys["MimeType"]
			for _, w := range cmd[min(1, len(cmd)):] {
				if w != "--no-sandbox" {
					e.args = append(e.args, w)
				}
			}
			break
		}
	}
	w := windows[t.ID]
	switch {
	case image:
		e.exe = "AppRun"
	case w.exe != "":
		e.exe, e.icon, e.class = w.exe, w.icon, w.class
	default:
		for _, c := range t.Commands() {
			if e.exe == "" {
				e.exe = findProgram(dir, c)
			}
		}
	}
	if e.exe == "" || !sys.Exists(filepath.Join(dir, e.exe)) {
		return e, errors.New("the download holds no program with a window")
	}
	if name != "" && e.icon == "" {
		var tries []string
		for _, n := range []string{"512x512", "256x256", "1024x1024", "192x192", "128x128", "scalable", "0x0", "64x64"} {
			for _, top := range []string{"usr/share", "share"} {
				for _, ending := range []string{".png", ".svg"} {
					tries = append(tries, filepath.Join(top, "icons/hicolor", n, "apps", name+ending))
				}
			}
		}
		for _, p := range append(tries, name+".png", name+".svg", ".DirIcon") {
			if st, err := os.Stat(filepath.Join(dir, p)); err == nil && st.Size() > 0 && !st.IsDir() {
				e.icon = p
				break
			}
		}
	}
	return e, nil
}

// quoteExec writes a word for an Exec line.
func quoteExec(s string) string {
	s = strings.ReplaceAll(s, "%", "%%")
	if !strings.ContainsAny(s, " \t\n\"'\\><~|&;$*?#()`") {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", "$", `\\$`).Replace(s) + `"`
}

// writeEntry puts a program into the menu of the desktop.
func (a *App) writeEntry(ctx context.Context, t *catalog.Tool, e menuEntry, final string) (string, error) {
	line := quoteExec(filepath.Join(final, e.exe))
	for _, w := range e.args {
		line += " " + quoteExec(w)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[Desktop Entry]\nType=Application\nName=%s\nComment=%s\nExec=%s %%U\nTerminal=false\n", t.Name, catalog.Words("linux", t.Blurb), line)
	if e.icon != "" {
		fmt.Fprintf(&b, "Icon=%s\n", filepath.Join(final, e.icon))
	}
	if e.class != "" {
		fmt.Fprintf(&b, "StartupWMClass=%s\n", e.class)
	}
	cat := "Development;"
	if t.Kind == catalog.Service {
		cat = "Utility;"
	}
	b.WriteString("Categories=" + cat + "\n")
	// Signing in happens in the browser, which hands over through an address
	// of the program's own kind.
	var schemes []string
	for _, m := range strings.Split(e.mime, ";") {
		if strings.HasPrefix(m, "x-scheme-handler/") {
			schemes = append(schemes, m)
		}
	}
	if t.ID == "vscode" {
		schemes = []string{"x-scheme-handler/vscode"}
	}
	if len(schemes) > 0 {
		b.WriteString("MimeType=" + strings.Join(schemes, ";") + ";\n")
	}
	at := filepath.Join(a.menuFolder(), "ximium-"+t.ID+".desktop")
	if err := scan.WriteFile(at, []byte(b.String())); err != nil {
		return "", err
	}
	a.menuChanged()
	if xdg := a.Sys.Which("xdg-mime"); xdg != "" && a.Sys.Here() {
		for _, s := range schemes {
			_ = proc.Run(ctx, proc.Job{Exe: xdg, Args: []string{"default", filepath.Base(at), s}, Env: a.Sys.Environ(nil), Dir: a.Sys.Home})
		}
	}
	return at, nil
}

func (a *App) menuChanged() {
	if exe := a.Sys.Which("update-desktop-database"); exe != "" && a.Sys.Here() {
		_ = a.runQuiet(exe, a.menuFolder())
	}
}

// Ubuntu lets only programs that it knows set up a sandbox of their own, and
// apps built on Chromium do not start without one.
const sandboxFile = "/etc/apparmor.d/ximium-apps"

func sandboxProfile(home string) string {
	place := "/{home/*,root}/.local/opt/**"
	if !strings.HasPrefix(home, "/home/") && home != "/root" {
		place = home + "/.local/opt/**"
	}
	return `# Lets the apps that Ximium unpacks for somebody use their own sandbox.
abi <abi/4.0>,
include <tunables/global>

profile ximium-apps "` + place + `" flags=(unconfined) {
  userns,
  include if exists <local/ximium-apps>
}
`
}

func (a *App) allowSandbox(ctx context.Context, r *tasks.Run, t *catalog.Tool, dir string) error {
	b, _ := os.ReadFile("/proc/sys/kernel/apparmor_restrict_unprivileged_userns")
	if !a.Sys.Here() || strings.TrimSpace(string(b)) != "1" || sys.Exists(sandboxFile) || !sys.IsDir(filepath.Dir(sandboxFile)) || !hasSandbox(dir) {
		return nil
	}
	r.Step("Letting %s use its sandbox", t.Name)
	tmp := filepath.Join(filepath.Dir(dir), "ximium-apps")
	if err := os.WriteFile(tmp, []byte(sandboxProfile(a.Sys.Home)), 0o644); err != nil {
		return err
	}
	err := a.asRoot(ctx, r, "Ubuntu asks for your password once, so that apps from Ximium may use their own sandbox", nil,
		"/bin/sh", "-c", `install -m 644 "$1" `+sandboxFile+` && apparmor_parser -r `+sandboxFile, "sh", tmp)
	if errors.Is(err, shell.ErrDeclined) {
		return fmt.Errorf("%s cannot start on Ubuntu without this step, so it was not installed", t.Name)
	}
	return err
}

func hasSandbox(dir string) (found bool) {
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == "chrome-sandbox" {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return
}
