package app

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"ximium/internal/scan"
	"ximium/internal/shell"
	"ximium/internal/sys"
)

// inbox is a one-way pipe that one other program can write to.
type inbox struct {
	name string
	h    windows.Handle
}

func newInbox() (*inbox, error) {
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	b := &inbox{name: pipePrefix + hex.EncodeToString(id)}
	n, err := windows.UTF16PtrFromString(b.name)
	if err != nil {
		return nil, err
	}
	b.h, err = windows.CreateNamedPipe(n, windows.PIPE_ACCESS_INBOUND|windows.FILE_FLAG_FIRST_PIPE_INSTANCE,
		windows.PIPE_TYPE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS, 1, 0, 64<<10, 0, nil)
	return b, err
}

// open waits for the other program.
func (b *inbox) open() (*os.File, error) {
	if err := windows.ConnectNamedPipe(b.h, nil); err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
		windows.CloseHandle(b.h)
		return nil, err
	}
	return os.NewFile(uintptr(b.h), b.name), nil
}

// giveUp ends the wait in open when the other program never came.
func (b *inbox) giveUp() {
	if f, err := openPipe(b.name); err == nil {
		f.Close()
	}
}

const pipePrefix = `\\.\pipe\ximium-`

// openPipe opens a pipe for writing. Whoever made it learns nothing about, and
// can do nothing with, the rights of this program.
func openPipe(name string) (*os.File, error) {
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(n, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.SECURITY_SQOS_PRESENT|windows.SECURITY_ANONYMOUS, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), name), nil
}

// readTables starts a second copy of Ximium with administrator rights that
// reads the file tables and sends back the few paths of interest. Nothing it
// finds is written to disk on the way.
func (a *App) readTables(ctx context.Context) (scan.DriveScan, error) {
	self, err := os.Executable()
	if err != nil {
		return scan.DriveScan{}, err
	}
	in, err := newInbox()
	if err != nil {
		return scan.DriveScan{}, err
	}
	defer in.giveUp()
	type result struct {
		s   scan.DriveScan
		err error
	}
	got := make(chan result, 2)
	go func() {
		f, err := in.open()
		if err != nil {
			return
		}
		defer f.Close() // makes the other copy stop, should it still be busy
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 256<<20)
		for sc.Scan() && ctx.Err() == nil {
			var m tableReply
			if json.Unmarshal(sc.Bytes(), &m) != nil {
				continue
			}
			if m.Done {
				got <- result{s: m.Scan}
				return
			}
			if m.Drive != "" {
				a.Emit("drives", map[string]any{"busy": true, "drive": m.Drive})
			}
		}
		got <- result{err: errors.New("the drive reader stopped early")}
	}()
	go func() {
		code, err := shell.Run(ctx, self, "--drive-scan "+in.name, !shell.IsAdmin(), true)
		if err == nil && code != 0 {
			err = fmt.Errorf("the drive reader ended with code %d", code)
		}
		if err != nil {
			got <- result{err: err}
		}
	}()
	select {
	case r := <-got:
		return r.s, r.err
	case <-ctx.Done():
		return scan.DriveScan{}, ctx.Err()
	}
}

// DriveScanMain is the copy with administrator rights.
func DriveScanMain(pipe string) int {
	if !strings.HasPrefix(pipe, pipePrefix) {
		return 2
	}
	c, err := openPipe(pipe)
	if err != nil {
		return 3
	}
	defer c.Close()
	var mu sync.Mutex
	send := func(m tableReply) error {
		b, err := json.Marshal(m)
		if err != nil {
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		_, err = c.Write(append(b, '\n'))
		return err
	}
	go func() { // Ximium cannot end a program with more rights than its own
		for {
			time.Sleep(700 * time.Millisecond)
			if send(tableReply{}) != nil {
				os.Exit(4)
			}
		}
	}()
	start := time.Now()
	d := scan.DriveScan{Table: true}
	s := sys.Current()
	for _, v := range s.DriveList() {
		if !v.Fixed {
			continue
		}
		if send(tableReply{Drive: v.Root[:2]}) != nil {
			return 4 // nobody is listening any more
		}
		if v.FS == "NTFS" && readVolume(v.Root, &d) == nil {
			continue
		}
		// ReFS, exFAT and anything unreadable: go folder by folder.
		w := scan.WalkRoot(context.Background(), s, v.Root)
		d.Hits, d.Files, d.Dirs = append(d.Hits, w.Hits...), d.Files+w.Files, d.Dirs+w.Dirs
	}
	d.Ms, d.At = time.Since(start).Milliseconds(), time.Now().Unix()
	if send(tableReply{Done: true, Scan: d}) != nil {
		return 4
	}
	time.Sleep(200 * time.Millisecond) // let the pipe drain
	return 0
}

func readVolume(root string, d *scan.DriveScan) error {
	p, err := windows.UTF16PtrFromString(`\\.\` + root[:2])
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(h), root)
	defer f.Close()
	return readTable(f, root, d)
}
