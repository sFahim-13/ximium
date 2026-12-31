package app

import (
	"bytes"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"ximium/internal/shell"
)

// ServeIcon answers /icon/<item id> with the program's own icon.
func (a *App) ServeIcon(w http.ResponseWriter, r *http.Request) {
	id, err := url.PathUnescape(strings.TrimPrefix(r.URL.EscapedPath(), "/icon/"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	it, ok := a.Eng.Find(id)
	if !ok || !it.Icon {
		http.NotFound(w, r)
		return
	}
	ref := it.X["icon"] + it.X["logo"]
	v, ok := a.icons.Load(ref)
	if !ok {
		b := []byte{}
		if l := it.X["logo"]; l != "" {
			if st, err := os.Stat(l); err == nil && st.Size() < 1<<20 {
				b, _ = os.ReadFile(l)
			}
		} else {
			path, index := splitIcon(it.X["icon"])
			if b, err = shell.Icon(path, index, 48); errors.Is(err, shell.ErrSlow) {
				w.WriteHeader(http.StatusNoContent) // perhaps next time
				return
			}
		}
		v, _ = a.icons.LoadOrStore(ref, b)
	}
	b := v.([]byte)
	if len(b) == 0 {
		w.WriteHeader(http.StatusNoContent) // a program without a picture is no error
		return
	}
	w.Header().Set("Cache-Control", "max-age=86400")
	kind := http.DetectContentType(b)
	if strings.EqualFold(filepath.Ext(it.X["logo"]), ".svg") || strings.HasPrefix(kind, "text/") && bytes.Contains(b[:min(1024, len(b))], []byte("<svg")) {
		kind = "image/svg+xml"
	}
	w.Header().Set("Content-Type", kind)
	_, _ = w.Write(b)
}

// splitIcon separates `C:\x\y.exe,3` into the file and the number.
func splitIcon(s string) (string, int) {
	s = strings.Trim(s, `" `)
	if i := strings.LastIndexByte(s, ','); i > 0 {
		if n, err := strconv.Atoi(strings.TrimSpace(s[i+1:])); err == nil {
			return strings.Trim(s[:i], `" `), n
		}
	}
	return s, 0
}
