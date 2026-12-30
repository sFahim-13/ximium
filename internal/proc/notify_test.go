//go:build !windows

package proc

import (
	"os"
	"os/signal"
)

func notify(c chan os.Signal) { signal.Notify(c, os.Interrupt) }
func wine() bool              { return false }
func noStdHandles() func()    { return func() {} }
