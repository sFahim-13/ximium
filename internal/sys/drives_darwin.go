package sys

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// RefreshDrives lists the built-in drive and what is plugged in.
func (s *System) RefreshDrives() {
	if !s.shell.real {
		return
	}
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return
	}
	all := make([]unix.Statfs_t, n)
	if n, err = unix.Getfsstat(all, unix.MNT_NOWAIT); err != nil {
		return
	}
	var out []Drive
	var apart []string
	for _, st := range all[:n] {
		dir, fs := unix.ByteSliceToString(st.Mntonname[:]), unix.ByteSliceToString(st.Fstypename[:])
		own := dir == "/" || strings.HasPrefix(dir, "/Volumes/")
		if own && dir != "/" {
			apart = append(apart, dir)
		}
		// Opened disk images are read-only or gone in a minute.
		if !own || st.Blocks == 0 || st.Flags&unix.MNT_LOCAL == 0 || dir != "/" && (st.Flags&unix.MNT_RDONLY != 0 || st.Flags&unix.MNT_DONTBROWSE != 0) {
			continue
		}
		d := Drive{Root: dir, Label: filepath.Base(dir), FS: fs, Fixed: true, Total: st.Blocks * uint64(st.Bsize), Free: st.Bavail * uint64(st.Bsize)}
		if dir == "/" {
			d.Label = startupName()
		}
		out = append(out, d)
	}
	s.mu.Lock()
	s.Drives, s.apart = out, apart
	s.mu.Unlock()
}

// startupName is what the built-in drive is called, usually Macintosh HD. In
// /Volumes there is a link of that name to the top.
func startupName() string {
	ents, _ := os.ReadDir("/Volumes")
	for _, e := range ents {
		if to, err := os.Readlink(filepath.Join("/Volumes", e.Name())); err == nil && to == "/" {
			return e.Name()
		}
	}
	return ""
}

// Memory is how much memory the Mac has.
func Memory() uint64 {
	n, _ := unix.SysctlUint64("hw.memsize")
	return n
}

// OnBattery reports whether a MacBook is unplugged.
func OnBattery() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	b, _ := exec.CommandContext(ctx, "/usr/bin/pmset", "-g", "batt").Output()
	return strings.Contains(string(b), "'Battery Power'")
}
