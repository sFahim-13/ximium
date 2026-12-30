package scan

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"yapp/internal/catalog"
	"yapp/internal/modelfile"
	"yapp/internal/sys"
)

func fileSize(p string) int64 {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return 0
	}
	return st.Size()
}

// OllamaModels returns the folder Ollama keeps models in.
func OllamaModels(s *sys.System) string {
	if d := s.Env("OLLAMA_MODELS"); d != "" {
		return d
	}
	return filepath.Join(s.Home, ".ollama", "models")
}

type ollamaManifest struct {
	Config struct {
		Digest string `json:"digest"`
		Size   int64  `json:"size"`
	} `json:"config"`
	Layers []struct {
		MediaType string `json:"mediaType"`
		Digest    string `json:"digest"`
		Size      int64  `json:"size"`
	} `json:"layers"`
}

func ollamaBlob(root, digest string) string {
	return filepath.Join(root, "blobs", strings.Replace(digest, ":", "-", 1))
}

func scanOllama(_ context.Context, s *sys.System) ([]Item, error) {
	root := OllamaModels(s)
	man := filepath.Join(root, "manifests")
	var files []string
	_ = filepath.WalkDir(man, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.HasPrefix(d.Name(), ".") {
			files = append(files, p)
		}
		return nil
	})
	return gather(files, func(p string) []Item {
		rel, err := filepath.Rel(man, p)
		if err != nil {
			return nil
		}
		part := strings.Split(filepath.ToSlash(rel), "/")
		if len(part) < 3 {
			return nil
		}
		tag := part[len(part)-1]
		ns := part[1 : len(part)-1]
		name := strings.Join(ns, "/")
		if part[0] == "registry.ollama.ai" {
			name = strings.TrimPrefix(name, "library/")
		} else {
			name = part[0] + "/" + name
		}
		var m ollamaManifest
		if !readJSON(p, &m) || m.Config.Digest == "" {
			return nil
		}
		full := name + ":" + tag
		it := Item{ID: "ollama:" + full, Kind: catalog.Model, Name: full, Source: "ollama", Path: p, When: modTime(p), Size: m.Config.Size, Brand: modelfile.Brand(name)}
		if part[0] == "registry.ollama.ai" {
			it.Web = "https://ollama.com/" + strings.Join(ns, "/")
		}
		weights := ""
		for _, l := range m.Layers {
			it.Size += l.Size
			if l.MediaType == "application/vnd.ollama.image.model" && weights == "" {
				weights = ollamaBlob(root, l.Digest)
			}
		}
		var cfg struct {
			Family     string `json:"model_family"`
			Type       string `json:"model_type"`
			FileType   string `json:"file_type"`
			RemoteHost string `json:"remote_host"`
		}
		readJSON(ollamaBlob(root, m.Config.Digest), &cfg)
		info := modelfile.Info{}
		if weights != "" {
			info, _ = modelfile.Read(weights)
			it.x("weights", weights)
		}
		if cfg.RemoteHost != "" {
			it.Blurb = "Runs in Ollama's cloud, not on this PC"
			it.x("cloud", "1")
		}
		modelFacts(&it, first(cfg.Type, info.Params), first(cfg.FileType, info.Quant), first(cfg.Family, info.Arch), info.Context, "")
		it.x("model", full)
		it.x("digest", m.Config.Digest)
		return []Item{it}
	}), nil
}

func first(ss ...string) string {
	for _, s := range ss {
		if s != "" && s != "unknown" {
			return s
		}
	}
	return ""
}

func modelFacts(it *Item, params, quant, arch string, ctx int64, kind string) {
	it.fact("Type", kind)
	it.fact("Parameters", params)
	it.fact("Quantisation", quant)
	it.fact("Architecture", arch)
	if ctx > 0 {
		it.fact("Context", thousands(ctx)+" tokens")
	}
	it.Tags = strings.TrimSpace(it.Tags + " " + params + " " + quant + " " + arch)
}

func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// LMStudioModels returns the folders LM Studio keeps models in.
func LMStudioModels(s *sys.System) []string {
	home := filepath.Join(s.Home, ".lmstudio")
	if b := strings.TrimSpace(string(readSmall(filepath.Join(s.Home, ".lmstudio-home-pointer"), 4096))); b != "" && sys.IsDir(b) {
		home = b
	}
	dirs := []string{}
	var set struct {
		Downloads string `json:"downloadsFolder"`
	}
	if readJSON(filepath.Join(home, "settings.json"), &set) && set.Downloads != "" {
		dirs = append(dirs, set.Downloads)
	}
	dirs = append(dirs, filepath.Join(home, "models"), filepath.Join(s.Home, ".cache", "lm-studio", "models"))
	return uniqueDirs(dirs)
}

func isModelExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".gguf", ".ggml", ".safetensors", ".ckpt", ".pt", ".pth", ".onnx":
		return true
	}
	return false
}

func scanLMStudio(_ context.Context, s *sys.System) ([]Item, error) {
	var out []Item
	for _, root := range LMStudioModels(s) {
		var files []modelPath
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !isModelExt(p) {
				return nil
			}
			if fi, err := d.Info(); err == nil {
				files = append(files, modelPath{p, fi.Size(), fi.ModTime().Unix()})
			}
			return nil
		})
		for _, it := range modelItems(files, "lmstudio") {
			rel, _ := filepath.Rel(root, it.Path)
			if part := strings.Split(filepath.ToSlash(rel), "/"); len(part) >= 3 {
				it.Publisher = part[0]
				it.Web = "https://huggingface.co/" + part[0] + "/" + part[1]
				it.Tags += " " + part[0] + " " + part[1]
			}
			out = append(out, it)
		}
	}
	return out, nil
}

type modelPath struct {
	path string
	size int64
	when int64
}

// modelItems turns model files into items, joining the parts of split models.
func modelItems(files []modelPath, source string) []Item {
	type group struct {
		first modelPath
		name  string
		parts int
		of    int
		size  int64
		paths []string
	}
	groups := map[string]*group{}
	var keys []string
	for _, f := range files {
		name := filepath.Base(f.path)
		stem, i, n, ext, ok := modelfile.Shard(name)
		key := f.path
		if ok {
			key = filepath.Join(filepath.Dir(f.path), stem+ext)
			name = stem + ext
		}
		g := groups[key]
		if g == nil {
			g = &group{first: f, name: name, of: n}
			groups[key] = g
			keys = append(keys, key)
		}
		if i == 1 {
			g.first = f
		}
		g.parts++
		g.size += f.size
		g.paths = append(g.paths, f.path)
	}
	sort.Strings(keys)
	return gather(keys, func(k string) []Item {
		g := groups[k]
		var info modelfile.Info
		if !onlineOnly(g.first.path) {
			info, _ = modelfile.Read(g.first.path)
		}
		stem := strings.TrimSuffix(g.name, filepath.Ext(g.name))
		it := Item{ID: source + ":" + short(k), Kind: catalog.Model, Name: stem, Source: source, Path: g.first.path, Size: g.size, When: g.first.when}
		generic := false
		switch strings.ToLower(stem) {
		case "model", "pytorch_model", "diffusion_pytorch_model", "model_quantized", "adapter_model", "consolidated":
			generic = true
			it.Name = filepath.Base(filepath.Dir(g.first.path))
		}
		it.Brand = modelfile.Brand(it.Name)
		if it.Brand == "" {
			it.Brand = modelfile.Brand(info.Arch)
		}
		kind := first(info.Kind, folderKind(g.first.path))
		if kind == "" && strings.HasPrefix(strings.ToLower(stem), "mmproj") {
			kind = "Vision projector"
		}
		if kind == "Vision projector" || kind == "LoRA" {
			info.Params, info.Context = "", 0
		} else if info.Params == "" {
			info.Params = modelfile.Params(it.Name)
		}
		if g.parts > 1 || g.of > 1 {
			info.Params = first(modelfile.Params(it.Name))
		}
		modelFacts(&it, info.Params, first(modelfile.Quant(g.name), info.Quant), info.Arch, info.Context, kind)
		it.fact("Format", first(info.Format, strings.ToUpper(strings.TrimPrefix(filepath.Ext(g.name), "."))))
		if g.of > 1 {
			it.fact("Files", strconv.Itoa(g.parts)+" of "+strconv.Itoa(g.of))
		}
		if generic {
			it.Tags += " " + g.name
		}
		b, _ := json.Marshal(g.paths)
		it.x("files", string(b))
		return []Item{it}
	})
}

// folderKind reads the job of a model off the folder image tools put it in.
func folderKind(p string) string {
	for d := filepath.Dir(p); ; d = filepath.Dir(d) {
		switch strings.ToLower(filepath.Base(d)) {
		case "loras", "lora", "lycoris":
			return "LoRA"
		case "vae", "vae_approx":
			return "VAE"
		case "controlnet", "control_net":
			return "ControlNet"
		case "clip", "text_encoders", "text_encoder":
			return "Text encoder"
		case "clip_vision":
			return "Vision encoder"
		case "upscale_models", "esrgan", "realesrgan", "latent_upscale_models":
			return "Upscaler"
		case "checkpoints", "stable-diffusion":
			return "Checkpoint"
		case "diffusion_models", "unet":
			return "Diffusion model"
		case "embeddings":
			return "Embedding"
		case "ipadapter", "ipadapter-flux":
			return "IP-Adapter"
		}
		if d == filepath.Dir(d) || strings.EqualFold(filepath.Base(d), "models") {
			return ""
		}
	}
}

// HFCache returns the Hugging Face download cache.
func HFCache(s *sys.System) string {
	for _, k := range []string{"HF_HUB_CACHE", "HUGGINGFACE_HUB_CACHE"} {
		if d := s.Env(k); d != "" {
			return d
		}
	}
	if d := s.Env("HF_HOME"); d != "" {
		return filepath.Join(d, "hub")
	}
	return filepath.Join(s.Home, ".cache", "huggingface", "hub")
}

func scanHF(_ context.Context, s *sys.System) ([]Item, error) {
	root := HFCache(s)
	return gather(subdirs(root), func(n string) []Item {
		kind, repo, ok := strings.Cut(n, "--")
		if !ok || kind != "models" && kind != "datasets" && kind != "spaces" {
			return nil
		}
		repo = strings.ReplaceAll(repo, "--", "/")
		dir := filepath.Join(root, n)
		it := Item{ID: "hf:" + kind + ":" + repo, Kind: catalog.Model, Name: repo, Source: "huggingface", Path: dir, Web: "https://huggingface.co/" + repo}
		if kind == "datasets" {
			it.Web = "https://huggingface.co/datasets/" + repo
		} else if kind == "spaces" {
			it.Web = "https://huggingface.co/spaces/" + repo
		}
		if pub, name, ok := strings.Cut(repo, "/"); ok {
			it.Publisher, it.Name = pub, name
		}
		// Files live in blobs with links from snapshots. Without permission to
		// make links on Windows, the snapshot holds the real files instead.
		exts := map[string]bool{}
		var weights string
		var wsize int64
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(p))
			if isModelExt(p) || ext == ".bin" || ext == ".parquet" {
				exts[ext] = true
			}
			if d.Type()&fs.ModeSymlink != 0 {
				if isModelExt(p) && weights == "" {
					weights = p
				}
				return nil
			}
			if fi, err := d.Info(); err == nil {
				it.Size += fi.Size()
				it.When = max(it.When, fi.ModTime().Unix())
				if isModelExt(p) && fi.Size() > wsize {
					weights, wsize = p, fi.Size()
				}
			}
			return nil
		})
		if it.Size < 64<<10 {
			return nil // only a reference, nothing downloaded
		}
		if kind != "models" {
			it.fact("Type", map[string]string{"datasets": "Dataset", "spaces": "Space"}[kind])
			it.Brand = "huggingface"
		} else {
			info := modelfile.Info{}
			if weights != "" && !onlineOnly(weights) {
				info, _ = modelfile.Read(weights)
			}
			if _, _, _, _, split := modelfile.Shard(filepath.Base(weights)); split {
				info.Params = ""
			}
			if it.Brand = modelfile.Brand(it.Name); it.Brand == "" {
				it.Brand = "huggingface"
			}
			modelFacts(&it, first(modelfile.Params(it.Name), info.Params), first(modelfile.Quant(filepath.Base(weights)), info.Quant), info.Arch, info.Context, info.Kind)
		}
		var fs []string
		for e := range exts {
			fs = append(fs, strings.TrimPrefix(e, "."))
		}
		it.fact("Files", joinSome(fs, 5))
		it.Tags += " " + repo
		it.x("dir", dir)
		return []Item{it}
	}), nil
}
