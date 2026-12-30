//go:build !windows

package proc

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// The Linux version exists so the whole app can be run and tested during
// development.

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

func list() ([]Proc, error) {
	dirs, err := filepath.Glob("/proc/[0-9]*/stat")
	if err != nil {
		return nil, err
	}
	var out []Proc
	for _, d := range dirs {
		b, err := os.ReadFile(d)
		if err != nil {
			continue
		}
		i, j := bytes.IndexByte(b, '('), bytes.LastIndexByte(b, ')')
		if i < 0 || j < i {
			continue
		}
		f := strings.Fields(string(b[j+1:]))
		if len(f) < 22 || f[0] == "Z" {
			continue
		}
		num := func(k int) int64 { n, _ := strconv.ParseInt(f[k], 10, 64); return n }
		pid, _ := strconv.Atoi(strings.TrimSpace(string(b[:i])))
		out = append(out, Proc{PID: pid, PPID: int(num(1)), Name: string(b[i+1 : j]), Start: boot + num(19)*10,
			CPU: (num(11) + num(12)) * 10000, Mem: uint64(num(21)) * uint64(os.Getpagesize())})
	}
	return out, nil
}

func inspect(pid int) (exe string, args []string) {
	exe, _ = os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if len(b) > 0 {
		args = strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
	}
	return
}

// Listeners returns the open TCP ports.
func Listeners() []Listener {
	inode := map[string]Listener{}
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		r, err := os.Open(f)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			p := strings.Fields(sc.Text())
			if len(p) < 10 || p[3] != "0A" {
				continue
			}
			addr, port, _ := strings.Cut(p[1], ":")
			n, _ := strconv.ParseInt(port, 16, 32)
			inode["socket:["+p[9]+"]"] = Listener{Port: int(n), Open: !strings.HasSuffix(addr, "7F") && addr != "00000000000000000000000001000000"}
		}
		r.Close()
	}
	var out []Listener
	fds, _ := filepath.Glob("/proc/[0-9]*/fd/*")
	for _, fd := range fds {
		if t, err := os.Readlink(fd); err == nil {
			if l, ok := inode[t]; ok {
				l.PID, _ = strconv.Atoi(strings.Split(fd, "/")[2])
				out = append(out, l)
			}
		}
	}
	return out
}

// Start runs a program in the background.
func Start(s Spec) (int, error) {
	log, err := openLog(s.Log)
	if err != nil {
		return 0, err
	}
	c := exec.Command(s.Exe, s.Args...)
	c.Dir, c.Env = s.Dir, s.Env
	if log != nil {
		defer log.Close()
		c.Stdout, c.Stderr = log, log
	}
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return 0, err
	}
	go func() { _ = c.Wait() }()
	return c.Process.Pid, nil
}

// Interrupt sends Ctrl+C.
func Interrupt(pid int) error { return syscall.Kill(pid, syscall.SIGINT) }

// InterruptMain is only needed on Windows.
func InterruptMain(string) int { return 0 }

// CloseWindows is only needed on Windows.
func CloseWindows(map[int]bool) int { return 0 }

// Kill ends one program.
func Kill(p Proc) error {
	err := syscall.Kill(p.PID, syscall.SIGKILL)
	if err == syscall.ESRCH {
		return nil
	}
	return err
}
