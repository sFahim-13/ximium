package sys

import (
	"os"
	"path/filepath"
)

// Target is a folder or registry key to watch.
type Target struct {
	ID   string // reported when something changes
	Dir  string
	Tree bool // include everything below
	Hive string
	Key  string
	View int
}

// subfolders lists the folders in a folder, not those behind links.
func subfolders(dir string) []string {
	ents, _ := os.ReadDir(dir)
	var out []string
	for _, e := range ents {
		if e.IsDir() {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}
