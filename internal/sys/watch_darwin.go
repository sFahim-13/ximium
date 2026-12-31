package sys

import (
	"context"
	"slices"

	"golang.org/x/sys/unix"
)

// Most folders one tree may have before the rest of it goes unwatched. Each
// takes an open file.
const maxWatched = 300

// Watch reports changes until ctx ends. macOS says when a name appears or
// goes; nothing is polled.
func Watch(ctx context.Context, targets []Target, changed func(id string)) {
	kq, err := unix.Kqueue()
	if err != nil {
		<-ctx.Done()
		return
	}
	unix.CloseOnExec(kq)
	type spot struct {
		dir  string
		id   string
		tree bool
	}
	spots := map[int]spot{}
	seen := map[spot]bool{}
	var add func(s spot)
	add = func(s spot) {
		if seen[s] || len(spots) > maxWatched*3 {
			return
		}
		fd, err := unix.Open(s.dir, unix.O_EVTONLY|unix.O_CLOEXEC|unix.O_DIRECTORY, 0)
		if err != nil {
			return
		}
		var e unix.Kevent_t
		unix.SetKevent(&e, fd, unix.EVFILT_VNODE, unix.EV_ADD|unix.EV_CLEAR)
		e.Fflags = unix.NOTE_WRITE | unix.NOTE_DELETE | unix.NOTE_RENAME
		if _, err := unix.Kevent(kq, []unix.Kevent_t{e}, nil, nil); err != nil {
			unix.Close(fd)
			return
		}
		spots[fd], seen[s] = s, true
		if s.tree {
			for _, d := range subfolders(s.dir) {
				add(spot{d, s.id, true})
			}
		}
	}
	const wake = 1
	var user unix.Kevent_t
	unix.SetKevent(&user, wake, unix.EVFILT_USER, unix.EV_ADD|unix.EV_CLEAR)
	_, _ = unix.Kevent(kq, []unix.Kevent_t{user}, nil, nil)
	for _, t := range targets {
		if t.Dir != "" {
			add(spot{t.Dir, t.ID, t.Tree})
		}
	}
	stop := context.AfterFunc(ctx, func() {
		user.Flags, user.Fflags = 0, unix.NOTE_TRIGGER
		_, _ = unix.Kevent(kq, []unix.Kevent_t{user}, nil, nil)
	})
	defer func() {
		stop()
		for fd := range spots {
			unix.Close(fd)
		}
		unix.Close(kq)
	}()
	events := make([]unix.Kevent_t, 32)
	for ctx.Err() == nil {
		n, err := unix.Kevent(kq, nil, events, nil)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			<-ctx.Done()
			return
		}
		var ids []string
		for _, e := range events[:n] {
			fd := int(e.Ident)
			s, ok := spots[fd]
			if e.Filter != unix.EVFILT_VNODE || !ok {
				continue
			}
			if !slices.Contains(ids, s.id) {
				ids = append(ids, s.id)
			}
			switch {
			case e.Fflags&(unix.NOTE_DELETE|unix.NOTE_RENAME) != 0:
				unix.Close(fd)
				delete(spots, fd)
				delete(seen, s)
			case s.tree:
				for _, d := range subfolders(s.dir) {
					add(spot{d, s.id, true})
				}
			}
		}
		for _, id := range ids {
			changed(id)
		}
	}
}
