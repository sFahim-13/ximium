// Package fetch downloads the tools that Ximium installs itself on Linux and
// Mac, checks them against their published sums, and unpacks them.
package fetch

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

// ErrSum means that what arrived is not what its maker published.
var ErrSum = errors.New("the download does not match the checksum its maker published, so it was not used")

// Unchecked stands for a sum where the maker published none and something else
// vouches for the download.
const Unchecked = "unchecked"

// slow gives up on a download that brings nothing for this long.
var slow = 60 * time.Second

// File downloads u to a file and checks its SHA-256 sum. A connection that
// breaks is picked up where it left off.
func File(ctx context.Context, web *http.Client, u, sum, file string, progress func(done, total int64)) error {
	if len(sum) != 64 && sum != Unchecked {
		return errors.New("its maker published no checksum, so it cannot be checked")
	}
	f, err := os.Create(file)
	if err != nil {
		return err
	}
	defer f.Close()
	var done, total int64
	for try := 0; ; try++ {
		before := done
		err = part(ctx, web, u, f, &done, &total, progress)
		if err == nil {
			break
		}
		var no *refused
		if ctx.Err() != nil || errors.As(err, &no) {
			return err
		}
		if done > before {
			try = 0
		}
		if try >= 4 {
			return fmt.Errorf("the download broke off: %w", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(try+1) * pause):
		}
	}
	if sum == Unchecked {
		return nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	h := sha256.New()
	if _, err := io.Copy(h, bufio.NewReaderSize(f, 1<<20)); err != nil {
		return err
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), sum) {
		return ErrSum
	}
	return nil
}

var pause = time.Second

// refused is an answer that asking again would not change.
type refused struct{ text string }

func (r *refused) Error() string { return r.text }

func part(ctx context.Context, web *http.Client, u string, f *os.File, done, total *int64, progress func(done, total int64)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Ximium")
	req.Header.Set("Accept-Encoding", "identity")
	if *done > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", *done))
	}
	watch := time.AfterFunc(slow, cancel)
	defer watch.Stop()
	res, err := web.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusPartialContent && *done > 0:
	case res.StatusCode == http.StatusOK: // from the start, whatever was asked for
		*done = 0
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err := f.Truncate(0); err != nil {
			return err
		}
	case res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests:
		return fmt.Errorf("%s answered %s", req.URL.Host, res.Status)
	default:
		return &refused{fmt.Sprintf("%s answered %s", req.URL.Host, res.Status)}
	}
	if res.ContentLength > 0 {
		*total = *done + res.ContentLength
	}
	buf := make([]byte, 256<<10)
	for {
		n, err := res.Body.Read(buf)
		if n > 0 {
			watch.Reset(slow)
			if _, err := f.Write(buf[:n]); err != nil {
				return &refused{err.Error()}
			}
			*done += int64(n)
			if progress != nil {
				progress(*done, *total)
			}
		}
		if err == io.EOF {
			if *total > 0 && *done < *total {
				return io.ErrUnexpectedEOF
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// Unpack extracts an archive into an empty folder. When everything in it lies
// in one folder, that level is left out. name is what the file was called,
// which says what kind it is.
func Unpack(ctx context.Context, file, name, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir) // nothing in an archive can reach out of it
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	switch n := strings.ToLower(name); {
	case strings.HasSuffix(n, ".zip"):
		err = unzip(ctx, f, root)
	case strings.HasSuffix(n, ".tar.gz"), strings.HasSuffix(n, ".tgz"):
		z, e := gzip.NewReader(r)
		if e != nil {
			return e
		}
		err = untar(ctx, z, root)
	case strings.HasSuffix(n, ".tar.bz2"), strings.HasSuffix(n, ".tbz"):
		err = untar(ctx, bzip2.NewReader(r), root)
	case strings.HasSuffix(n, ".tar.zst"):
		z, e := zstd.NewReader(r, zstd.WithDecoderMaxWindow(1<<30))
		if e != nil {
			return e
		}
		defer z.Close()
		err = untar(ctx, z, root)
	default:
		return errors.New("Ximium cannot unpack " + name)
	}
	if err != nil {
		return err
	}
	return lift(dir)
}

func untar(ctx context.Context, r io.Reader, root *os.Root) error {
	t := tar.NewReader(r)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		h, err := t.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		n := path.Clean(h.Name)
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(n, 0o755)
		case tar.TypeReg:
			err = put(root, n, os.FileMode(h.Mode)&0o777|0o600, t)
		case tar.TypeSymlink:
			if !filepath.IsLocal(path.Join(path.Dir(n), h.Linkname)) || path.IsAbs(h.Linkname) {
				return errors.New("the archive holds a link that leads out of it")
			}
			if err = above(root, n); err == nil {
				err = root.Symlink(h.Linkname, n)
			}
		case tar.TypeLink:
			if err = above(root, n); err == nil {
				err = root.Link(path.Clean(h.Linkname), n)
			}
		}
		if err != nil {
			return err
		}
	}
}

func unzip(ctx context.Context, f *os.File, root *os.Root) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	z, err := zip.NewReader(f, st.Size())
	if err != nil {
		return err
	}
	for _, e := range z.File {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n := path.Clean(strings.ReplaceAll(e.Name, `\`, "/"))
		if strings.HasSuffix(e.Name, "/") {
			if err := root.MkdirAll(n, 0o755); err != nil {
				return err
			}
			continue
		}
		in, err := e.Open()
		if err != nil {
			return err
		}
		if e.Mode()&os.ModeSymlink != 0 {
			b, _ := io.ReadAll(io.LimitReader(in, 4096))
			in.Close()
			if to := string(b); path.IsAbs(to) || !filepath.IsLocal(path.Join(path.Dir(n), to)) {
				return errors.New("the archive holds a link that leads out of it")
			}
			if err := above(root, n); err != nil {
				return err
			}
			if err := root.Symlink(string(b), n); err != nil {
				return err
			}
			continue
		}
		mode := e.Mode()&0o777 | 0o600
		if e.CreatorVersion>>8 != 3 { // packed on Windows, which knows no such rights
			mode |= 0o755
		}
		err = put(root, n, mode, in)
		in.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func above(root *os.Root, n string) error {
	if d := path.Dir(n); d != "." {
		return root.MkdirAll(d, 0o755)
	}
	return nil
}

func put(root *os.Root, n string, mode os.FileMode, r io.Reader) error {
	if err := above(root, n); err != nil {
		return err
	}
	f, err := root.OpenFile(n, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// lift takes away a single folder that everything lies in, unless it is an
// app of a Mac.
func lift(dir string) error {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var in []os.DirEntry
	for _, e := range ents {
		if e.Name() != "__MACOSX" {
			in = append(in, e)
		}
	}
	if len(in) != 1 || !in[0].IsDir() || in[0].Name() == "bin" {
		return nil
	}
	if _, err := os.Stat(filepath.Join(dir, in[0].Name(), "Contents", "Info.plist")); err == nil {
		return nil
	}
	tmp := dir + ".lift"
	if err := os.Rename(filepath.Join(dir, in[0].Name()), tmp); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.Rename(tmp, dir)
}
