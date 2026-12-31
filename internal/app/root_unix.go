//go:build !windows

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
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

var isAdmin = shell.IsAdmin // tests change it

// asRoot runs a command with administrator rights. The system itself asks for
// the password; Ximium never sees it.
func (a *App) asRoot(ctx context.Context, r *tasks.Run, why string, watch func(string) bool, cmd ...string) error {
	run := cmd
	if !isAdmin() {
		r.Detail(why)
		if a.Sys.On("darwin") {
			words := make([]string, len(cmd))
			for i, c := range cmd {
				words[i] = shell.Quote(c)
			}
			run = []string{a.Sys.At("/usr/bin/osascript"), "-e", "on run argv", "-e", "do shell script (item 1 of argv) with prompt (item 2 of argv) with administrator privileges", "-e", "end run", strings.Join(words, " "), "Ximium: " + why + "."}
		} else {
			pk := a.Sys.Which("pkexec")
			if pk == "" {
				return errors.New("this needs administrator rights, and pkexec is missing here. In a terminal it is: sudo " + strings.Join(cmd, " "))
			}
			run = append([]string{pk}, cmd...)
		}
	}
	last := ""
	err := r.Exec(ctx, proc.Job{Exe: run[0], Args: run[1:], Env: a.Sys.Environ(map[string]string{"NO_COLOR": "1", "LC_ALL": "C", "LANGUAGE": ""}), Dir: "/"}, func(l string) bool {
		if t := strings.TrimSpace(l); t != "" {
			last = t
		}
		return watch != nil && watch(l)
	})
	var e *proc.ExitError
	if !errors.As(err, &e) || isAdmin() {
		return err
	}
	switch {
	case a.Sys.On("darwin") && strings.Contains(last, "-128"), !a.Sys.On("darwin") && e.Code == 126:
		return shell.ErrDeclined
	case !a.Sys.On("darwin") && e.Code == 127 && (strings.Contains(last, "authentication agent") || strings.Contains(last, "Not authorized") || strings.Contains(last, "polkit")):
		return errors.New("this needs administrator rights, and nothing here can ask for the password. In a terminal it is: sudo " + strings.Join(cmd, " "))
	}
	return err
}

// distroTool is the program that handles packages of the distribution.
func (a *App) distroTool() (kind, exe string) {
	for _, k := range [][2]string{{"apt", "apt-get"}, {"rpm", "dnf"}, {"rpm", "zypper"}, {"pacman", "pacman"}} {
		if p := a.Sys.Which(k[1]); p != "" {
			return k[0], p
		}
	}
	return "", ""
}

// distroArgs is the command line for one thing done with packages.
func distroArgs(exe, what string, pkgs ...string) []string {
	var args []string
	switch filepath.Base(exe) {
	case "apt-get":
		args = []string{exe, "-y", "-o", "DPkg::Lock::Timeout=120", "-o", "APT::Status-Fd=1", "-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold"}
		switch what {
		case "install":
			args = append(args, "install")
		case "update":
			args = append(args, "--only-upgrade", "install")
		case "remove":
			args = append(args, "remove")
		}
	case "dnf":
		args = []string{exe, "-y", map[string]string{"install": "install", "update": "upgrade", "remove": "remove"}[what]}
	case "zypper":
		args = []string{exe, "-n", map[string]string{"install": "install", "update": "update", "remove": "remove"}[what]}
	case "pacman":
		args = []string{exe, "--noconfirm", map[string]string{"install": "-S", "update": "-S", "remove": "-R"}[what]}
	}
	return append(args, pkgs...)
}

var (
	reStatus  = regexp.MustCompile(`^(pmstatus|dlstatus):([^:]*):([\d.]+):(.*)$`)
	reDistro  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_:~-]*$`)
	reMissing = regexp.MustCompile(`(?i)404 +not found|unable to fetch|failed to fetch`)
)

// distroRun installs, updates or removes packages of the distribution.
func (a *App) distroRun(ctx context.Context, r *tasks.Run, what string, pkgs ...string) error {
	kind, exe := a.distroTool()
	if exe == "" {
		return errors.New("Ximium does not know how to install packages on this distribution")
	}
	for _, p := range pkgs {
		if err := check(reDistro, p); err != nil {
			return err
		}
	}
	complaint, missing := "", false
	watch := func(l string) bool {
		if m := reStatus.FindStringSubmatch(l); m != nil {
			if f, err := strconv.ParseFloat(m[3], 64); err == nil {
				r.Progress(f / 100)
			}
			r.Detail(m[4])
			return true
		}
		if m, ok := strings.CutPrefix(l, "E: "); ok && complaint == "" {
			complaint = m
		} else if m, ok := strings.CutPrefix(strings.ToLower(l), "error: "); ok && complaint == "" {
			complaint = m
		}
		missing = missing || reMissing.MatchString(l)
		return false
	}
	why := "The system asks for your password"
	err := a.asRoot(ctx, r, why, watch, distroArgs(exe, what, pkgs...)...)
	if err != nil && kind == "apt" && what != "remove" && (missing || strings.Contains(complaint, "Unable to locate") || strings.Contains(complaint, "no installation candidate")) {
		// Its list of packages is older than what the servers have.
		r.Line("The list of packages is out of date, so it is fetched first.")
		complaint = ""
		args := distroArgs(exe, what, pkgs...)
		script := shell.Quote(exe) + ` update && exec "$@"`
		err = a.asRoot(ctx, r, why, watch, append([]string{"/bin/sh", "-c", script, "sh"}, args...)...)
	}
	var e *proc.ExitError
	if errors.As(err, &e) && complaint != "" {
		return errors.New(complaint)
	}
	return err
}

// picked chooses this distribution's names from a list for Debian, Fedora and
// Arch.
func (a *App) picked(names string) []string {
	out := a.named(names)
	if kind, _ := a.distroTool(); kind == "apt" && len(out) > 1 { // Debian and Ubuntu differ in the smaller parts
		out = slices.DeleteFunc(out, func(p string) bool {
			return p != out[0] && a.runQuiet(firstOf(a.Sys.Which("apt-cache"), "/usr/bin/apt-cache"), "show", p) != nil
		})
	}
	return out
}

func (a *App) named(names string) []string {
	kind, _ := a.distroTool()
	list := strings.Fields(names)
	i := slices.Index([]string{"apt", "rpm", "pacman"}, kind)
	if i < 0 || i >= len(list) {
		return nil
	}
	return strings.Split(list[i], ",")
}

// alsoGone lists what else would be removed together with a package, and what
// is in the way of removing it.
func (a *App) alsoGone(ctx context.Context, it *scan.Item) (also, needs []string, err error) {
	pkg := it.X["pkg"]
	if err := check(reDistro, pkg); err != nil {
		return nil, nil, err
	}
	if it.Source == "apt" { // whatever needs a package goes with it, once the person has agreed
		also, err = a.breaks(ctx, it.Source, pkg)
		return also, nil, err
	}
	needs, err = a.breaks(ctx, it.Source, pkg)
	if err != nil || len(needs) == 0 || len(needs) > 8 {
		return nil, needs, err
	}
	// Some come in parts that need each other, like git and perl-Git on Fedora.
	// Those go together, and nothing else does.
	for _, n := range needs {
		if check(reDistro, n) != nil {
			return nil, needs, nil
		}
		if back, err := a.breaks(ctx, it.Source, n); err != nil || !slices.Contains(back, pkg) {
			return nil, needs, err
		}
	}
	also = needs
	needs, err = a.breaks(ctx, it.Source, append([]string{pkg}, also...)...)
	return also, needs, err
}

// breaks lists the packages that need one of these and are not among them.
func (a *App) breaks(ctx context.Context, kind string, pkgs ...string) ([]string, error) {
	var lines []string
	run := func(exe string, args ...string) error {
		p := a.Sys.Which(exe)
		if p == "" {
			return fmt.Errorf("%s is missing", exe)
		}
		c, cancel := context.WithTimeout(ctx, 40*time.Second)
		defer cancel()
		return proc.Run(c, proc.Job{Exe: p, Args: append(args, pkgs...), Env: a.Sys.Environ(map[string]string{"LC_ALL": "C", "LANGUAGE": ""}), Dir: "/", Line: func(l string, _ bool) { lines = append(lines, l) }})
	}
	var e *proc.ExitError
	var out []string
	add := func(n string) {
		if n != "" && !slices.Contains(pkgs, n) && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	switch kind {
	case "apt":
		if err := run("apt-get", "-s", "remove"); err != nil {
			return nil, err
		}
		for _, l := range lines {
			if f := strings.Fields(l); len(f) > 1 && f[0] == "Remv" {
				add(f[1])
			}
		}
	case "rpm":
		if err := run("rpm", "-e", "--test"); err != nil && !errors.As(err, &e) { // it fails when something is in the way
			return nil, err
		}
		for _, l := range lines {
			if _, by, ok := strings.Cut(l, "is needed by (installed) "); ok {
				add(rpmName(strings.TrimSpace(by)))
			}
		}
	case "pacman":
		if err := run("pacman", "-R", "--print"); err != nil && !errors.As(err, &e) {
			return nil, err
		}
		for _, l := range lines {
			if _, by, ok := strings.Cut(l, " required by "); ok {
				add(strings.TrimSpace(by))
			}
		}
	}
	return out, ctx.Err()
}

// rpmName cuts version, release and architecture off bar-1.2-3.fc44.x86_64.
func rpmName(s string) string {
	for range 2 {
		if i := strings.LastIndexByte(s, '-'); i > 0 {
			s = s[:i]
		}
	}
	return s
}

// unit names the service of systemd that a program belongs to.
func unitOfPID(pid int) (unit string, own bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cgroup")
	if err != nil {
		return "", false
	}
	return unitIn(string(b))
}

func unitIn(cgroup string) (unit string, own bool) {
	for _, l := range strings.Split(cgroup, "\n") {
		p := strings.SplitN(l, ":", 3)
		if len(p) < 3 {
			continue
		}
		part := strings.Split(p[2], "/")
		last := part[len(part)-1]
		if !strings.HasSuffix(last, ".service") || strings.HasPrefix(last, "user@") || strings.HasPrefix(last, "app-") || strings.HasPrefix(last, "dbus-") || strings.HasPrefix(last, "session-") {
			continue
		}
		return last, slices.ContainsFunc(part, func(s string) bool { return strings.HasPrefix(s, "user@") })
	}
	return "", false
}

var reUnit = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:_.@\\-]*\.(service|socket)$`)

// systemctl starts or stops services. The desktop asks for the password when
// that is needed.
func (a *App) systemctl(own bool, what string, units ...string) error {
	exe := a.Sys.Which("systemctl")
	if exe == "" {
		return errors.New("systemctl is missing")
	}
	args := []string{what}
	if own {
		args = []string{"--user", what}
	}
	for _, u := range units {
		if err := check(reUnit, u); err != nil {
			return err
		}
	}
	err := a.runQuiet(exe, append(args, units...)...)
	if err != nil && (strings.Contains(err.Error(), "authentication required") || strings.Contains(err.Error(), "Access denied")) {
		return errors.New("the system did not allow it. In a terminal it is: sudo systemctl " + what + " " + strings.Join(units, " "))
	}
	return err
}

// dockerEngine makes sure that Docker runs on Linux and that this account may
// use it.
func (a *App) dockerEngine(ctx context.Context, r *tasks.Run) error {
	if docker.Up(ctx) {
		return nil
	}
	who, err := user.Current()
	if err != nil {
		return err
	}
	if a.Sys.Which("dockerd") == "" && !sys.Exists("/usr/bin/dockerd") && !sys.Exists("/usr/sbin/dockerd") {
		r.Step("Installing Docker")
		pkgs := a.picked(dockerPkgs())
		if len(pkgs) == 0 {
			return errors.New("Ximium does not know how to install Docker on this distribution")
		}
		if err := a.distroRun(ctx, r, "install", pkgs...); err != nil {
			return err
		}
	}
	r.Step("Starting Docker")
	// The group counts from the next time one logs in, the last line until then.
	script := `systemctl enable --now docker.service || systemctl start docker.service || exit 1
getent group docker >/dev/null || groupadd --system docker
usermod -aG docker "$1"
command -v setfacl >/dev/null && setfacl -m "u:$1:rw" /run/docker.sock || chown "$1" /run/docker.sock || true`
	if err := a.asRoot(ctx, r, "The system asks for your password, to start Docker and let your account use it", nil, "/bin/sh", "-c", script, "sh", who.Username); err != nil {
		return err
	}
	for start := time.Now(); time.Since(start) < 20*time.Second; {
		if docker.Up(ctx) {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		time.Sleep(400 * time.Millisecond)
	}
	return errLogin
}

// errLogin says that Docker is there, but not for this session yet.
var errLogin = errors.New("Docker is installed. Log out and in again once, so that your account may use it, and try again")

func dockerPkgs() string {
	for _, m := range catalog.Get("docker").Ways("linux") {
		return m.Pkg
	}
	return ""
}
