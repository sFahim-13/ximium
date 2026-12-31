package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"ximium/internal/live"
	"ximium/internal/proc"
	"ximium/internal/scan"
	"ximium/internal/shell"
	"ximium/internal/sys"
	"ximium/internal/tasks"
)

// ollamaURL is where this PC's Ollama listens.
func (a *App) ollamaURL() string {
	h := strings.TrimSuffix(a.Sys.Env("OLLAMA_HOST"), "/")
	if h == "" {
		return "http://127.0.0.1:11434"
	}
	if !strings.Contains(h, "://") {
		h = "http://" + h
	}
	scheme, rest, _ := strings.Cut(h, "://")
	host, port, err := net.SplitHostPort(rest)
	if err != nil {
		host, port = strings.Trim(rest, "[]"), ""
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		port = "11434"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}

func ollamaCall(ctx context.Context, base, method, path string, body any) (*http.Response, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := local.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 400 {
		defer res.Body.Close()
		var e struct{ Error string }
		b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			return nil, errors.New("Ollama: " + e.Error)
		}
		return nil, fmt.Errorf("Ollama answered %s", res.Status)
	}
	return res, nil
}

// ollamaLoaded lists the models in memory. Asking does not load anything.
func ollamaLoaded(ctx context.Context, base string) []live.Loaded {
	ctx, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
	defer cancel()
	res, err := ollamaCall(ctx, base, "GET", "/api/ps", nil)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	var v struct {
		Models []struct {
			Name    string    `json:"name"`
			Size    int64     `json:"size"`
			VRAM    int64     `json:"size_vram"`
			Expires time.Time `json:"expires_at"`
		} `json:"models"`
	}
	if json.NewDecoder(res.Body).Decode(&v) != nil {
		return nil
	}
	var out []live.Loaded
	for _, m := range v.Models {
		l := live.Loaded{Name: m.Name, Size: m.Size, VRAM: m.VRAM}
		if !m.Expires.IsZero() && time.Until(m.Expires) < 100*24*time.Hour {
			l.Until = m.Expires.Unix()
		}
		out = append(out, l)
	}
	return out
}

// unload frees the memory a model takes up. A request without a prompt and
// with no time to live never loads anything.
func (a *App) unload(model string) error {
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	res, err := ollamaCall(ctx, a.ollamaURL(), "POST", "/api/generate", map[string]any{"model": model, "keep_alive": 0, "stream": false})
	if err != nil {
		return err
	}
	res.Body.Close()
	a.wake()
	return nil
}

func (a *App) runModel(it *scan.Item) error {
	if a.settings().HoldGPU {
		return errors.New("GPU hold is on, so Ximium will not load a model. Turn it off at the bottom of the window first")
	}
	ollama := a.ollamaExe()
	if ollama == "" {
		return errors.New("Ollama is not installed")
	}
	return shell.Terminal(a.Sys.Home, a.Sys.Environ(nil), "", []string{ollama, "run", it.X["model"]})
}

func (a *App) ollamaExe() string {
	for _, it := range a.Eng.Items() {
		if it.Tool == "ollama" && it.X["exe"] != "" && sys.Exists(it.X["exe"]) {
			return it.X["exe"]
		}
	}
	return a.Sys.Which("ollama")
}

// ollamaUp makes sure the Ollama server answers. stop undoes what it did.
func (a *App) ollamaUp(ctx context.Context) (stop func(), err error) {
	base := a.ollamaURL()
	alive := func() bool {
		c, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
		res, err := ollamaCall(c, base, "GET", "/api/version", nil)
		if err != nil {
			return false
		}
		res.Body.Close()
		return true
	}
	if alive() {
		return func() {}, nil
	}
	exe := a.ollamaExe()
	if exe == "" {
		return nil, errors.New("Ollama is not installed")
	}
	// Only files are moved here, so the graphics card is always kept out of it.
	pid, err := proc.Start(proc.Spec{Exe: exe, Args: []string{"serve"}, Dir: a.Sys.Home, Env: a.Sys.Environ(gpuOff),
		Log: a.logPath(&scan.Item{Tool: "ollama"})})
	if err != nil {
		return nil, err
	}
	stop = func() {
		ps, _ := a.table.List()
		for _, p := range proc.Tree(ps, pid) {
			_ = proc.Kill(p)
		}
		a.wake()
	}
	for start := time.Now(); time.Since(start) < 30*time.Second; {
		if alive() {
			return stop, nil
		}
		select {
		case <-ctx.Done():
			stop()
			return nil, ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
	stop()
	return nil, errors.New("Ollama did not start. " + lastWords(a.logPath(&scan.Item{Tool: "ollama"})))
}

func (a *App) deleteModel(ctx context.Context, model string) error {
	if err := check(reModelName, model); err != nil {
		return err
	}
	stop, err := a.ollamaUp(ctx)
	if err != nil {
		return err
	}
	defer stop()
	res, err := ollamaCall(ctx, a.ollamaURL(), "DELETE", "/api/delete", map[string]any{"model": model})
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}

// pull downloads a model through Ollama.
func (a *App) pull(model string) (tasks.Task, error) {
	if err := check(reModelName, model); err != nil {
		return tasks.Task{}, err
	}
	if a.ollamaExe() == "" {
		return tasks.Task{}, errors.New("install Ollama first; it downloads and runs these models")
	}
	return a.Tasks.Add(tasks.Spec{Kind: "pull", Title: model, Tool: "ollama", Lane: "models", Run: func(ctx context.Context, r *tasks.Run) error {
		r.Step("Asking Ollama for %s", model)
		stop, err := a.ollamaUp(ctx)
		if err != nil {
			return err
		}
		defer stop()
		res, err := ollamaCall(ctx, a.ollamaURL(), "POST", "/api/pull", map[string]any{"model": model, "stream": true})
		if err != nil {
			return pullErr(err)
		}
		defer res.Body.Close()
		if err := a.followPull(r, res.Body); err != nil {
			return pullErr(err)
		}
		a.Eng.Scan(a.ctx, "ollama")
		full := model
		if !strings.Contains(full[strings.LastIndexByte(full, '/')+1:], ":") {
			full += ":latest"
		}
		r.Item("ollama:" + full)
		a.recheck("ollama:" + full)
		return nil
	}}), nil
}

func pullErr(err error) error {
	s := err.Error()
	switch {
	case strings.Contains(s, "file does not exist") || strings.Contains(s, "pull model manifest"):
		return errors.New("Ollama has no model with that name")
	case strings.Contains(s, "newer version of Ollama"):
		return errors.New("this model needs a newer Ollama. Update Ollama and try again")
	case strings.Contains(s, "no such host") || strings.Contains(s, "dial tcp"):
		return errors.New("Ollama could not reach the internet. Check the connection and try again")
	case strings.Contains(s, "not enough space") || strings.Contains(s, "no space left"):
		return errors.New("there is not enough free space on the drive")
	}
	return err
}

// followPull reads Ollama's progress messages until the download is complete.
func (a *App) followPull(r *tasks.Run, body io.Reader) error {
	type part struct{ total, done int64 }
	parts := map[string]part{}
	var speed meter
	last := ""
	checked := false
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	ok := false
	for sc.Scan() {
		var m struct {
			Status, Digest, Error string
			Total, Completed      int64
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if m.Error != "" {
			return errors.New(m.Error)
		}
		if m.Digest != "" && m.Total > 0 {
			parts[m.Digest] = part{m.Total, m.Completed}
			var total, done int64
			for _, p := range parts {
				total, done = total+p.total, done+p.done
			}
			if !checked && total > 100<<20 {
				checked = true
				if free := a.freeSpace(scan.OllamaModels(a.Sys)); free > 0 && uint64(total-done) > free {
					return fmt.Errorf("this model needs %s, and the drive has %s free", bytesText(total-done), bytesText(int64(free)))
				}
			}
			r.Progress(float64(done) / float64(total))
			r.Detail(speed.text(done, total))
			continue
		}
		if m.Status != "" && m.Status != last {
			last = m.Status
			r.Line(m.Status)
			switch {
			case strings.HasPrefix(m.Status, "verifying"):
				r.Detail("Checking the download")
				r.Progress(-1)
			case m.Status == "success":
				ok = true
			}
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if !ok {
		return errors.New("the download stopped before it was complete. Try again to continue where it left off")
	}
	return nil
}

func (a *App) freeSpace(path string) uint64 {
	a.Sys.RefreshDrives()
	for _, d := range a.Sys.DriveList() {
		if sys.Under(path, d.Root) {
			return d.Free
		}
	}
	return 0
}

// meter works out a steady download speed and the time that is left.
type meter struct {
	at   time.Time
	done int64
	rate float64
}

func (m *meter) text(done, total int64) string {
	now := time.Now()
	if m.at.IsZero() {
		m.at, m.done = now, done
	} else if d := now.Sub(m.at).Seconds(); d >= 1 {
		r := float64(done-m.done) / d
		if m.rate == 0 {
			m.rate = r
		} else {
			m.rate = m.rate*0.7 + r*0.3
		}
		m.at, m.done = now, done
	}
	s := bytesText(done) + " of " + bytesText(total)
	if m.rate > 1<<10 {
		s += " · " + bytesText(int64(m.rate)) + "/s"
		if left := float64(total-done) / m.rate; left < 100*3600 {
			s += " · " + leftText(int(left)) + " left"
		}
	}
	return s
}

func leftText(sec int) string {
	switch {
	case sec < 60:
		return fmt.Sprintf("%d s", max(1, sec))
	case sec < 3600:
		return fmt.Sprintf("%d min", (sec+30)/60)
	}
	return fmt.Sprintf("%d h %d min", sec/3600, sec%3600/60)
}

func bytesText(n int64) string {
	f := float64(n)
	for _, u := range []string{"B", "KB", "MB", "GB"} {
		if f < 1000 || u == "GB" {
			if f < 10 && u != "B" {
				return fmt.Sprintf("%.1f %s", f, u)
			}
			return fmt.Sprintf("%.0f %s", f, u)
		}
		f /= 1024
	}
	return ""
}
