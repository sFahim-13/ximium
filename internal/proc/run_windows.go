package proc

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var resume = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")

// decode reads text in the old code page of the console.
func decode(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	out := make([]uint16, len(b)+1)
	n, err := windows.MultiByteToWideChar(1 /* CP_OEMCP */, 0, &b[0], int32(len(b)), &out[0], int32(len(out)))
	if err != nil {
		return strings.ToValidUTF8(string(b), "?")
	}
	return windows.UTF16ToString(out[:n])
}

// group keeps a program and everything it starts together, so that cancelling
// leaves nothing behind.
type group struct{ h windows.Handle }

func newGroup() *group {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return &group{}
	}
	g := &group{h}
	g.limit(windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK)
	return g
}

func (g *group) add(p windows.Handle) {
	if g.h != 0 {
		_ = windows.AssignProcessToJobObject(g.h, p)
	}
}

func (g *group) kill(p windows.Handle) {
	if g.h != 0 {
		_ = windows.TerminateJobObject(g.h, 1)
	}
	_ = windows.TerminateProcess(p, 1)
}

// close lets go of whatever the program left running on purpose: many
// installers end by opening what they installed, or finish in the background.
func (g *group) close() {
	if g.h != 0 {
		g.limit(windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK)
		windows.CloseHandle(g.h)
	}
}

func (g *group) limit(flags uint32) {
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = flags
	_, _ = windows.SetInformationJobObject(g.h, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
}

func run(ctx context.Context, j Job, w io.Writer) error {
	if j.Console {
		if err := runConsole(ctx, j, w); err != errNoConsole {
			return err
		}
	}
	r, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	c := exec.Command(j.Exe, j.Args...)
	c.Dir, c.Env = j.Dir, j.Env
	c.Stdout, c.Stderr = pw, pw
	flags := uint32(windows.CREATE_NO_WINDOW | windows.CREATE_SUSPENDED)
	if j.Low {
		flags |= windows.BELOW_NORMAL_PRIORITY_CLASS
	}
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: flags}
	err = c.Start()
	pw.Close()
	if err != nil {
		r.Close()
		return err
	}
	h, err := windows.OpenProcess(windows.PROCESS_ALL_ACCESS, false, uint32(c.Process.Pid))
	if err != nil {
		_ = c.Process.Kill()
		_ = c.Wait()
		r.Close()
		return err
	}
	defer windows.CloseHandle(h)
	g := newGroup()
	defer g.close()
	g.add(h)
	_, _, _ = resume.Call(uintptr(h))
	stop := context.AfterFunc(ctx, func() { g.kill(h) })
	defer stop()
	ended := make(chan struct{})
	var werr error
	go func() { werr = c.Wait(); close(ended) }()
	copyThen(w, r, ended)
	<-ended
	r.Close()
	return exitError(j.Exe, werr)
}

func exitError(exe string, err error) error {
	if e, ok := err.(*exec.ExitError); ok {
		return &ExitError{filepath.Base(exe), uint32(e.ExitCode())}
	}
	return err
}

// runConsole runs a program in a pseudo console.
func runConsole(ctx context.Context, j Job, w io.Writer) error {
	if kernel.NewProc("CreatePseudoConsole").Find() != nil {
		return errNoConsole
	}
	var inR, inW, outR, outW windows.Handle
	if windows.CreatePipe(&inR, &inW, nil, 0) != nil {
		return errNoConsole
	}
	defer windows.CloseHandle(inW)
	if windows.CreatePipe(&outR, &outW, nil, 0) != nil {
		windows.CloseHandle(inR)
		return errNoConsole
	}
	out := os.NewFile(uintptr(outR), "console")
	var con windows.Handle
	err := windows.CreatePseudoConsole(windows.Coord{X: 160, Y: 50}, inR, outW, 0, &con)
	windows.CloseHandle(inR)
	windows.CloseHandle(outW)
	if err != nil {
		out.Close()
		return errNoConsole
	}
	closed := false
	shut := func() {
		if !closed {
			closed = true
			windows.ClosePseudoConsole(con)
		}
	}
	defer out.Close()
	defer shut()

	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return errNoConsole
	}
	defer attrs.Delete()
	if attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&con)), unsafe.Sizeof(con)) != nil {
		return errNoConsole
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	for _, n := range []uint32{windows.STD_INPUT_HANDLE, windows.STD_OUTPUT_HANDLE, windows.STD_ERROR_HANDLE} {
		if h, err := windows.GetStdHandle(n); err == nil && h != 0 && h != windows.InvalidHandle {
			si.Flags = windows.STARTF_USESTDHANDLES // or it would write to ours instead of the console
		}
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{j.Exe}, j.Args...)))
	if err != nil {
		return err
	}
	var dir *uint16
	if j.Dir != "" {
		if dir, err = windows.UTF16PtrFromString(j.Dir); err != nil {
			return err
		}
	}
	env, err := envBlock(j.Env)
	if err != nil {
		return err
	}
	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED)
	if err := windows.CreateProcess(nil, line, nil, nil, false, flags, env, dir, &si.StartupInfo, &pi); err != nil {
		return err
	}
	defer windows.CloseHandle(pi.Process)
	g := newGroup()
	defer g.close()
	g.add(pi.Process)
	_, _ = windows.ResumeThread(pi.Thread)
	windows.CloseHandle(pi.Thread)
	stop := context.AfterFunc(ctx, func() { g.kill(pi.Process) })
	defer stop()

	done := make(chan struct{})
	go func() { _, _ = io.Copy(w, out); close(done) }()
	_, _ = windows.WaitForSingleObject(pi.Process, windows.INFINITE)
	var code uint32
	_ = windows.GetExitCodeProcess(pi.Process, &code)
	shut() // flushes what is left and closes the pipe
	<-done
	if code != 0 {
		return &ExitError{filepath.Base(j.Exe), code}
	}
	return nil
}

func envBlock(env []string) (*uint16, error) {
	if env == nil {
		env = os.Environ()
	}
	var b []uint16
	for _, kv := range env {
		u, err := windows.UTF16FromString(kv)
		if err != nil {
			continue // a NUL inside cannot be passed on
		}
		b = append(b, u...)
	}
	b = append(b, 0, 0)
	return &b[0], nil
}
