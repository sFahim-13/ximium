//go:build !windows

package proc

import (
	"os"
	"os/signal"
	"syscall"
)

func notify(c chan os.Signal) { signal.Notify(c, os.Interrupt, syscall.SIGTERM) }
func wine() bool              { return false }
func noStdHandles() func()    { return func() {} }
