package scan

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
)

// Print is a fingerprint of a large file: its size and samples from all over
// it. Models that differ at all differ nearly everywhere, so this tells copies
// from look-alikes without reading gigabytes.
func Print(path string) (string, error) {
	if onlineOnly(path) {
		return "", os.ErrNotExist // looking at it would download it
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	const parts, length = 16, 64 << 10
	h := sha256.New()
	b := make([]byte, length)
	for i := range int64(parts) {
		n, err := f.ReadAt(b, max(0, st.Size()-length)*i/(parts-1))
		if err != nil && err != io.EOF {
			return "", err
		}
		h.Write(b[:n])
	}
	return hex.EncodeToString(h.Sum(nil)[:12]), nil
}
