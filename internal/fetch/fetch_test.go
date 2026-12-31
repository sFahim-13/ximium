package fetch

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func TestFile(t *testing.T) {
	pause = time.Millisecond
	data := bytes.Repeat([]byte("ximium "), 200000)
	breaks := 2
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gone" {
			http.NotFound(w, r)
			return
		}
		from := 0
		if s, ok := strings.CutPrefix(r.Header.Get("Range"), "bytes="); ok {
			from, _ = strconv.Atoi(strings.TrimSuffix(s, "-"))
			w.Header().Set("Content-Length", strconv.Itoa(len(data)-from))
			w.WriteHeader(206)
		} else {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		}
		if breaks > 0 { // the connection drops in the middle
			breaks--
			_, _ = w.Write(data[from : from+400000])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}
		_, _ = w.Write(data[from:])
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "x")
	var last, total int64
	if err := File(context.Background(), srv.Client(), srv.URL+"/x", sum(data), file, func(d, all int64) { last, total = d, all }); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(file)
	if !bytes.Equal(got, data) || last != int64(len(data)) || total != last || breaks != 0 {
		t.Errorf("%d bytes, last %d of %d, %d breaks left", len(got), last, total, breaks)
	}
	if err := File(context.Background(), srv.Client(), srv.URL+"/x", sum([]byte("other")), file, nil); !errors.Is(err, ErrSum) {
		t.Errorf("a wrong sum gave %v", err)
	}
	if err := File(context.Background(), srv.Client(), srv.URL+"/x", "no_check", file, nil); err == nil {
		t.Error("no sum was accepted")
	}
	if err := File(context.Background(), srv.Client(), srv.URL+"/gone", sum(data), file, nil); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("a missing file gave %v", err)
	}
}

type entry struct {
	name, text, link string
	mode             int64
}

func tarball(list []entry) []byte {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, e := range list {
		h := &tar.Header{Name: e.name, Mode: e.mode, Size: int64(len(e.text)), Typeflag: tar.TypeReg}
		if e.link != "" {
			h.Typeflag, h.Linkname = tar.TypeSymlink, e.link
		}
		_ = w.WriteHeader(h)
		_, _ = w.Write([]byte(e.text))
	}
	w.Close()
	return b.Bytes()
}

func TestUnpack(t *testing.T) {
	list := []entry{{"tool-1.2/bin/tool", "#!/bin/sh\n", "", 0o755}, {"tool-1.2/lib/a.txt", "hello", "", 0o644}, {"tool-1.2/bin/link", "", "../lib/a.txt", 0}}
	raw := tarball(list)
	var gz, zst, zp bytes.Buffer
	g := gzip.NewWriter(&gz)
	_, _ = g.Write(raw)
	g.Close()
	z, _ := zstd.NewWriter(&zst)
	_, _ = z.Write(raw)
	z.Close()
	p := zip.NewWriter(&zp)
	for _, e := range list {
		h := &zip.FileHeader{Name: e.name}
		h.SetMode(os.FileMode(e.mode))
		text := e.text
		if e.link != "" {
			h.SetMode(os.ModeSymlink | 0o777)
			text = e.link
		}
		w, _ := p.CreateHeader(h)
		_, _ = w.Write([]byte(text))
	}
	p.Close()
	for name, data := range map[string][]byte{"a.tar.gz": gz.Bytes(), "a.tar.zst": zst.Bytes(), "a.zip": zp.Bytes()} {
		tmp := t.TempDir()
		file, dir := filepath.Join(tmp, "file"), filepath.Join(tmp, "out")
		_ = os.WriteFile(file, data, 0o644)
		if err := Unpack(context.Background(), file, name, dir); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if st, err := os.Stat(filepath.Join(dir, "bin", "tool")); err != nil || st.Mode()&0o111 == 0 {
			t.Errorf("%s: the program is missing or cannot run: %v", name, err)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "bin", "link")); string(b) != "hello" {
			t.Errorf("%s: the link leads to %q", name, b)
		}
	}
}

func TestUnpackStaysInside(t *testing.T) {
	for _, bad := range [][]entry{
		{{"../../evil", "x", "", 0o644}},
		{{"a/link", "", "../../..", 0}, {"a/link/evil", "x", "", 0o644}},
		{{"link", "", "/etc", 0}},
	} {
		tmp := t.TempDir()
		var gz bytes.Buffer
		g := gzip.NewWriter(&gz)
		_, _ = g.Write(tarball(bad))
		g.Close()
		file := filepath.Join(tmp, "file")
		_ = os.WriteFile(file, gz.Bytes(), 0o644)
		if err := Unpack(context.Background(), file, "a.tgz", filepath.Join(tmp, "in", "out")); err == nil {
			t.Errorf("%v was unpacked", bad[0])
		}
		if _, err := os.Stat(filepath.Join(tmp, "evil")); err == nil {
			t.Error("a file landed outside")
		}
	}
}
