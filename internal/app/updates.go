package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"ximium/internal/catalog"
	"ximium/internal/proc"
	"ximium/internal/scan"
	"ximium/internal/ver"
	"ximium/internal/winget"
)

// Update is a newer version of an installed item.
type Update struct {
	Latest string `json:"latest"`
	Winget string `json:"winget,omitempty"` // package ID, when winget is the way
}

type updateFile struct {
	At    int64             `json:"at"`
	Items map[string]Update `json:"items"`
	busy  bool
}

func (a *App) loadUpdates() {
	if b, err := os.ReadFile(a.file("updates.json")); err == nil {
		_ = json.Unmarshal(b, &a.updates)
	}
	if a.updates.Items == nil {
		a.updates.Items = map[string]Update{}
	}
}

func (a *App) updatesAt() int64 {
	a.upMu.Lock()
	defer a.upMu.Unlock()
	return a.updates.At
}

func (a *App) updateInfo() map[string]any {
	a.upMu.Lock()
	defer a.upMu.Unlock()
	items := make(map[string]Update, len(a.updates.Items))
	for k, v := range a.updates.Items {
		items[k] = v
	}
	return map[string]any{"at": a.updates.At, "busy": a.updates.busy, "items": items}
}

func (a *App) wingetID(item string) string {
	a.upMu.Lock()
	defer a.upMu.Unlock()
	return a.updates.Items[item].Winget
}

// web fetches from the public registries.
var web = &http.Client{Timeout: 30 * time.Second}

func get(ctx context.Context, u, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Ximium")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	res, err := web.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		return nil, fmt.Errorf("%s answered %s", req.URL.Host, res.Status)
	}
	return res, nil
}

func npmLatest(ctx context.Context, pkg string) (string, error) {
	res, err := get(ctx, "https://registry.npmjs.org/"+strings.Replace(url.PathEscape(pkg), "%40", "@", 1)+"/latest", "")
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var v struct{ Version string }
	err = json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&v)
	return v.Version, err
}

// pypiInfo reads only the start of PyPI's answer; the rest is a list of every
// file ever released.
func pypiInfo(ctx context.Context, pkg string) (version, summary string, err error) {
	res, err := get(ctx, "https://pypi.org/pypi/"+url.PathEscape(pkg)+"/json", "application/json")
	if err != nil {
		return "", "", err
	}
	defer res.Body.Close()
	dec := json.NewDecoder(io.LimitReader(res.Body, 64<<20))
	if _, err := dec.Token(); err != nil {
		return "", "", err
	}
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return "", "", err
		}
		if k == "info" {
			var v struct{ Version, Summary string }
			err := dec.Decode(&v)
			return v.Version, v.Summary, err
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return "", "", err
		}
	}
	return "", "", errors.New("PyPI gave no version")
}

// ollamaRemote returns the digest of the newest build of a library model.
func ollamaRemote(ctx context.Context, model string) (string, error) {
	name, tag, _ := strings.Cut(model, ":")
	if tag == "" {
		tag = "latest"
	}
	if !strings.Contains(name, "/") {
		name = "library/" + name
	}
	if strings.Count(name, "/") != 1 {
		return "", errors.New("not from the Ollama library")
	}
	res, err := get(ctx, "https://registry.ollama.ai/v2/"+name+"/manifests/"+tag, "application/vnd.docker.distribution.manifest.v2+json")
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var v struct{ Config struct{ Digest string } }
	err = json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&v)
	return v.Config.Digest, err
}

// checkUpdates asks the registries what is new. It installs nothing. A silent
// check says nothing when there is no internet.
func (a *App) checkUpdates(ctx context.Context, silent bool) {
	a.upMu.Lock()
	if a.updates.busy {
		a.upMu.Unlock()
		return
	}
	a.updates.busy = true
	a.upMu.Unlock()
	a.Emit("updates", a.updateInfo())

	items := a.Eng.Items()
	found := map[string]Update{}
	var mu sync.Mutex
	asked, failed := 0, 0
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for _, it := range items {
		if !checkable(&it) {
			continue
		}
		asked++
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			u, ok, err := a.newer(ctx, &it)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failed++
			}
			if ok {
				found[it.ID] = u
			}
		}()
	}
	if a.Sys.Unix() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			up := a.systemUpdates(ctx, items)
			mu.Lock()
			for id, u := range up {
				found[id] = u
			}
			mu.Unlock()
		}()
	} else if exe := a.winget(); exe != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			up := a.wingetUpdates(ctx, exe, items)
			mu.Lock()
			for id, u := range up {
				found[id] = u
			}
			mu.Unlock()
		}()
	}
	wg.Wait()

	a.upMu.Lock()
	a.updates.busy = false
	offline := asked > 0 && failed == asked
	if !offline && ctx.Err() == nil {
		a.updates.At, a.updates.Items = time.Now().Unix(), found
	}
	b, _ := json.Marshal(a.updates)
	a.upMu.Unlock()
	if offline && !silent {
		a.notice("error", "Could not check for updates", "The package registries did not answer. Check the internet connection.", "")
	}
	if !offline {
		_ = scan.WriteFile(a.file("updates.json"), b)
	}
	a.Emit("updates", a.updateInfo())
}

func checkable(it *scan.Item) bool {
	switch it.Source {
	case "npm", "pnpm", "bun", "yarn", "volta":
		return !it.Dep && it.X["pinned"] == "" && reNpmName.MatchString(it.X["pkg"])
	case "uv", "pipx", "pip":
		return !it.Dep && it.X["pinned"] == "" && rePyName.MatchString(it.X["pkg"])
	case "ollama":
		return it.X["cloud"] == "" && it.X["digest"] != ""
	case "ximium", "app":
		return it.Version != "" && slices.Contains(it.Can, "update")
	case "standalone":
		return it.Version != "" && it.X["script"] != ""
	}
	return false
}

func (a *App) newer(ctx context.Context, it *scan.Item) (Update, bool, error) {
	var latest string
	var err error
	switch it.Source {
	case "ollama":
		d, err := ollamaRemote(ctx, it.X["model"])
		if err != nil {
			return Update{}, false, nil // private and hf.co models are normal
		}
		return Update{Latest: "newer build"}, d != "" && d != it.X["digest"], nil
	case "uv", "pipx", "pip":
		latest, _, err = pypiInfo(ctx, it.X["pkg"])
	case "ximium", "app", "standalone":
		latest, err = a.ownNewest(ctx, it)
	default:
		latest, err = npmLatest(ctx, it.X["pkg"])
	}
	if err != nil {
		return Update{}, false, err
	}
	return Update{Latest: latest}, ver.Newer(latest, it.Version), nil
}

// wingetUpdates asks winget what it could upgrade and finds those programs in
// the list.
func (a *App) wingetUpdates(ctx context.Context, exe string, items []scan.Item) map[string]Update {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var lines []string
	_ = proc.Run(ctx, proc.Job{Exe: exe, Args: []string{"upgrade", "--source", "winget", "--accept-source-agreements", "--disable-interactivity"}, Env: a.Sys.Environ(nil),
		Line: func(s string, _ bool) { lines = append(lines, s) }})
	return matchUpgrades(winget.Table(lines, true), items)
}

func matchUpgrades(rows []winget.Row, items []scan.Item) map[string]Update {
	out := map[string]Update{}
	for _, r := range rows {
		id := r.ID
		if r.CutID {
			id = "" // see whether the catalogue knows the whole ID
			for _, t := range catalog.Tools {
				for _, m := range t.Install {
					if m.Via == "winget" && strings.HasPrefix(m.Pkg, r.ID) {
						id = m.Pkg
					}
				}
			}
		}
		if id == "" || !reWingetID.MatchString(id) {
			continue
		}
		have := strings.TrimSpace(strings.TrimLeft(r.Version, "<> "))
		for i := range items {
			it := &items[i]
			if it.Source != "windows" {
				continue
			}
			n := it.X["regname"]
			same := n == r.Name || r.CutName && strings.HasPrefix(n, r.Name)
			if t := catalog.Get(it.Tool); !same && t != nil && len(t.Install) > 0 && t.Install[0].Via == "winget" {
				same = strings.EqualFold(t.Install[0].Pkg, id)
			}
			if same && (have == it.Version || r.Version != have || ver.Newer(r.Available, it.Version)) {
				out[it.ID] = Update{Latest: r.Available, Winget: id}
			}
		}
	}
	return out
}

// recheck looks at one item again after an update.
func (a *App) recheck(id string) {
	it, ok := a.Eng.Find(id)
	a.upMu.Lock()
	u, had := a.updates.Items[id]
	a.upMu.Unlock()
	if !had {
		return
	}
	still := false
	switch {
	case !ok || distroSource[it.Source]: // the system has just brought the newest it has
	case checkable(&it):
		if n, yes, err := a.newer(a.ctx, &it); err == nil && yes {
			u, still = n, true
		}
	default:
		still = ver.Newer(u.Latest, it.Version)
	}
	a.upMu.Lock()
	if still {
		a.updates.Items[id] = u
	} else {
		delete(a.updates.Items, id)
	}
	b, _ := json.Marshal(a.updates)
	a.upMu.Unlock()
	_ = scan.WriteFile(a.file("updates.json"), b)
	a.Emit("updates", a.updateInfo())
}
