package proc

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The test program doubles as the service being started.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "--ctrl-c" {
		os.Exit(InterruptMain(os.Args[2]))
	}
	switch os.Getenv("PROC_CHILD") {
	case "server":
		serve()
		return
	case "talk":
		talk()
		return
	}
	os.Exit(m.Run())
}

func serve() {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	os.Stdout.WriteString("ready " + l.Addr().String() + "\n")
	sig := make(chan os.Signal, 1)
	notify(sig)
	<-sig
	os.Stdout.WriteString("closing tidily\n")
}

func TestStartFindStop(t *testing.T) {
	log := filepath.Join(t.TempDir(), "logs", "x.log")
	self, _ := os.Executable()
	pid, err := Start(Spec{Exe: self, Args: []string{"-x", "two words", `quote"d`}, Env: append(os.Environ(), "PROC_CHILD=server"), Log: log})
	if err != nil {
		t.Fatal(err)
	}
	var tab Table
	read := func() string { b, _ := os.ReadFile(log); return string(b) }
	wait := func(what string, f func() bool) {
		t.Helper()
		for range 100 {
			if f() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("%s did not happen; log: %s", what, read())
	}
	wait("start", func() bool { return strings.Contains(read(), "ready") })
	ps, err := tab.List()
	if err != nil {
		t.Fatal(err)
	}
	tree := Tree(ps, pid)
	if len(tree) == 0 {
		t.Fatal("not found")
	}
	p := tree[len(tree)-1] // Windows may add a conhost.exe below it
	if wine() {            // cannot tell command lines
		p.Args = []string{self, "-x", "two words", `quote"d`}
	}
	if p.Mem == 0 || len(p.Args) != 4 || p.Args[2] != "two words" || p.Args[3] != `quote"d` || !strings.EqualFold(filepath.Base(p.Exe), filepath.Base(self)) {
		t.Errorf("%+v", p)
	}
	if d := time.Since(time.UnixMilli(p.Start)); d < 0 || d > time.Minute {
		t.Errorf("started %v ago", d)
	}
	found := false
	for _, l := range Listeners() {
		if l.PID == pid && l.Port > 0 || wine() && !found { // cannot tell owners
			found = !l.Open && strings.HasSuffix(strings.TrimSpace(read()), ":"+itoa(l.Port))
		}
	}
	if !found {
		t.Errorf("port not found: %v", Listeners())
	}
	if err := Ask(pid); err != nil {
		t.Fatal(err)
	}
	wait("a tidy stop", func() bool { return strings.Contains(read(), "closing tidily") })
	wait("the exit", func() bool { ps, _ := tab.List(); return len(Tree(ps, pid)) == 0 })

	// A second start keeps the first log.
	pid, err = Start(Spec{Exe: self, Env: append(os.Environ(), "PROC_CHILD=server"), Log: log})
	if err != nil {
		t.Fatal(err)
	}
	wait("second start", func() bool { return strings.Contains(read(), "ready") })
	ps, _ = tab.List()
	tree = Tree(ps, pid)
	for _, p := range tree[len(tree)-1:] {
		wrong := p
		wrong.Start -= 5000
		if err := Kill(wrong); err != nil {
			t.Error(err)
		}
		if ps, _ := tab.List(); len(Tree(ps, pid)) == 0 {
			t.Fatal("killed a program that had only reused the number")
		}
		if err := Kill(p); err != nil {
			t.Fatal(err)
		}
		if err := Kill(p); err != nil {
			t.Error("killing twice:", err)
		}
	}
	wait("the kill", func() bool { ps, _ := tab.List(); return len(Tree(ps, pid)) == 0 })
	if b, _ := os.ReadFile(strings.TrimSuffix(log, ".log") + ".old.log"); !strings.Contains(string(b), "closing tidily") {
		t.Error("the earlier log is gone")
	}
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

// A launcher turns into the program it launches and keeps its number.
func TestLauncher(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("programs do not do that on Windows")
	}
	c := exec.Command("/bin/sh", "-c", "sleep 0.4; exec sleep 20")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Process.Kill(); _ = c.Wait() }()
	var table Table
	args := func() string {
		ps, err := table.List()
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range ps {
			if p.PID == c.Process.Pid {
				return strings.Join(p.Args, " ")
			}
		}
		return ""
	}
	time.Sleep(100 * time.Millisecond)
	if got := args(); !strings.Contains(got, "exec") {
		t.Fatalf("at first: %q", got)
	}
	for end := time.Now().Add(3 * time.Second); args() != "sleep 20"; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("it is still taken for %q", args())
		}
	}
}
