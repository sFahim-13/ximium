package app

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"

	"ximium/internal/catalog"
	"ximium/internal/scan"
)

// Every tool keeps models in a place of its own, so the same file is often on
// the PC more than once. Ximium says where; what to do about it is up to people.
type copyFile struct {
	Prints map[string]fingerprint `json:"prints"` // by path, so that a file is read only once
	Groups [][]string             `json:"groups"` // items that hold the same model
}

type fingerprint struct {
	Stamp int64  `json:"t"`
	Size  int64  `json:"s"`
	Sum   string `json:"h"`
}

const smallestCopy = 50 << 20

func (a *App) loadCopies() {
	if b, err := os.ReadFile(a.file("copies.json")); err == nil {
		_ = json.Unmarshal(b, &a.copies)
	}
}

func (a *App) copyGroups() [][]string {
	a.copyMu.Lock()
	defer a.copyMu.Unlock()
	return append([][]string{}, a.copies.Groups...)
}

// findCopies looks for them and tells the window when something changed.
func (a *App) findCopies(ctx context.Context) {
	a.copyMu.Lock()
	old := a.copies
	a.copyMu.Unlock()
	next := compare(ctx, a.Eng.Items(), old)
	was, _ := json.Marshal(old)
	now, err := json.Marshal(next)
	if err != nil || ctx.Err() != nil || string(was) == string(now) {
		return
	}
	a.copyMu.Lock()
	a.copies = next
	a.copyMu.Unlock()
	_ = scan.WriteFile(a.file("copies.json"), now)
	a.Emit("copies", a.copyGroups())
}

// compare groups the models whose main files are the same.
func compare(ctx context.Context, items []scan.Item, old copyFile) copyFile {
	type file struct {
		id, path string
		os.FileInfo
	}
	sizes := map[int64][]file{}
	for _, it := range items {
		p := it.X["weights"]
		if it.Kind != catalog.Model || p == "" {
			continue
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Size() >= smallestCopy {
			sizes[st.Size()] = append(sizes[st.Size()], file{it.ID, p, st})
		}
	}
	next := copyFile{Prints: map[string]fingerprint{}}
	for _, l := range sizes {
		if len(l) < 2 {
			continue
		}
		same := map[string][]file{}
		for _, f := range l {
			e, ok := old.Prints[f.path]
			if !ok || e.Stamp != f.ModTime().UnixMilli() || e.Size != f.Size() {
				e = fingerprint{Stamp: f.ModTime().UnixMilli(), Size: f.Size(), Sum: quietly(func() string { s, _ := scan.Print(f.path); return s })}
			}
			if ctx.Err() != nil {
				return next
			}
			if e.Sum == "" {
				continue
			}
			next.Prints[f.path] = e
			// One file with several names takes its space only once.
			if !slices.ContainsFunc(same[e.Sum], func(o file) bool { return os.SameFile(o.FileInfo, f.FileInfo) }) {
				same[e.Sum] = append(same[e.Sum], f)
			}
		}
		for _, l := range same {
			if len(l) > 1 {
				var ids []string
				for _, f := range l {
					ids = append(ids, f.id)
				}
				slices.Sort(ids)
				next.Groups = append(next.Groups, ids)
			}
		}
	}
	slices.SortFunc(next.Groups, func(a, b []string) int { return strings.Compare(a[0], b[0]) })
	return next
}
