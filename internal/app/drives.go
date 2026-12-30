package app

import (
	"io"

	"yapp/internal/ntfs"
	"yapp/internal/scan"
	"yapp/internal/walk"
)

// tableReply is what the copy of Yapp with administrator rights sends back.
type tableReply struct {
	Scan  scan.DriveScan `json:"scan"`
	Error string         `json:"error,omitempty"`
	Done  bool           `json:"done"`
	Drive string         `json:"drive,omitempty"`
}

// readTable indexes one volume and picks out what Yapp lists.
func readTable(r io.ReaderAt, root string, into *scan.DriveScan) error {
	v, err := ntfs.Read(aligned{r}, nil)
	if err != nil {
		return err
	}
	into.Files += int64(v.Files)
	into.Dirs += int64(v.Dirs)
	for _, f := range v.Find(root, walk.Wanted) {
		if len(f.Path) > len(root) && !walk.SkipPath(f.Path[len(root):]) {
			into.Hits = append(into.Hits, walk.Hit{Path: f.Path, Size: f.Size, When: f.When})
		}
	}
	return nil
}

// aligned turns any read into one of whole 4 KB blocks, which is all Windows
// allows on a raw disk.
type aligned struct{ r io.ReaderAt }

const block = 4096

func (a aligned) ReadAt(p []byte, off int64) (int, error) {
	if off%block == 0 && len(p)%block == 0 {
		return a.r.ReadAt(p, off)
	}
	start := off / block * block
	end := (off + int64(len(p)) + block - 1) / block * block
	buf := make([]byte, end-start)
	n, err := a.r.ReadAt(buf, start)
	n -= int(off - start)
	if n <= 0 {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return 0, err
	}
	n = copy(p, buf[off-start:int64(n)+off-start])
	if n == len(p) {
		err = nil
	}
	return n, err
}
