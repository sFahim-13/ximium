package shell

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32   = windows.NewLazySystemDLL("shell32.dll")
	user32    = windows.NewLazySystemDLL("user32.dll")
	gdi32     = windows.NewLazySystemDLL("gdi32.dll")
	execEx    = shell32.NewProc("ShellExecuteExW")
	fileOp    = shell32.NewProc("SHFileOperationW")
	extract   = user32.NewProc("PrivateExtractIconsW")
	iconInfo  = user32.NewProc("GetIconInfo")
	freeIcon  = user32.NewProc("DestroyIcon")
	getObject = gdi32.NewProc("GetObjectW")
	getDIBits = gdi32.NewProc("GetDIBits")
	freeObj   = gdi32.NewProc("DeleteObject")
	newDC     = gdi32.NewProc("CreateCompatibleDC")
	freeDC    = gdi32.NewProc("DeleteDC")
)

// ErrDeclined means the person said no to the Windows permission prompt.
var ErrDeclined = errors.New("the Windows permission prompt was declined")

// Open opens a page, file or folder with whatever Windows uses for it.
func Open(target string) error {
	t, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, t, nil, nil, windows.SW_SHOWNORMAL)
}

// Reveal shows a file selected in Explorer, or opens a folder.
func Reveal(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return errors.New("it is no longer there")
	}
	if st.IsDir() {
		return Open(path)
	}
	c := exec.Command("explorer.exe")
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + filepath.Clean(path) + `"`}
	return c.Start()
}

// Launch starts a program the way a double click would.
func Launch(exe string, env []string) error {
	c := exec.Command(exe)
	c.Dir, c.Env = filepath.Dir(exe), env
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB | windows.DETACHED_PROCESS}
	err := c.Start()
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		c = exec.Command(exe)
		c.Dir, c.Env = filepath.Dir(exe), env
		err = c.Start()
	}
	if errors.Is(err, windows.ERROR_ELEVATION_REQUIRED) {
		return Open(exe)
	}
	if err == nil {
		go func() { _ = c.Wait() }()
	}
	return err
}

// TerminalIn opens a terminal window in which an environment of Python is
// active.
func TerminalIn(dir string, env []string, note, activate string) error {
	return Terminal(dir, env, note, []string{activate})
}

// Terminal opens a command in a window of its own and leaves the prompt there.
// Windows shows it in whatever is set as the default terminal, on Windows 11
// usually Windows Terminal. Going through wt.exe would lose the environment and
// some quotes on the way.
func Terminal(dir string, env []string, note string, cmd []string) error {
	comspec, err := windows.UTF16PtrFromString(filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"))
	if err != nil {
		return err
	}
	line, err := windows.UTF16PtrFromString(`cmd.exe /k "` + prompt(note, cmd) + `"`)
	if err != nil {
		return err
	}
	at, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	var block []uint16
	for _, kv := range env {
		if u, err := windows.UTF16FromString(kv); err == nil {
			block = append(block, u...)
		}
	}
	block = append(block, 0, 0)
	// exec.Command would connect the input to nowhere, and the prompt would
	// close at once.
	var si windows.StartupInfo
	var pi windows.ProcessInformation
	si.Cb = uint32(unsafe.Sizeof(si))
	const flags = windows.CREATE_NEW_CONSOLE | windows.CREATE_UNICODE_ENVIRONMENT
	err = windows.CreateProcess(comspec, line, nil, nil, false, flags|windows.CREATE_BREAKAWAY_FROM_JOB, &block[0], at, &si, &pi)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		err = windows.CreateProcess(comspec, line, nil, nil, false, flags, &block[0], at, &si, &pi)
	}
	if err != nil {
		return err
	}
	_ = windows.CloseHandle(pi.Thread)
	_ = windows.CloseHandle(pi.Process)
	return nil
}

type shellInfo struct {
	size                    uint32
	mask                    uint32
	hwnd                    uintptr
	verb, file, params, dir *uint16
	show                    int32
	app                     uintptr
	idList                  uintptr
	class                   *uint16
	key                     uintptr
	hotKey                  uint32
	icon                    uintptr
	process                 windows.Handle
}

// Run starts a program through the shell, which asks for administrator rights
// when the program needs them, and waits for it.
func Run(ctx context.Context, exe, args string, admin, hidden bool) (uint32, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const noCloseProcess, noAsync = 0x40, 0x100
	si := shellInfo{mask: noCloseProcess | noAsync, show: windows.SW_SHOWNORMAL}
	si.size = uint32(unsafe.Sizeof(si))
	if hidden {
		si.show = windows.SW_HIDE
	}
	var err error
	if si.file, err = windows.UTF16PtrFromString(exe); err != nil {
		return 0, err
	}
	if si.params, err = windows.UTF16PtrFromString(args); err != nil {
		return 0, err
	}
	if admin {
		si.verb, _ = windows.UTF16PtrFromString("runas")
	}
	if filepath.IsAbs(exe) {
		si.dir, _ = windows.UTF16PtrFromString(filepath.Dir(exe))
	}
	if r, _, e := execEx.Call(uintptr(unsafe.Pointer(&si))); r == 0 {
		if errors.Is(e, windows.ERROR_CANCELLED) {
			return 0, ErrDeclined
		}
		return 0, e
	}
	if si.process == 0 {
		return 0, nil
	}
	defer windows.CloseHandle(si.process)
	for {
		s, err := windows.WaitForSingleObject(si.process, 250)
		if err != nil {
			return 0, err
		}
		if s == windows.WAIT_OBJECT_0 {
			var code uint32
			err := windows.GetExitCodeProcess(si.process, &code)
			return code, err
		}
		if ctx.Err() != nil {
			return 0, ctx.Err() // it keeps running; ending it half way is worse
		}
	}
}

// Recycle moves files and folders to the Recycle Bin. Windows itself asks
// before removing something that does not fit there.
func Recycle(paths ...string) error {
	if len(paths) == 0 {
		return nil
	}
	var from []uint16
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			return errors.New("not a full path")
		}
		u, err := windows.UTF16FromString(filepath.Clean(p))
		if err != nil {
			return err
		}
		from = append(from, u...)
	}
	from = append(from, 0)
	op := struct {
		hwnd    uintptr
		fn      uint32
		from    *uint16
		to      *uint16
		flags   uint16
		aborted int32
		maps    uintptr
		title   *uint16
	}{fn: 3 /* delete */, from: &from[0], flags: 0x40 /* undo */ | 0x10 /* no question */ | 0x4000 /* unless it is for good */}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := fileOp.Call(uintptr(unsafe.Pointer(&op))); r != 0 {
		if r == 0x4c7 || r == 0x75 {
			return errors.New("cancelled")
		}
		return errors.New("Windows could not move it to the Recycle Bin; it may be in use")
	}
	if op.aborted != 0 {
		return errors.New("cancelled")
	}
	return nil
}

// Icon returns the icon at index in a program, library or .ico file as PNG.
func Icon(path string, index, size int) ([]byte, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	var h uintptr
	var id uint32
	n, _, _ := extract.Call(uintptr(unsafe.Pointer(p)), uintptr(int32(index)), uintptr(size), uintptr(size),
		uintptr(unsafe.Pointer(&h)), uintptr(unsafe.Pointer(&id)), 1, 0)
	if n == 0 || int32(n) < 0 || h == 0 {
		return nil, errors.New("no icon")
	}
	defer freeIcon.Call(h)
	var info struct {
		icon         int32
		x, y         uint32
		mask, colour uintptr
	}
	if r, _, _ := iconInfo.Call(h, uintptr(unsafe.Pointer(&info))); r == 0 {
		return nil, errors.New("no icon")
	}
	defer freeObj.Call(info.mask)
	if info.colour == 0 {
		return nil, errors.New("not a colour icon")
	}
	defer freeObj.Call(info.colour)
	img, err := bitmap(info.colour)
	if err != nil {
		return nil, err
	}
	solid := false
	for i := 3; i < len(img.Pix); i += 4 {
		solid = solid || img.Pix[i] != 0
	}
	if !solid { // an old icon without transparency of its own
		m, err := bitmap(info.mask)
		if err != nil || m.Rect != img.Rect {
			return nil, errors.New("no icon")
		}
		for i := 0; i < len(img.Pix); i += 4 {
			if m.Pix[i] == 0 {
				img.Pix[i+3] = 255
			}
		}
	}
	var out bytes.Buffer
	err = png.Encode(&out, img)
	return out.Bytes(), err
}

func bitmap(h uintptr) (*image.NRGBA, error) {
	var bm struct {
		kind, w, h, stride int32
		planes, bits       uint16
		data               uintptr
	}
	if r, _, _ := getObject.Call(h, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm))); r == 0 || bm.w <= 0 || bm.h <= 0 || bm.w > 1024 || bm.h > 2048 {
		return nil, errors.New("not a bitmap")
	}
	head := struct {
		size               uint32
		w, h               int32
		planes, bits       uint16
		compression, image uint32
		xppm, yppm         int32
		used, important    uint32
		spare              [256]uint32
	}{size: 40, w: bm.w, h: -bm.h, planes: 1, bits: 32}
	buf := make([]byte, int(bm.w)*int(bm.h)*4)
	dc, _, _ := newDC.Call(0)
	defer freeDC.Call(dc)
	if r, _, _ := getDIBits.Call(dc, h, 0, uintptr(bm.h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&head)), 0); r == 0 {
		return nil, errors.New("not a bitmap")
	}
	img := image.NewNRGBA(image.Rect(0, 0, int(bm.w), int(bm.h)))
	for i := 0; i < len(buf); i += 4 {
		img.SetNRGBA(i/4%int(bm.w), i/4/int(bm.w), color.NRGBA{R: buf[i+2], G: buf[i+1], B: buf[i], A: buf[i+3]})
	}
	return img, nil
}

// IsAdmin reports whether Ximium itself has administrator rights.
func IsAdmin() bool { return windows.GetCurrentProcessToken().IsElevated() }
