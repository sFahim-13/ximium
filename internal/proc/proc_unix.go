//go:build !windows

package proc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Start runs a program that outlives Ximium.
func Start(s Spec) (int, error) {
	log, err := openLog(s.Log)
	if err != nil {
		return 0, err
	}
	c := exec.Command(s.Exe, s.Args...)
	c.Dir, c.Env = s.Dir, s.Env
	if log != nil {
		defer log.Close()
		c.Stdout, c.Stderr = log, log
	}
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return 0, err
	}
	go func() { _ = c.Wait() }()
	return c.Process.Pid, nil
}

// Interrupt sends what Ctrl+C would.
func Interrupt(pid int) error { return unix.Kill(pid, unix.SIGINT) }

// Ask asks a program to end by itself.
func Ask(pid int) error { return unix.Kill(pid, unix.SIGTERM) }

// InterruptMain is only needed on Windows.
func InterruptMain(string) int { return 0 }

// QuitApp asks an app of the Mac to quit, as its menu would. It is set where
// Apple's own library is there to do it.
var QuitApp func(pid int) bool

// CloseWindows asks programs with windows to quit. Those that were started by
// one of the others go with it. It returns how many were asked.
func CloseWindows(pids map[int]bool) int {
	ps, err := list()
	if err != nil {
		return 0
	}
	n := 0
	for _, p := range ps {
		if pids[p.PID] && !pids[p.PPID] && (QuitApp != nil && QuitApp(p.PID) || Ask(p.PID) == nil) {
			n++
		}
	}
	return n
}

// ErrOther reports a program of somebody else, such as a system service.
var ErrOther = errors.New("it was started by another user of this computer")

// Kill ends one program, unless its number now belongs to a different one.
func Kill(p Proc) error {
	if at := startOf(p.PID); at != p.Start {
		return nil
	}
	err := unix.Kill(p.PID, unix.SIGKILL)
	switch err {
	case unix.ESRCH:
		return nil
	case unix.EPERM:
		return fmt.Errorf("%s did not end: %w", p.Name, ErrOther)
	}
	return err
}

func decode(b []byte) string { return strings.ToValidUTF8(string(b), "?") }

func run(ctx context.Context, j Job, w io.Writer) error {
	r, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	c := exec.Command(j.Exe, j.Args...)
	c.Dir, c.Env = j.Dir, j.Env
	c.Stdout, c.Stderr = pw, pw
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = c.Start()
	pw.Close()
	if err != nil {
		r.Close()
		return err
	}
	if j.Low {
		_ = unix.Setpriority(unix.PRIO_PGRP, c.Process.Pid, 10)
	}
	ended := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		// Package managers tidy up when they are asked first.
		_ = unix.Kill(-c.Process.Pid, unix.SIGTERM)
		select {
		case <-ended:
		case <-time.After(2500 * time.Millisecond):
		}
		_ = unix.Kill(-c.Process.Pid, unix.SIGKILL)
	})
	defer stop()
	var werr error
	go func() { werr = c.Wait(); close(ended) }()
	copyThen(w, r, ended)
	<-ended
	r.Close()
	if e, ok := werr.(*exec.ExitError); ok {
		return &ExitError{filepath.Base(j.Exe), uint32(e.ExitCode())}
	}
	return werr
}
