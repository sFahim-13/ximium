package proc

import (
	"bytes"
	"encoding/binary"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// macOS tells what programs use and which ports they have open through one
// call, proc_info. These are the parts of it that Ximium needs, from
// <sys/proc_info.h>.
const (
	callPID   = 2
	callPIDFD = 3

	pidListFDs  = 1
	pidTaskInfo = 4
	pidPathInfo = 11
	fdSocket    = 3 // what to ask about an open file

	kindSocket = 2 // an open file that is a connection
	kindTCP    = 2 // a connection that is TCP
	listening  = 1
)

func procInfo(call, pid, flavor, arg int, buf []byte) int {
	n, _, err := unix.Syscall6(unix.SYS_PROC_INFO, uintptr(call), uintptr(pid), uintptr(flavor), uintptr(arg), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if err != 0 {
		return -1
	}
	return int(n)
}

// tick is how many nanoseconds one unit of processor time has.
var tick = func() float64 {
	if hz, err := unix.SysctlUint64("hw.tbfrequency"); err == nil && hz > 0 {
		return 1e9 / float64(hz)
	}
	return 1
}()

func list() ([]Proc, error) {
	ks, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	out := make([]Proc, 0, len(ks))
	task := make([]byte, 96)
	for i := range ks {
		k := &ks[i]
		const zombie = 5
		if k.Proc.P_pid <= 0 || k.Proc.P_stat == zombie {
			continue
		}
		p := Proc{PID: int(k.Proc.P_pid), PPID: int(k.Eproc.Ppid), Name: unix.ByteSliceToString(k.Proc.P_comm[:]),
			Start: k.Proc.P_starttime.Sec*1000 + int64(k.Proc.P_starttime.Usec)/1000}
		if procInfo(callPID, p.PID, pidTaskInfo, 0, task) == len(task) {
			le := binary.LittleEndian
			p.Mem = le.Uint64(task[8:])
			p.CPU = int64(float64(le.Uint64(task[16:])+le.Uint64(task[24:])) * tick / 1000)
		}
		out = append(out, p)
	}
	return out, nil
}

func startOf(pid int) int64 {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0
	}
	return k.Proc.P_starttime.Sec*1000 + int64(k.Proc.P_starttime.Usec)/1000
}

func inspect(pid int) (exe string, args []string) {
	path := make([]byte, 4096)
	if procInfo(callPID, pid, pidPathInfo, 0, path) >= 0 {
		exe = unix.ByteSliceToString(path)
	}
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(b) < 4 {
		return exe, nil // somebody else's
	}
	return exe, splitArgs(b)
}

// splitArgs reads what macOS keeps of a command line: how many words there
// are, the program, some filling, and the words.
func splitArgs(b []byte) []string {
	n := int(binary.LittleEndian.Uint32(b))
	b = b[4:]
	i := bytes.IndexByte(b, 0)
	if i < 0 {
		return nil
	}
	b = bytes.TrimLeft(b[i:], "\x00")
	var args []string
	for ; n > 0 && len(b) > 0; n-- {
		i := bytes.IndexByte(b, 0)
		if i < 0 {
			i = len(b)
		}
		args = append(args, string(b[:i]))
		b = b[min(i+1, len(b)):]
	}
	return args
}

// Listeners returns the open TCP ports of this user's programs.
func Listeners() []Listener {
	ks, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Getuid())
	if err != nil {
		return nil
	}
	var out []Listener
	fds := make([]byte, 8*1024)
	info := make([]byte, 1024)
	le := binary.LittleEndian
	for i := range ks {
		pid := int(ks[i].Proc.P_pid)
		n := procInfo(callPID, pid, pidListFDs, 0, fds)
		for n == len(fds) && len(fds) < 8<<16 { // there may be more
			fds = make([]byte, 2*len(fds))
			n = procInfo(callPID, pid, pidListFDs, 0, fds)
		}
		for o := 0; o+8 <= n; o += 8 {
			if le.Uint32(fds[o+4:]) != kindSocket {
				continue
			}
			if procInfo(callPIDFD, pid, fdSocket, int(le.Uint32(fds[o:])), info) < 0 {
				continue
			}
			if l, ok := listener(info); ok {
				l.PID = pid
				out = append(out, l)
			}
		}
	}
	return out
}

// listener reads a struct socket_fdinfo.
func listener(b []byte) (Listener, bool) {
	const (
		kind  = 24 + 232
		in    = 24 + 240
		lport = in + 4
		flags = in + 24
		laddr = in + 48
		state = in + 80
	)
	le := binary.LittleEndian
	if len(b) < state+4 || le.Uint32(b[kind:]) != kindTCP || le.Uint32(b[state:]) != listening {
		return Listener{}, false
	}
	l := Listener{Port: int(b[lport])<<8 | int(b[lport+1])}
	if v4 := b[flags]&1 != 0; v4 && b[flags]&2 == 0 {
		l.Open = b[laddr+12] != 127
	} else {
		a := [16]byte(b[laddr:])
		l.Open = a != [16]byte{15: 1} && !strings.HasPrefix(string(a[:]), "\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\xff\xff\x7f")
	}
	return l, true
}
