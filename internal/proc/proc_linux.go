package proc

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

var boot = func() int64 {
	b, _ := os.ReadFile("/proc/stat")
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "btime "); ok {
			n, _ := strconv.ParseInt(v, 10, 64)
			return n * 1000
		}
	}
	return 0
}()

// pids lists the numbers of all programs.
func pids() []int {
	d, err := os.Open("/proc")
	if err != nil {
		return nil
	}
	defer d.Close()
	names, _ := d.Readdirnames(-1)
	out := make([]int, 0, len(names))
	for _, n := range names {
		if n[0] >= '0' && n[0] <= '9' {
			if pid, err := strconv.Atoi(n); err == nil {
				out = append(out, pid)
			}
		}
	}
	return out
}

func list() ([]Proc, error) {
	all := pids()
	out := make([]Proc, 0, len(all))
	for _, pid := range all {
		if p, ok := stat(pid); ok {
			out = append(out, p)
		}
	}
	return out, nil
}

// stat reads the short line that Linux keeps about a program.
func stat(pid int) (Proc, bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return Proc{}, false
	}
	i, j := bytes.IndexByte(b, '('), bytes.LastIndexByte(b, ')')
	if i < 0 || j < i {
		return Proc{}, false
	}
	f := strings.Fields(string(b[j+1:]))
	const kernel = 0x00200000 // a part of Linux itself
	if len(f) < 22 || f[0] == "Z" || f[0] == "X" {
		return Proc{}, false
	}
	num := func(k int) int64 { n, _ := strconv.ParseInt(f[k], 10, 64); return n }
	if num(6)&kernel != 0 {
		return Proc{}, false
	}
	return Proc{PID: pid, PPID: int(num(1)), Name: string(b[i+1 : j]), Start: boot + num(19)*10,
		CPU: (num(11) + num(12)) * 10000, Mem: uint64(num(21)) * uint64(os.Getpagesize())}, true
}

func startOf(pid int) int64 {
	p, _ := stat(pid)
	return p.Start
}

func inspect(pid int) (exe string, args []string) {
	dir := "/proc/" + strconv.Itoa(pid)
	b, _ := os.ReadFile(dir + "/cmdline")
	if len(b) > 0 {
		args = strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
	}
	exe, err := os.Readlink(dir + "/exe")
	if err != nil {
		// Linux does not say this about the programs of other users, but what
		// they were started with is there to be read.
		if len(args) > 0 && filepath.IsAbs(args[0]) {
			exe = args[0]
		}
		return exe, args
	}
	exe = strings.TrimSuffix(exe, " (deleted)") // updated since it was started
	switch {
	case strings.Contains(exe, "/.mount_"):
		// An AppImage runs from a folder that is made up while it is open.
		if env, err := os.ReadFile(dir + "/environ"); err == nil {
			for _, kv := range bytes.Split(env, []byte{0}) {
				if v, ok := bytes.CutPrefix(kv, []byte("APPIMAGE=")); ok {
					exe = string(v)
				}
			}
		}
	case strings.HasPrefix(exe, "/app/"):
		if id := flatpakOf(dir); id != "" {
			root := "/var/lib/flatpak/app/" + id
			if _, err := os.Stat(root); err != nil {
				if home, err := os.UserHomeDir(); err == nil {
					root = filepath.Join(home, ".local/share/flatpak/app", id)
				}
			}
			exe = root + "/current/active/files/" + exe[len("/app/"):]
		}
	}
	return exe, args
}

// flatpakOf reads the name of the Flatpak that a program belongs to from the
// group it runs in, such as app-flatpak-ai.jan.Jan-4711.scope.
func flatpakOf(dir string) string {
	b, _ := os.ReadFile(dir + "/cgroup")
	_, s, ok := strings.Cut(string(b), "app-flatpak-")
	if !ok {
		return ""
	}
	i := strings.LastIndexByte(strings.SplitN(s, ".scope", 2)[0], '-')
	if i < 0 {
		return ""
	}
	return s[:i]
}

// Which program an open port belongs to takes a look at every open file of
// every program. That is only done when a port shows up that was not there.
var holders struct {
	sync.Mutex
	pid map[string]int // inode of the port -> program
}

// Listeners returns the open TCP ports.
func Listeners() []Listener {
	type port struct {
		Listener
		uid int
	}
	now := map[string]port{}
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		b, _ := os.ReadFile(f)
		for _, l := range strings.Split(string(b), "\n") {
			p := strings.Fields(l)
			if len(p) < 10 || p[3] != "0A" {
				continue
			}
			addr, hex, _ := strings.Cut(p[1], ":")
			n, _ := strconv.ParseInt(hex, 16, 32)
			uid, _ := strconv.Atoi(p[7])
			own := strings.HasSuffix(addr, "7F") || addr == "00000000000000000000000001000000" || strings.HasPrefix(addr, "0000000000000000FFFF0000") && strings.HasSuffix(addr, "7F")
			now[p[9]] = port{Listener{Port: int(n), Open: !own}, uid}
		}
	}
	holders.Lock()
	defer holders.Unlock()
	next := map[string]int{}
	fresh := false
	for inode := range now {
		pid, ok := holders.pid[inode]
		if ok && pid > 0 {
			if _, err := os.Stat("/proc/" + strconv.Itoa(pid)); err != nil {
				ok = false // it handed the port on
			}
		}
		if ok {
			next[inode] = pid
		} else {
			fresh = true
		}
	}
	if fresh {
		me := os.Getuid()
		for _, pid := range pids() {
			dir := "/proc/" + strconv.Itoa(pid) + "/fd"
			d, err := os.Open(dir)
			if err != nil {
				continue // somebody else's
			}
			names, _ := d.Readdirnames(-1)
			d.Close()
			for _, n := range names {
				t, err := os.Readlink(dir + "/" + n)
				if err != nil {
					continue
				}
				if inode, ok := strings.CutPrefix(t, "socket:["); ok {
					inode = strings.TrimSuffix(inode, "]")
					if _, listed := now[inode]; listed && next[inode] == 0 {
						next[inode] = pid
					}
				}
			}
		}
		first := map[int]int{} // user -> its first program
		for inode, p := range now {
			if _, ok := next[inode]; ok {
				continue
			}
			// Services such as Ollama have a user of their own.
			if p.uid != me && p.uid != 0 {
				if _, ok := first[p.uid]; !ok {
					first[p.uid] = firstOf(p.uid)
				}
				next[inode] = first[p.uid]
				continue
			}
			next[inode] = 0
		}
	}
	holders.pid = next
	var out []Listener
	for inode, p := range now {
		if p.PID = next[inode]; p.PID > 0 {
			out = append(out, p.Listener)
		}
	}
	return out
}

// firstOf returns the program that a user started first, or 0.
func firstOf(uid int) int {
	best, at := 0, int64(0)
	for _, pid := range pids() {
		st, err := os.Stat("/proc/" + strconv.Itoa(pid))
		if err != nil {
			continue
		}
		if s, ok := st.Sys().(*syscall.Stat_t); !ok || int(s.Uid) != uid {
			continue
		}
		if p, ok := stat(pid); ok && (best == 0 || p.Start < at) {
			best, at = pid, p.Start
		}
	}
	return best
}
