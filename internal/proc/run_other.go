//go:build !windows

package proc

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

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
	stop := context.AfterFunc(ctx, func() { _ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL) })
	defer stop()
	ended := make(chan struct{})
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
