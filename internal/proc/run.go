package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Job is a program to run to the end while following what it prints.
type Job struct {
	Exe  string
	Args []string
	Dir  string
	Env  []string
	// Low lets everything else on the PC go first.
	Low bool
	// Console runs it in an invisible console window instead of a pipe. Some
	// programs only report progress to a console.
	Console bool
	// Line receives each line. again is true when the line replaces the one
	// before it, as progress bars do.
	Line func(text string, again bool)
}

// ExitError reports a program that ended with an error code.
type ExitError struct {
	Name string
	Code uint32
}

func (e *ExitError) Error() string {
	if e.Code > 0xffff {
		return fmt.Sprintf("%s stopped with code 0x%08X", e.Name, e.Code)
	}
	return fmt.Sprintf("%s stopped with code %d", e.Name, e.Code)
}

// Run waits for the program to end. When ctx is cancelled it ends the program
// and everything it started.
func Run(ctx context.Context, j Job) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	w := &lineWriter{emit: j.Line}
	err := run(ctx, j, w)
	w.flush()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// lineWriter cuts output into lines. A carriage return on its own means the
// next text replaces this one.
type lineWriter struct {
	emit  func(string, bool)
	buf   []byte
	again bool
}

var reAnsi = regexp.MustCompile("\x1b\\[[0-9;:?<=>]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)|\x1b[@-Z\\\\^_=>78]")

// A move to another row ends a line just as a newline does.
var reMove = regexp.MustCompile("\x1b\\[[0-9;]*[HfEFABd]")

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexAny(w.buf, "\r\n")
		if i < 0 {
			if len(w.buf) > 64<<10 {
				w.send(w.buf, false)
				w.buf = w.buf[:0]
			}
			return len(p), nil
		}
		if w.buf[i] == '\r' && i+1 == len(w.buf) {
			return len(p), nil // wait to see whether a newline follows
		}
		line := w.buf[:i]
		replaces := w.buf[i] == '\r' && w.buf[i+1] != '\n'
		n := i + 1
		if w.buf[i] == '\r' && !replaces {
			n++
		}
		w.send(line, replaces)
		w.buf = append(w.buf[:0], w.buf[n:]...)
	}
}

func (w *lineWriter) send(b []byte, replaced bool) {
	s := string(b)
	if !utf8.ValidString(s) {
		s = decode(b)
	}
	s = reMove.ReplaceAllString(s, "\n")
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimRight(reAnsi.ReplaceAllString(l, ""), " \t")
		l = strings.Map(func(r rune) rune {
			if r < ' ' && r != '\t' || r == 0x7f {
				return -1
			}
			return r
		}, l)
		if strings.TrimSpace(l) != "" && w.emit != nil {
			w.emit(l, w.again)
			w.again = false
		}
	}
	w.again = replaced
}

func (w *lineWriter) flush() {
	if len(w.buf) > 0 {
		w.send(bytes.TrimRight(w.buf, "\r"), false)
		w.buf = nil
	}
}

// copyThen reads until the program closes its end. Something it left running
// can keep the pipe open for ever, so once it has ended there is a limit.
func copyThen(w io.Writer, r io.ReadCloser, ended <-chan struct{}) {
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(w, r)
		close(done)
	}()
	select {
	case <-done:
		return
	case <-ended:
	}
	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
		r.Close()
		<-done
	}
}

var errNoConsole = errors.New("no console")

// Plain removes colour codes and other control characters from saved output.
func Plain(s string) string {
	s = reAnsi.ReplaceAllString(s, "")
	return strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' || r == 0x7f {
			return -1
		}
		return r
	}, s)
}
