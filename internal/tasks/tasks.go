// Package tasks runs installs, updates and downloads one after another and
// keeps their progress and output.
package tasks

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"ximium/internal/proc"
)

// States of a task.
const (
	Queued    = "queued"
	Running   = "running"
	Done      = "done"
	Failed    = "failed"
	Cancelled = "cancelled"
)

// Task is what the window shows.
type Task struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"` // install, update, uninstall, pull, delete
	Title    string   `json:"title"`
	Item     string   `json:"item,omitempty"`
	Items    []string `json:"items,omitempty"` // when it is about several
	Tool     string   `json:"tool,omitempty"`
	State    string   `json:"state"`
	Step     string   `json:"step,omitempty"`
	Progress float64  `json:"progress"` // 0 to 1, or -1 when not known
	Err      string   `json:"err,omitempty"`
	Note     string   `json:"note,omitempty"` // something worth knowing although it worked
	Fix      *Fix     `json:"fix,omitempty"`
	Added    int64    `json:"added"`
	Started  int64    `json:"started,omitempty"`
	Ended    int64    `json:"ended,omitempty"`
}

// Fix is a button that does something about the note.
type Fix struct {
	Label  string         `json:"label"`
	Method string         `json:"method"`
	Args   map[string]any `json:"args"`
}

// Spec describes a task to add.
type Spec struct {
	Kind, Title, Item, Tool string
	Items                   []string
	Lane                    string // tasks in one lane run one at a time
	Run                     func(ctx context.Context, r *Run) error
}

// Active reports whether the task still has work to do.
func (t *Task) Active() bool { return t.State == Queued || t.State == Running }

const keepLines = 4000

type entry struct {
	Task
	spec   Spec
	cancel context.CancelFunc
	ctx    context.Context
	lines  []string
	first  int // number of the first line still kept
	sent   time.Time
	late   *time.Timer
}

// Manager owns the queue.
type Manager struct {
	Emit func(Task)
	// Words changes the texts that people read, for systems other than Windows.
	Words func(string) string

	mu    sync.Mutex
	list  []*entry
	seq   int
	lanes map[string]bool
}

// Add queues a task. A task for the same thing that is still waiting or
// running is returned instead of adding another.
func (m *Manager) Add(s Spec) Task {
	m.mu.Lock()
	for _, e := range m.list {
		if e.Active() && e.Kind == s.Kind && e.Title == s.Title && e.Item == s.Item {
			t := e.Task
			m.mu.Unlock()
			return t
		}
	}
	m.seq++
	ctx, cancel := context.WithCancel(context.Background())
	e := &entry{spec: s, ctx: ctx, cancel: cancel, Task: Task{ID: "t" + strconv.Itoa(m.seq), Kind: s.Kind, Title: s.Title,
		Item: s.Item, Items: s.Items, Tool: s.Tool, State: Queued, Progress: -1, Added: time.Now().UnixMilli()}}
	m.list = append(m.list, e)
	if len(m.list) > 200 {
		m.trim(100)
	}
	t := e.Task
	m.mu.Unlock()
	m.emit(t)
	m.next()
	return t
}

func (m *Manager) emit(t Task) {
	if m.Emit != nil {
		m.Emit(t)
	}
}

// next starts whatever may start now.
func (m *Manager) next() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lanes == nil {
		m.lanes = map[string]bool{}
	}
	for _, e := range m.list {
		if e.State != Queued || m.lanes[e.spec.Lane] {
			continue
		}
		m.lanes[e.spec.Lane] = true
		e.State, e.Started = Running, time.Now().UnixMilli()
		go m.run(e)
	}
}

func (m *Manager) run(e *entry) {
	m.mu.Lock()
	t := e.Task
	m.mu.Unlock()
	m.emit(t)
	err := safely(func() error { return e.spec.Run(e.ctx, &Run{m: m, e: e}) })
	m.mu.Lock()
	e.Ended = time.Now().UnixMilli()
	e.Step = ""
	switch {
	case e.ctx.Err() != nil || errors.Is(err, context.Canceled):
		e.State = Cancelled
	case err != nil:
		e.State, e.Err = Failed, m.words(sentence(err.Error()))
	default:
		e.State, e.Progress = Done, 1
	}
	if e.late != nil {
		e.late.Stop()
	}
	m.lanes[e.spec.Lane] = false
	t = e.Task
	m.mu.Unlock()
	e.cancel()
	m.emit(t)
	m.next()
}

func (m *Manager) words(s string) string {
	if m.Words == nil {
		return s
	}
	return m.Words(s)
}

func safely(f func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("something went wrong inside Ximium: %v", r)
		}
	}()
	return f()
}

func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s != "" && s[0] >= 'a' && s[0] <= 'z' && !strings.HasPrefix(s, "npm") && !strings.HasPrefix(s, "uv") && !strings.HasPrefix(s, "winget") && !strings.HasPrefix(s, "pip") {
		s = strings.ToUpper(s[:1]) + s[1:]
	}
	return s
}

// List returns all tasks, oldest first.
func (m *Manager) List() []Task {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Task, len(m.list))
	for i, e := range m.list {
		out[i] = e.Task
	}
	return out
}

// Busy counts tasks that are not finished.
func (m *Manager) Busy() (n int) {
	for _, t := range m.List() {
		if t.Active() {
			n++
		}
	}
	return
}

// Cancel stops a task, or takes it out of the queue.
func (m *Manager) Cancel(id string) {
	m.mu.Lock()
	var gone *Task
	for _, e := range m.list {
		if e.ID == id && e.Active() {
			e.cancel()
			if e.State == Queued {
				e.State, e.Ended = Cancelled, time.Now().UnixMilli()
				t := e.Task
				gone = &t
			} else {
				e.Step = "Stopping"
			}
		}
	}
	m.mu.Unlock()
	if gone != nil {
		m.emit(*gone)
	}
}

// Clear forgets finished tasks.
func (m *Manager) Clear() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.trim(0)
}

func (m *Manager) trim(keep int) {
	drop := len(m.list) - keep
	var out []*entry
	for _, e := range m.list {
		if !e.Active() && drop > 0 {
			drop--
			continue
		}
		out = append(out, e)
	}
	m.list = out
}

// Log returns the output from line number from on, and the number of the line
// after the last.
func (m *Manager) Log(id string, from int) ([]string, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.list {
		if e.ID == id {
			from = min(max(from, e.first), e.first+len(e.lines))
			return append([]string{}, e.lines[from-e.first:]...), e.first + len(e.lines)
		}
	}
	return []string{}, 0
}

// Run is what a task uses to report on itself.
type Run struct {
	m *Manager
	e *entry
}

// change edits the task and tells the window, a few times a second at most.
func (r *Run) change(now bool, f func(*Task)) {
	const pause = 150 * time.Millisecond
	r.m.mu.Lock()
	f(&r.e.Task)
	wait := pause - time.Since(r.e.sent)
	if !now && wait > 0 {
		if r.e.late == nil {
			r.e.late = time.AfterFunc(wait, func() {
				r.m.mu.Lock()
				r.e.late = nil
				t, send := r.e.Task, r.e.State == Running
				r.e.sent = time.Now()
				r.m.mu.Unlock()
				if send {
					r.m.emit(t)
				}
			})
		}
		r.m.mu.Unlock()
		return
	}
	r.e.sent = time.Now()
	t := r.e.Task
	r.m.mu.Unlock()
	r.m.emit(t)
}

// Step says what is happening now, and forgets the progress of the last step.
func (r *Run) Step(format string, a ...any) {
	s := r.m.words(fmt.Sprintf(format, a...))
	r.Line("— " + s)
	r.change(true, func(t *Task) { t.Step, t.Progress = s, -1 })
}

// Detail refines the text of the current step without touching the log.
func (r *Run) Detail(s string) {
	s = r.m.words(s)
	r.change(false, func(t *Task) { t.Step = s })
}

// Progress reports how far the current step is, from 0 to 1.
func (r *Run) Progress(f float64) {
	r.change(false, func(t *Task) { t.Progress = max(-1, min(1, f)) })
}

// Item links the task to an item once it is known.
func (r *Run) Item(id string) { r.change(true, func(t *Task) { t.Item = id }) }

// Note leaves a remark on the finished task, with a button if there is one.
func (r *Run) Note(text string, fix *Fix) {
	text = r.m.words(text)
	r.change(true, func(t *Task) { t.Note, t.Fix = text, fix })
}

// Line adds to the log.
func (r *Run) Line(s string) { r.add(s, false) }

func (r *Run) add(s string, again bool) {
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	e := r.e
	if again && len(e.lines) > 0 {
		e.lines[len(e.lines)-1] = s
		return
	}
	e.lines = append(e.lines, s)
	if n := len(e.lines) - keepLines; n > 500 {
		e.lines = append([]string(nil), e.lines[n:]...)
		e.first += n
	}
}

var (
	reSizes   = regexp.MustCompile(`(?i)([\d.,]+)\s*([kmgt]?i?b)\s*/\s*([\d.,]+)\s*([kmgt]?i?b)`)
	rePercent = regexp.MustCompile(`(?:^|[^\d.])(\d{1,3})(?:\.\d+)?\s?%`)
	reBar     = regexp.MustCompile(`^[\s\-\\|/█▉▊▋▌▍▎▏▒░━╸╺─⠀-⣿]*$`)
)

func size(n, unit string) float64 {
	f, _ := strconv.ParseFloat(strings.ReplaceAll(n, ",", "."), 64)
	switch strings.ToLower(unit)[0] {
	case 'k':
		f *= 1 << 10
	case 'm':
		f *= 1 << 20
	case 'g':
		f *= 1 << 30
	case 't':
		f *= 1 << 40
	}
	return f
}

// ParseProgress finds "12.3 MB / 130 MB" or "45%" in a line of output.
func ParseProgress(s string) (frac float64, text string, ok bool) {
	if m := reSizes.FindStringSubmatch(s); m != nil {
		if total := size(m[3], m[4]); total > 0 {
			return min(1, size(m[1], m[2])/total), m[0], true
		}
	}
	if m := rePercent.FindStringSubmatch(s); m != nil {
		n, _ := strconv.Atoi(m[1])
		if n <= 100 {
			return float64(n) / 100, m[1] + "%", true
		}
	}
	return 0, "", false
}

// Exec runs a program, sending its output to the log and any progress it
// prints to the task. watch may be nil; it sees each line first and returns
// true for lines that should not be logged.
func (r *Run) Exec(ctx context.Context, j proc.Job, watch func(line string) bool) error {
	r.Line("> " + show(j.Exe, j.Args))
	label := ""
	r.m.mu.Lock()
	label = r.e.Step
	r.m.mu.Unlock()
	bar := false
	j.Line = func(s string, again bool) {
		if watch != nil && watch(s) {
			return
		}
		if f, text, ok := ParseProgress(s); ok && (again || strings.ContainsAny(s, "█▒░━") || len(s) < 60) {
			r.Progress(f)
			if label != "" && strings.Contains(text, "/") {
				r.Detail(label + " · " + strings.Join(strings.Fields(text), " "))
			}
			r.add(strings.TrimSpace(s), bar)
			bar = true
			return
		}
		if reBar.MatchString(s) {
			return
		}
		r.add(s, again && bar)
		bar = false
	}
	return proc.Run(ctx, j)
}

func show(exe string, args []string) string {
	i := strings.LastIndexAny(exe, `/\`)
	out := strings.TrimSuffix(exe[i+1:], ".exe")
	for _, a := range args {
		if strings.ContainsAny(a, " \t") {
			a = `"` + a + `"`
		}
		out += " " + a
	}
	return out
}
