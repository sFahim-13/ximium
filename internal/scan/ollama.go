package scan

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ximium/internal/catalog"
	"ximium/internal/modelfile"
	"ximium/internal/sys"
)

// OllamaURL is where this computer's Ollama listens.
func OllamaURL(s *sys.System) string {
	h := strings.TrimSuffix(s.Env("OLLAMA_HOST"), "/")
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

// Where Ollama keeps models when Linux runs it as a service.
var ollamaService = []string{"/usr/share/ollama/.ollama/models", "/var/lib/ollama/.ollama/models", "/var/lib/ollama/models", "/var/snap/ollama/common/models"}

// OllamaLocked reports whether the models are in a folder that only the
// service itself can read. Then Ollama has to be asked for them.
func OllamaLocked(s *sys.System) bool {
	if !s.On("linux") || s.Env("OLLAMA_MODELS") != "" {
		return false
	}
	for _, d := range ollamaService {
		if _, err := os.Stat(filepath.Join(s.At(d), "manifests")); errors.Is(err, fs.ErrPermission) {
			return true
		}
	}
	return false
}

// askOllama lists the models that the running Ollama has. It loads none.
func askOllama(ctx context.Context, s *sys.System) []Item {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", OllamaURL(s)+"/api/tags", nil)
	if err != nil {
		return nil
	}
	res, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	var v struct {
		Models []struct {
			Name     string    `json:"name"`
			Modified time.Time `json:"modified_at"`
			Size     int64     `json:"size"`
			Digest   string    `json:"digest"`
			Remote   string    `json:"remote_host"`
			Details  struct {
				Family string `json:"family"`
				Params string `json:"parameter_size"`
				Quant  string `json:"quantization_level"`
			} `json:"details"`
		} `json:"models"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(&v) != nil {
		return nil
	}
	var out []Item
	for _, m := range v.Models {
		name, _, ok := strings.Cut(m.Name, ":")
		if !ok {
			continue
		}
		it := Item{ID: "ollama:" + m.Name, Kind: catalog.Model, Name: m.Name, Source: "ollama", Size: m.Size, Brand: modelfile.Brand(name)}
		if !m.Modified.IsZero() {
			it.When = m.Modified.Unix()
		}
		if from, _, two := strings.Cut(name, "/"); !two {
			it.Web = "https://ollama.com/library/" + name
		} else if !strings.Contains(from, ".") { // others come from Hugging Face and the like
			it.Web = "https://ollama.com/" + name
		}
		if m.Remote != "" {
			it.Blurb = "Runs in Ollama's cloud, not on this PC"
			it.x("cloud", "1")
		}
		modelFacts(&it, m.Details.Params, m.Details.Quant, m.Details.Family, 0, "")
		it.x("model", m.Name)
		it.x("digest", m.Digest)
		out = append(out, it)
	}
	return out
}
