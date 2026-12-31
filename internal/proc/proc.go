// Package proc sees and controls running programs: what is running, which
// ports are open, and starting and stopping services without a window.
package proc

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// Proc is one running program.
type Proc struct {
	PID   int
	PPID  int
	Name  string   // file name, such as node.exe
	Exe   string   // full path, empty when Windows will not say
	Args  []string // command line, program first
	Start int64    // Unix milliseconds
	CPU   int64    // processor time used so far, in microseconds
	Mem   uint64   // bytes in memory
}

// Listener is an open TCP port.
type Listener struct {
	Port int
	PID  int
	Open bool // reachable from other computers
}

type detail struct {
	exe   string
	args  []string
	young bool // it may still turn into another program
}

type key struct {
	pid   int
	start int64
}

// Table lists programs, remembering the slow-to-read parts between calls.
type Table struct {
	mu    sync.Mutex
	known map[key]detail
}

// List returns every running program.
func (t *Table) List() ([]Proc, error) {
	ps, err := list()
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	next, now := make(map[key]detail, len(ps)), time.Now().UnixMilli()
	for i := range ps {
		p := &ps[i]
		k := key{p.PID, p.Start}
		d, ok := t.known[k]
		if !ok || d.young {
			exe, args := inspect(p.PID)
			// A title that a program gives itself says less than its command line.
			if !ok || exe != "" && (exe != d.exe || len(args) != 1 || len(d.args) < 2) {
				d.exe, d.args = exe, args
			}
			// On Linux and macOS it is a copy of its parent at first, and launchers
			// such as env turn into what they launch.
			d.young = runtime.GOOS != "windows" && now-p.Start < 6000
		}
		next[k] = d
		p.Exe, p.Args = d.exe, d.args
		if d.exe != "" {
			p.Name = filepath.Base(d.exe) // Linux and macOS cut it short
		}
	}
	t.known = next
	return ps, nil
}

// Tree returns the given programs and everything they started, children first.
func Tree(all []Proc, roots ...int) []Proc {
	kids := map[int][]Proc{}
	byPID := map[int]Proc{}
	for _, p := range all {
		kids[p.PPID] = append(kids[p.PPID], p)
		byPID[p.PID] = p
	}
	seen := map[int]bool{}
	var out []Proc
	var add func(p Proc)
	add = func(p Proc) {
		if seen[p.PID] || p.PID == os.Getpid() {
			return
		}
		seen[p.PID] = true
		for _, k := range kids[p.PID] {
			// A number is reused once its program ends, so a "child" older
			// than its parent belongs to somebody else.
			if k.Start >= p.Start {
				add(k)
			}
		}
		out = append(out, p)
	}
	for _, r := range roots {
		if p, ok := byPID[r]; ok {
			add(p)
		}
	}
	return out
}

// Spec is a program to start in the background.
type Spec struct {
	Exe  string
	Args []string
	Dir  string
	Env  []string
	Log  string // everything it prints goes here
}

// openLog keeps the previous log next to the new one.
func openLog(path string) (*os.File, error) {
	if path == "" {
		return nil, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		_ = os.Rename(path, strings.TrimSuffix(path, ".log")+".old.log")
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
}

// SortPorts lists port numbers once each, lowest first.
func SortPorts(ps []int) []int {
	sort.Ints(ps)
	out := ps[:0]
	for i, p := range ps {
		if i == 0 || p != ps[i-1] {
			out = append(out, p)
		}
	}
	return out
}
