// Package scan finds everything installed on the machine. Each source reads
// files and the registry directly; none of them starts a package manager.
package scan

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"ximium/internal/sys"
)

// Item is one row in the list.
type Item struct {
	ID        string      `json:"id"`
	Kind      string      `json:"kind"`
	Name      string      `json:"name"`
	Blurb     string      `json:"blurb,omitempty"`
	Version   string      `json:"version,omitempty"`
	Source    string      `json:"source"`
	Publisher string      `json:"publisher,omitempty"`
	Path      string      `json:"path,omitempty"`
	Size      int64       `json:"size,omitempty"`
	When      int64       `json:"when,omitempty"`
	Tool      string      `json:"tool,omitempty"`
	Brand     string      `json:"brand,omitempty"`
	Icon      bool        `json:"icon,omitempty"` // has a real icon to extract
	Dep       bool        `json:"dep,omitempty"`  // installed because something else needed it
	Facts     [][2]string `json:"facts,omitempty"`
	Tags      string      `json:"tags,omitempty"`
	Web       string      `json:"web,omitempty"`
	Can       []string    `json:"can,omitempty"`

	X map[string]string `json:"-"` // what the actions need; never sent to the window
}

func (it *Item) fact(k, v string) {
	if v != "" {
		it.Facts = append(it.Facts, [2]string{k, v})
	}
}

func (it *Item) x(k, v string) {
	if v == "" {
		return
	}
	if it.X == nil {
		it.X = map[string]string{}
	}
	it.X[k] = v
}

// Source finds one kind of thing.
type Source struct {
	ID    string
	Label string
	Slow  bool // looks through whole drives; runs after the others
	Scan  func(ctx context.Context, s *sys.System) ([]Item, error)
	Watch func(s *sys.System) []string // folders whose changes should trigger a rescan
	Tree  bool                         // watch everything below them too
}

// Result is the outcome of the latest run of a source.
type Result struct {
	ID    string  `json:"id"`
	Label string  `json:"label"`
	Items []Item  `json:"items"`
	Ms    float64 `json:"ms"`
	At    int64   `json:"at"`
	Err   string  `json:"err,omitempty"`
	Old   bool    `json:"old,omitempty"` // from the previous session
}

// Engine runs sources and keeps their latest results.
type Engine struct {
	Sys     *sys.System
	Sources []*Source
	Prepare func([]Item) // fills in remembered details before anyone sees the items
	OnDone  func(Result)

	mu      sync.RWMutex
	results map[string]*Result
	running map[string]bool
	waiting map[string][]chan struct{} // callers that need one more run
}

// New makes an engine with every source.
func New(s *sys.System) *Engine {
	return &Engine{Sys: s, Sources: All(s), results: map[string]*Result{}, running: map[string]bool{}, waiting: map[string][]chan struct{}{}}
}

// Scan runs the named sources at the same time and returns when all are done.
// With no names it runs every quick source. A source that is already running
// may have looked too early, so it is run once more and that is waited for.
func (e *Engine) Scan(ctx context.Context, ids ...string) {
	forgetEntries()
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var wg sync.WaitGroup
	for _, src := range e.Sources {
		if len(ids) == 0 && src.Slow || len(ids) > 0 && !want[src.ID] {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.run(ctx, src)
		}()
	}
	wg.Wait()
}

func (e *Engine) run(ctx context.Context, src *Source) {
	e.mu.Lock()
	if e.running[src.ID] {
		done := make(chan struct{})
		e.waiting[src.ID] = append(e.waiting[src.ID], done)
		e.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
		}
		return
	}
	e.running[src.ID] = true
	e.mu.Unlock()
	var serving []chan struct{}
	for {
		start := time.Now()
		items, err := safeScan(ctx, src, e.Sys)
		if items == nil {
			items = []Item{}
		}
		if e.Prepare != nil {
			e.Prepare(items)
		}
		r := &Result{ID: src.ID, Label: src.Label, Items: items, At: time.Now().Unix(),
			Ms: float64(time.Since(start).Microseconds()) / 1000}
		if err != nil {
			r.Err = err.Error()
		}
		e.mu.Lock()
		if err != nil && len(items) == 0 {
			// Keep showing what was there before rather than an empty list.
			if old := e.results[src.ID]; old != nil {
				r.Items = old.Items
			}
		}
		e.results[src.ID] = r
		next := e.waiting[src.ID]
		delete(e.waiting, src.ID)
		if len(next) == 0 {
			delete(e.running, src.ID)
		}
		e.mu.Unlock()
		if e.OnDone != nil {
			e.OnDone(*r)
		}
		for _, c := range serving {
			close(c)
		}
		if len(next) == 0 {
			return
		}
		serving = next
		forgetEntries()
	}
}

// safeScan keeps one odd file on somebody's disk from taking the app down.
func safeScan(ctx context.Context, src *Source, s *sys.System) (items []Item, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%s: %v", src.ID, r)
		}
	}()
	items, err = src.Scan(ctx, s)
	seen := make(map[string]bool, len(items))
	out := items[:0]
	for _, it := range items {
		if it.ID == "" || it.Name == "" || seen[it.ID] {
			continue
		}
		seen[it.ID] = true
		out = append(out, it)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, err
}

// Results returns the latest result of every source, in source order.
func (e *Engine) Results() []Result {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]Result, 0, len(e.results))
	for _, s := range e.Sources {
		if r := e.results[s.ID]; r != nil {
			out = append(out, *r)
		}
	}
	return out
}

// Items returns every item.
func (e *Engine) Items() []Item {
	var out []Item
	for _, r := range e.Results() {
		out = append(out, r.Items...)
	}
	return out
}

// Find returns the item with an id.
func (e *Engine) Find(id string) (Item, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, r := range e.results {
		for i := range r.Items {
			if r.Items[i].ID == id {
				return r.Items[i], true
			}
		}
	}
	return Item{}, false
}

// SetSize records a size worked out after the scan.
func (e *Engine) SetSize(id string, size int64) { e.edit(id, func(it *Item) { it.Size = size }) }

// SetVersion records a version the program itself reported.
func (e *Engine) SetVersion(id, v string) { e.edit(id, func(it *Item) { it.Version = v }) }

// edit changes one item in a copy, because earlier results may still be on
// their way to the window.
func (e *Engine) edit(id string, f func(*Item)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, r := range e.results {
		for i := range r.Items {
			if r.Items[i].ID == id {
				items := append([]Item(nil), r.Items...)
				f(&items[i])
				r.Items = items
				return
			}
		}
	}
}

type savedItem struct {
	Item
	X map[string]string `json:"x,omitempty"`
}

type savedResult struct {
	ID, Label string
	Ms        float64
	At        int64
	Items     []savedItem
}

const cacheVersion = 3

type savedFile struct {
	Version int
	Results []savedResult
}

// Save writes the results so the next start has a list to show at once.
func (e *Engine) Save(path string) error {
	f := savedFile{Version: cacheVersion}
	for _, r := range e.Results() {
		sr := savedResult{ID: r.ID, Label: r.Label, Ms: r.Ms, At: r.At}
		for _, it := range r.Items {
			sr.Items = append(sr.Items, savedItem{it, it.X})
		}
		f.Results = append(f.Results, sr)
	}
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return WriteFile(path, b)
}

// Load reads results saved by an earlier session.
func (e *Engine) Load(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var f savedFile
	if json.Unmarshal(b, &f) != nil || f.Version != cacheVersion {
		return false
	}
	known := map[string]bool{}
	for _, s := range e.Sources {
		known[s.ID] = true
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, sr := range f.Results {
		if !known[sr.ID] || e.results[sr.ID] != nil {
			continue
		}
		r := &Result{ID: sr.ID, Label: sr.Label, Ms: sr.Ms, At: sr.At, Old: true, Items: []Item{}}
		for _, si := range sr.Items {
			si.Item.X = si.X
			r.Items = append(r.Items, si.Item)
		}
		e.results[sr.ID] = r
	}
	return true
}

// WriteFile replaces a file in one step, so a crash never leaves half of it.
func WriteFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(b)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}
