package proc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const statusInfoLengthMismatch = windows.NTStatus(0xC0000004)

func list() ([]Proc, error) {
	size := uint32(512 << 10)
	var buf []byte
	for {
		buf = make([]byte, size)
		var need uint32
		err := windows.NtQuerySystemInformation(windows.SystemProcessInformation, unsafe.Pointer(&buf[0]), size, &need)
		if err == nil {
			break
		}
		if !errors.Is(err, statusInfoLengthMismatch) || size > 64<<20 {
			return nil, err
		}
		size = max(size*2, need+64<<10)
	}
	var out []Proc
	for off := 0; ; {
		p := (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Pointer(&buf[off]))
		if p.UniqueProcessID > 4 {
			out = append(out, Proc{
				PID: int(p.UniqueProcessID), PPID: int(p.InheritedFromUniqueProcessID), Name: p.ImageName.String(),
				Start: (p.CreateTime - 116444736000000000) / 10000, CPU: (p.UserTime + p.KernelTime) / 10, Mem: uint64(p.WorkingSetSize),
			})
		}
		if p.NextEntryOffset == 0 {
			return out, nil
		}
		off += int(p.NextEntryOffset)
	}
}

func inspect(pid int) (exe string, args []string) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	var name [1024]uint16
	n := uint32(len(name))
	if windows.QueryFullProcessImageName(h, 0, &name[0], &n) == nil {
		exe = windows.UTF16ToString(name[:n])
	}
	var need uint32
	_ = windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, nil, 0, &need)
	if need == 0 || need > 1<<20 {
		return
	}
	buf := make([]byte, need)
	if windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&buf[0]), need, &need) != nil {
		return
	}
	line := (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0])).String()
	args, _ = windows.DecomposeCommandLine(line)
	return
}

var (
	iphlp    = windows.NewLazySystemDLL("iphlpapi.dll")
	tcpTable = iphlp.NewProc("GetExtendedTcpTable")
	kernel   = windows.NewLazySystemDLL("kernel32.dll")
	user     = windows.NewLazySystemDLL("user32.dll")
)

// Listeners returns the open TCP ports.
func Listeners() []Listener {
	var out []Listener
	for _, f := range []struct{ family, row, port, pid int }{{windows.AF_INET, 24, 8, 20}, {windows.AF_INET6, 56, 20, 52}} {
		size := uint32(32 << 10)
		var buf []byte
		ok := false
		for range 6 {
			buf = make([]byte, size)
			r, _, _ := tcpTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, uintptr(f.family), 3 /* listeners with owner */, 0)
			if ok = r == 0; ok || r != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
				break
			}
			size += 4 << 10
		}
		if !ok || len(buf) < 4 {
			continue
		}
		n := int(binary.LittleEndian.Uint32(buf))
		for i := 0; i < n && 4+(i+1)*f.row <= len(buf); i++ {
			r := buf[4+i*f.row:]
			l := Listener{Port: int(r[f.port])<<8 | int(r[f.port+1]), PID: int(binary.LittleEndian.Uint32(r[f.pid:]))}
			if f.family == windows.AF_INET {
				l.Open = r[4] != 127
			} else {
				l.Open = [16]byte(r[:16]) != [16]byte{15: 1}
			}
			out = append(out, l)
		}
	}
	return out
}

// Start runs a program with no window that outlives Ximium.
func Start(s Spec) (int, error) {
	log, err := openLog(s.Log)
	if err != nil {
		return 0, err
	}
	if log != nil {
		defer log.Close()
	}
	try := func(flags uint32) (int, error) {
		c := exec.Command(s.Exe, s.Args...)
		c.Dir, c.Env = s.Dir, s.Env
		if log != nil {
			c.Stdout, c.Stderr = log, log
		}
		c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW | flags}
		if err := c.Start(); err != nil {
			return 0, err
		}
		pid := c.Process.Pid
		go func() { _ = c.Wait() }()
		return pid, nil
	}
	pid, err := try(windows.CREATE_BREAKAWAY_FROM_JOB)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		pid, err = try(0)
	}
	return pid, err
}

// Interrupt presses Ctrl+C in the console a program runs in. A process can
// only do that to a console it belongs to, so a short-lived copy of Ximium does
// it (see InterruptMain).
func Interrupt(pid int) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	c := exec.Command(self, "--ctrl-c", strconv.Itoa(pid))
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
		_ = c.Process.Kill()
		return errors.New("the program did not take Ctrl+C")
	}
}

// Ask asks a program without a window to end by itself.
func Ask(pid int) error { return Interrupt(pid) }

// InterruptMain is what the short-lived copy runs. It returns an exit code.
func InterruptMain(arg string) int {
	pid, err := strconv.ParseUint(arg, 10, 32)
	if err != nil {
		return 2
	}
	_, _, _ = kernel.NewProc("FreeConsole").Call()
	if r, _, _ := kernel.NewProc("AttachConsole").Call(uintptr(pid)); r == 0 {
		return 3
	}
	_, _, _ = kernel.NewProc("SetConsoleCtrlHandler").Call(0, 1) // not for us
	if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_C_EVENT, 0); err != nil {
		return 4
	}
	time.Sleep(50 * time.Millisecond)
	return 0
}

// CloseWindows asks the programs to close, as clicking X would. It returns
// how many windows were asked.
func CloseWindows(pids map[int]bool) int {
	const wmClose = 0x10
	post := user.NewProc("PostMessageW")
	visible := user.NewProc("IsWindowVisible")
	n := 0
	cb := syscall.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
		var pid uint32
		_, _ = windows.GetWindowThreadProcessId(h, &pid)
		if pids[int(pid)] {
			if v, _, _ := visible.Call(uintptr(h)); v != 0 {
				_, _, _ = post.Call(uintptr(h), wmClose, 0, 0)
				n++
			}
		}
		return 1
	})
	_ = windows.EnumWindows(cb, nil)
	return n
}

// Kill ends one program, unless its number now belongs to a different one.
func Kill(p Proc) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(p.PID))
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return nil // already gone
		}
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return fmt.Errorf("Windows does not allow stopping %s; it may be running as administrator", p.Name)
		}
		return err
	}
	defer windows.CloseHandle(h)
	var c, e, k, u windows.Filetime
	if windows.GetProcessTimes(h, &c, &e, &k, &u) == nil && c.Nanoseconds()/1e6 != p.Start {
		return nil
	}
	if err := windows.TerminateProcess(h, 1); err != nil {
		if s, _ := windows.WaitForSingleObject(h, 0); s == windows.WAIT_OBJECT_0 {
			return nil
		}
		return err
	}
	_, _ = windows.WaitForSingleObject(h, 2000)
	return nil
}
