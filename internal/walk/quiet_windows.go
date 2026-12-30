package walk

import (
	"runtime"

	"golang.org/x/sys/windows"
)

var threadPriority = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadPriority")

const (
	belowNormal     = ^uintptr(0) // -1
	backgroundBegin = 0x00010000  // processor, disk and memory all at the lowest priority
)

// Quietly lets everything else on the PC go first for as long as the calling
// goroutine lives. Its thread ends with it.
func Quietly(idle bool) {
	runtime.LockOSThread()
	how := belowNormal
	if idle {
		how = backgroundBegin
	}
	_, _, _ = threadPriority.Call(uintptr(windows.CurrentThread()), how)
}
