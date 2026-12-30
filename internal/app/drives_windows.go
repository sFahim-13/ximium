package app

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"

	"yapp/internal/scan"
	"yapp/internal/shell"
	"yapp/internal/sys"
)

// readTables starts a second copy of Yapp with administrator rights that
// reads the file tables and sends back the few paths of interest. Nothing it
// finds is written to disk on the way.
func (a *App) readTables(ctx context.Context) (scan.DriveScan, error) {
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	name := `\\.\pipe\yapp-` + hex.EncodeToString(id)
	l, err := winio.ListenPipe(name, nil)
	if err != nil {
		return scan.DriveScan{}, err
	}
	defer l.Close()
	self, err := os.Executable()
	if err != nil {
		return scan.DriveScan{}, err
	}
	type result struct {
		s   scan.DriveScan
		err error
	}
	got := make(chan result, 2)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		sc := bufio.NewScanner(c)
		sc.Buffer(make([]byte, 1<<20), 256<<20)
		for sc.Scan() {
			var m tableReply
			if json.Unmarshal(sc.Bytes(), &m) != nil {
				continue
			}
			if m.Error != "" {
				got <- result{err: errors.New(m.Error)}
				return
			}
			if m.Done {
				got <- result{s: m.Scan}
				return
			}
			a.Emit("drives", map[string]any{"busy": true, "drive": m.Drive})
		}
		got <- result{err: errors.New("the drive reader stopped early")}
	}()
	go func() {
		code, err := shell.Run(ctx, self, "--drive-scan "+name, !shell.IsAdmin(), true)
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
	if !strings.HasPrefix(pipe, `\\.\pipe\yapp-`) {
		return 2
	}
	wait := 10 * time.Second
	c, err := winio.DialPipe(pipe, &wait)
	if err != nil {
		return 3
	}
	defer c.Close()
	start := time.Now()
	d := scan.DriveScan{Table: true}
	s := sys.Current()
	for _, v := range s.DriveList() {
		if !v.Fixed {
			continue
		}
		if send(c, tableReply{Drive: v.Root[:2]}) != nil {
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
	if send(c, tableReply{Done: true, Scan: d}) != nil {
		return 4
	}
	time.Sleep(200 * time.Millisecond) // let the pipe drain
	return 0
}

func send(c net.Conn, m tableReply) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = c.Write(append(b, '\n'))
	return err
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
