package walk

import (
	"runtime"

	"golang.org/x/sys/windows"
)

var threadPriority = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadPriority")

// quietly lets everything else on the PC go first for as long as the calling
// goroutine lives. Its thread ends with it.
func quietly() {
	runtime.LockOSThread()
	_, _, _ = threadPriority.Call(uintptr(windows.CurrentThread()), ^uintptr(0) /* below normal */)
}
