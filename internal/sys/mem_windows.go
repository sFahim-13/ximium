package sys

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// Memory returns how much RAM the PC has.
func Memory() uint64 {
	m := struct {
		size, load                                                 uint32
		total, free, totalPage, freePage, totalVirt, freeVirt, ext uint64
	}{}
	m.size = uint32(unsafe.Sizeof(m))
	if r, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&m))); r == 0 {
		return 0
	}
	return m.total
}

// OnBattery reports whether the PC runs without mains power right now.
func OnBattery() bool {
	p := struct {
		mains, flag, percent, saver byte
		left, full                  uint32
	}{mains: 255}
	windows.NewLazySystemDLL("kernel32.dll").NewProc("GetSystemPowerStatus").Call(uintptr(unsafe.Pointer(&p)))
	return p.mains == 0
}
