package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

func talk() {
	fmt.Println("hello")
	switch os.Args[1] {
	case "lines":
		fmt.Print("\x1b[32mgreen\x1b[0m text \r\n")
		for i := 0; i <= 100; i += 50 {
			fmt.Printf("%d%%\r", i)
			time.Sleep(20 * time.Millisecond)
		}
		fmt.Print("done\nनमस्ते\nno newline")
		os.Exit(3)
	case "orphan": // leaves something running that holds the pipe open
		c := exec.Command(os.Args[0], "sleep")
		c.Stdout = os.Stdout
		_ = c.Start()
	case "tree":
		c := exec.Command(os.Args[0], "sleep")
		_ = c.Start()
		fmt.Println("child", c.Process.Pid)
		time.Sleep(20 * time.Second)
	case "sleep":
		time.Sleep(20 * time.Second)
	}
}

func job(arg string, console bool, got *[]string) Job {
	self, _ := os.Executable()
	return Job{Exe: self, Args: []string{arg}, Env: append(os.Environ(), "PROC_CHILD=talk"), Console: console,
		Line: func(s string, again bool) {
			if again {
				s = "~" + s
			}
			*got = append(*got, s)
		}}
}

func TestRunLines(t *testing.T) {
	var got []string
	err := Run(context.Background(), job("lines", false, &got))
	var e *ExitError
	if !errors.As(err, &e) || e.Code != 3 {
		t.Errorf("error %v", err)
	}
	if want := []string{"hello", "green text", "0%", "~50%", "~100%", "~done", "नमस्ते", "no newline"}; !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}

func TestRunConsole(t *testing.T) {
	if wine() {
		t.Skip("Wine does not connect programs to a pseudo console the way Windows does")
	}
	var got []string
	err := Run(context.Background(), job("lines", true, &got))
	var e *ExitError
	if !errors.As(err, &e) || e.Code != 3 {
		t.Errorf("error %v", err)
	}
	all := strings.Join(got, "\n")
	t.Logf("%q", got)
	for _, w := range []string{"hello", "green text", "100%", "done", "no newline"} {
		if !strings.Contains(all, w) {
			t.Errorf("%q is missing", w)
		}
	}
	if strings.Contains(all, "\x1b") {
		t.Error("escape codes left in")
	}
}

func TestRunOrphan(t *testing.T) {
	var got []string
	start := time.Now()
	if err := Run(context.Background(), job("orphan", false, &got)); err != nil {
		t.Error(err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("waited %v for something the program left behind", d)
	}
}

func TestRunCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var got []string
	j := job("tree", false, &got)
	child := 0
	line := j.Line
	j.Line = func(s string, again bool) {
		line(s, again)
		if _, err := fmt.Sscanf(s, "child %d", &child); err == nil {
			cancel()
		}
	}
	start := time.Now()
	if err := Run(ctx, j); !errors.Is(err, context.Canceled) {
		t.Errorf("error %v", err)
	}
	if d := time.Since(start); d > 8*time.Second {
		t.Errorf("cancelling took %v", d)
	}
	time.Sleep(200 * time.Millisecond)
	ps, _ := new(Table).List()
	if child == 0 || len(Tree(ps, child)) != 0 {
		t.Errorf("child %d survived", child)
	}
}

func TestRunMissing(t *testing.T) {
	if err := Run(context.Background(), Job{Exe: "/no/such/program"}); err == nil {
		t.Error("no error")
	}
}
