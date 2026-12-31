package shell

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Recycle moves files and folders to the trash, as file managers do:
// specifications.freedesktop.org/trash-spec
func Recycle(paths ...string) error {
	if err := checked(paths); err != nil {
		return err
	}
	for _, p := range paths {
		if err := trash(filepath.Clean(p)); err != nil {
			return err
		}
	}
	return nil
}

func deviceOf(p string) (uint64, error) {
	st, err := os.Lstat(p)
	if err != nil {
		return 0, err
	}
	return uint64(st.Sys().(*syscall.Stat_t).Dev), nil
}

// homeTrash is the one for everything on the drive of the home folder.
func homeTrash() string {
	d := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(d) {
		home, _ := os.UserHomeDir()
		d = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(d, "Trash")
}

func trash(p string) error {
	dev, err := deviceOf(filepath.Dir(p))
	if err != nil {
		return errors.New("it is no longer there")
	}
	if _, err := os.Lstat(p); err != nil {
		return errors.New("it is no longer there")
	}
	home := homeTrash()
	if err := os.MkdirAll(home, 0o700); err == nil {
		if d, err := deviceOf(home); err == nil && d == dev {
			return moveTo(home, p, p)
		}
	}
	// Another drive has a trash of its own at its top.
	top := filepath.Dir(p)
	for top != "/" {
		if d, err := deviceOf(filepath.Dir(top)); err != nil || d != dev {
			break
		}
		top = filepath.Dir(top)
	}
	uid := strconv.Itoa(os.Getuid())
	rel, err := filepath.Rel(top, p)
	if err != nil {
		return err
	}
	shared := filepath.Join(top, ".Trash")
	if st, err := os.Lstat(shared); err == nil && st.IsDir() && st.Mode()&os.ModeSticky != 0 {
		own := filepath.Join(shared, uid)
		if os.Mkdir(own, 0o700) == nil || isDir(own) {
			return moveTo(own, p, rel)
		}
	}
	own := filepath.Join(top, ".Trash-"+uid)
	if err := os.Mkdir(own, 0o700); err != nil && !isDir(own) {
		return fmt.Errorf("the drive it is on has no trash: %w", err)
	}
	return moveTo(own, p, rel)
}

func isDir(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.IsDir()
}

// moveTo puts p into a trash. from is what the trash says about where it was.
func moveTo(can, p, from string) error {
	files, info := filepath.Join(can, "files"), filepath.Join(can, "info")
	for _, d := range []string{files, info} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	base := filepath.Base(p)
	ext := filepath.Ext(base)
	for n := 1; n < 10000; n++ {
		name := base
		if n > 1 {
			name = strings.TrimSuffix(base, ext) + "." + strconv.Itoa(n) + ext
		}
		note := filepath.Join(info, name+".trashinfo")
		f, err := os.OpenFile(note, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(f, "[Trash Info]\nPath=%s\nDeletionDate=%s\n", (&url.URL{Path: from}).EscapedPath(), time.Now().Format("2006-01-02T15:04:05"))
		if e := f.Close(); err == nil {
			err = e
		}
		to := filepath.Join(files, name)
		if _, e := os.Lstat(to); e == nil { // left there without a note
			_ = os.Remove(note)
			continue
		}
		if err == nil {
			err = os.Rename(p, to)
		}
		if err != nil {
			_ = os.Remove(note)
			if errors.Is(err, os.ErrPermission) {
				return fmt.Errorf("%s belongs to the system or to another user", base)
			}
			return err
		}
		return nil
	}
	return errors.New("the trash is full of things with this name")
}
