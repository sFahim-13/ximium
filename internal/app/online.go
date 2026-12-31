package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"

	"ximium/internal/proc"
	"ximium/internal/winget"
)

// Hit is something found online that can be installed.
type Hit struct {
	Via     string `json:"via"`  // winget, npm, uv, ollama, brew, cask, flatpak, system
	Name    string `json:"name"` // what to install
	Title   string `json:"title"`
	Version string `json:"version,omitempty"`
	Blurb   string `json:"blurb,omitempty"`
	By      string `json:"by,omitempty"`
	Web     string `json:"web,omitempty"`
	Count   int64  `json:"count,omitempty"` // downloads
}

var reQuery = regexp.MustCompile(`^[\p{L}\p{N} ._@/:+#-]{2,80}$`)

// search asks one online source.
func (a *App) search(ctx context.Context, via, q string) ([]Hit, error) {
	q = strings.TrimSpace(q)
	if !reQuery.MatchString(q) || strings.HasPrefix(q, "-") {
		return nil, errors.New("try a plain name")
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	switch via {
	case "winget":
		return a.searchWinget(ctx, q)
	case "npm":
		return searchNpm(ctx, q)
	case "uv":
		return searchPyPI(ctx, q)
	case "ollama":
		return searchModels(ctx, q)
	}
	return a.unixSearch(ctx, via, q)
}

func (a *App) searchWinget(ctx context.Context, q string) ([]Hit, error) {
	exe := a.winget()
	if exe == "" {
		return nil, errors.New(needWinget)
	}
	var lines []string
	err := proc.Run(ctx, proc.Job{Exe: exe, Args: []string{"search", "--query", q, "--source", "winget", "--count", "40", "--accept-source-agreements", "--disable-interactivity"},
		Env: a.Sys.Environ(nil), Line: func(s string, _ bool) { lines = append(lines, s) }})
	out := []Hit{}
	for _, r := range winget.Table(lines, false) {
		if r.CutID || !reWingetID.MatchString(r.ID) {
			continue
		}
		by, _, _ := strings.Cut(r.ID, ".")
		out = append(out, Hit{Via: "winget", Name: r.ID, Title: r.Name, Version: r.Version, By: by})
	}
	var e *proc.ExitError
	if len(out) == 0 && errors.As(err, &e) && e.Code != 0x8A150014 {
		return nil, wingetErr(err)
	}
	return out, nil
}

func searchNpm(ctx context.Context, q string) ([]Hit, error) {
	res, err := get(ctx, "https://registry.npmjs.org/-/v1/search?size=30&text="+url.QueryEscape(q), "")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var v struct {
		Objects []struct {
			Downloads struct{ Weekly int64 }
			Package   struct {
				Name, Version, Description string
				Publisher                  struct{ Username string }
			}
		}
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(&v); err != nil {
		return nil, err
	}
	out := []Hit{}
	for _, o := range v.Objects {
		p := o.Package
		if reNpmName.MatchString(p.Name) {
			out = append(out, Hit{Via: "npm", Name: p.Name, Title: p.Name, Version: p.Version, Blurb: p.Description, By: p.Publisher.Username,
				Web: "https://www.npmjs.com/package/" + p.Name, Count: o.Downloads.Weekly})
		}
	}
	return out, nil
}

// searchPyPI can only look up exact names; PyPI has no search for programs.
func searchPyPI(ctx context.Context, q string) ([]Hit, error) {
	q = strings.ReplaceAll(q, " ", "-")
	if !rePyName.MatchString(q) {
		return []Hit{}, nil
	}
	v, about, err := pypiInfo(ctx, q)
	if err != nil {
		if strings.Contains(err.Error(), "404") {
			return []Hit{}, nil
		}
		return nil, err
	}
	return []Hit{{Via: "uv", Name: q, Title: q, Version: v, Blurb: about, Web: "https://pypi.org/project/" + q}}, nil
}

var reQuantTag = regexp.MustCompile(`(?i)(?:^|[-._/])((?:UD-)?(?:I?Q[2-8](?:_[A-Z0-9]+)*|F16|BF16|F32))\.gguf$`)

// ollamaRuns has the kinds of model Ollama can do something with. GGUF files
// also exist for speech and pictures, and those only fail after the download.
var ollamaRuns = map[string]string{
	"":                          "",
	"text-generation":           "Writes text",
	"text2text-generation":      "Writes text",
	"image-text-to-text":        "Writes text and reads images",
	"any-to-any":                "Writes text and reads images",
	"visual-question-answering": "Answers questions about images",
	"question-answering":        "Answers questions",
	"summarization":             "Summarises text",
	"translation":               "Translates text",
	"feature-extraction":        "Makes text searchable",
	"sentence-similarity":       "Makes text searchable",
}

// searchModels finds GGUF models on Hugging Face, which Ollama can download
// by address.
func searchModels(ctx context.Context, q string) ([]Hit, error) {
	res, err := get(ctx, "https://huggingface.co/api/models?filter=gguf&sort=downloads&direction=-1&limit=24&search="+url.QueryEscape(q), "")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var v []struct {
		ID        string `json:"id"`
		Downloads int64  `json:"downloads"`
		Pipeline  string `json:"pipeline_tag"`
		Gated     any    `json:"gated"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(&v); err != nil {
		return nil, err
	}
	out := []Hit{}
	for _, m := range v {
		by, name, ok := strings.Cut(m.ID, "/")
		about, runs := ollamaRuns[m.Pipeline]
		if g, _ := m.Gated.(string); !ok || !runs || g != "" || !reModelName.MatchString("hf.co/"+m.ID) {
			continue
		}
		out = append(out, Hit{Via: "ollama", Name: "hf.co/" + m.ID, Title: name, By: by, Blurb: about, Web: "https://huggingface.co/" + m.ID, Count: m.Downloads})
	}
	return out, nil
}

// Quant is one size a model on Hugging Face comes in.
type Quant struct {
	Tag  string `json:"tag"`
	Size int64  `json:"size"`
}

// quants lists the sizes of a model on Hugging Face, smallest first.
func quants(ctx context.Context, repo string) ([]Quant, error) {
	repo = strings.TrimPrefix(repo, "hf.co/")
	if strings.Count(repo, "/") != 1 || !reModelName.MatchString(repo) || strings.Contains(repo, ":") {
		return nil, errors.New("that is not a model on Hugging Face")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := get(ctx, "https://huggingface.co/api/models/"+repo+"/tree/main?recursive=true", "")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var files []struct {
		Path string
		Size int64
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(&files); err != nil {
		return nil, err
	}
	out := []Quant{}
	for _, f := range files {
		m := reQuantTag.FindStringSubmatch(f.Path)
		if m == nil || strings.Contains(strings.ToLower(f.Path), "mmproj") {
			continue
		}
		tag := strings.ToUpper(m[1])
		if strings.HasPrefix(tag, "UD-") {
			tag = "UD-" + tag[3:]
		}
		dup := false
		for _, q := range out {
			dup = dup || q.Tag == tag
		}
		if !dup {
			out = append(out, Quant{tag, f.Size})
		}
	}
	for i := range out {
		for j := i; j > 0 && out[j].Size < out[j-1].Size; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, nil
}
