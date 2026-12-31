package sys

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Most folders one tree may have before the rest of it goes unwatched.
const maxWatched = 1000

// Watch reports changes until ctx ends. Linux says when a name appears or
// goes; nothing is polled.
func Watch(ctx context.Context, targets []Target, changed func(id string)) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		<-ctx.Done()
		return
	}
	f := os.NewFile(uintptr(fd), "inotify")
	type spot struct {
		dir  string
		id   string
		tree bool
	}
	spots := map[int][]spot{} // one number can stand for several targets
	var add func(s spot)
	add = func(s spot) {
		if len(spots) > maxWatched*4 {
			return
		}
		wd, err := unix.InotifyAddWatch(fd, s.dir, unix.IN_CREATE|unix.IN_DELETE|unix.IN_MOVED_FROM|unix.IN_MOVED_TO|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF|unix.IN_ONLYDIR)
		if err != nil || slices.Contains(spots[wd], s) {
			return
		}
		spots[wd] = append(spots[wd], s)
		if s.tree {
			for _, d := range subfolders(s.dir) {
				add(spot{d, s.id, true})
			}
		}
	}
	for _, t := range targets {
		if t.Dir != "" {
			add(spot{t.Dir, t.ID, t.Tree})
		}
	}
	stop := context.AfterFunc(ctx, func() { f.Close() })
	defer stop()
	buf := make([]byte, 64<<10)
	for {
		n, err := f.Read(buf)
		if err != nil {
			f.Close()
			<-ctx.Done()
			return
		}
		var ids []string
		for off := 0; off+unix.SizeofInotifyEvent <= n; {
			e := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off]))
			name := unix.ByteSliceToString(buf[off+unix.SizeofInotifyEvent : off+unix.SizeofInotifyEvent+int(e.Len)])
			off += unix.SizeofInotifyEvent + int(e.Len)
			for _, s := range slices.Clone(spots[int(e.Wd)]) {
				if !slices.Contains(ids, s.id) && e.Mask&unix.IN_IGNORED == 0 {
					ids = append(ids, s.id)
				}
				if s.tree && e.Mask&unix.IN_ISDIR != 0 && e.Mask&(unix.IN_CREATE|unix.IN_MOVED_TO) != 0 {
					add(spot{filepath.Join(s.dir, name), s.id, true})
				}
			}
			if e.Mask&unix.IN_IGNORED != 0 {
				delete(spots, int(e.Wd))
			}
		}
		for _, id := range ids {
			changed(id)
		}
	}
}
