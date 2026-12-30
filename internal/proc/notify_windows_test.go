package proc

import (
	"os"
	"os/signal"

	"golang.org/x/sys/windows"
)

func notify(c chan os.Signal) { signal.Notify(c, os.Interrupt) }
func wine() bool {
	return windows.NewLazySystemDLL("ntdll.dll").NewProc("wine_get_version").Find() == nil
}
