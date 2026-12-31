package scan

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"ximium/internal/catalog"
	"ximium/internal/modelfile"
	"ximium/internal/sys"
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
	own := filepath.Join(s.Home, ".ollama", "models")
	if s.On("linux") && !sys.IsDir(filepath.Join(own, "manifests")) {
		// Ollama's own installer runs it as a service with a user of its own.
		for _, d := range ollamaService {
			if sys.IsDir(filepath.Join(s.At(d), "manifests")) {
				return s.At(d)
			}
		}
	}
	return own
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

func scanOllama(ctx context.Context, s *sys.System) ([]Item, error) {
	root := OllamaModels(s)
	if OllamaLocked(s) && !sys.IsDir(filepath.Join(root, "manifests")) {
		return askOllama(ctx, s), nil
	}
	man := filepath.Join(root, "manifests")
	var files []string
	FilesIn(man, func(p string, d fs.DirEntry) {
		if !strings.HasPrefix(d.Name(), ".") {
			files = append(files, p)
		}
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
		FilesIn(root, func(p string, _ fs.DirEntry) {
			if !isModelExt(p) {
				return
			}
			if st, err := os.Stat(p); err == nil && !st.IsDir() { // a link to a file counts as the file
				files = append(files, modelPath{p, st.Size(), st.ModTime().Unix()})
			}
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

// modelGroup is the files that make up one model.
type modelGroup struct {
	main  modelPath // the file to read
	name  string    // its name without the number of the part
	title string    // what to call the model, if its files do not say
	repo  string    // organisation/name on Hugging Face
	dir   string    // the folder that is the model, if it has one of its own
	parts int
	of    int
	size  int64
	paths []string

	series bool // many small files that only count together
}

// modelItems turns model files into items, joining the parts of split models.
func modelItems(files []modelPath, source string) []Item {
	groups := map[string]*modelGroup{}
	var keys []string
	var series map[string]set
	if source == "file" {
		series = numbered(files)
	}
	for _, f := range files {
		name := filepath.Base(f.path)
		stem, i, n, ext, ok := modelfile.Shard(name)
		g := modelGroup{main: f, name: name, of: n}
		key := f.path
		if ok {
			g.name = stem + ext
			key = filepath.Join(filepath.Dir(f.path), g.name)
		}
		if source == "file" {
			if dir, repo := hubFolder(f.path); repo != "" {
				_, g.title, _ = strings.Cut(repo, "/")
				key, g.dir, g.repo, g.title, g.of = dir, dir, repo, first(g.title, repo), 0
			} else if t := series[f.path]; t.key != "" {
				key, g.title, g.of, g.series = t.key, t.title, 0, true
			}
		}
		have := groups[key]
		if have == nil {
			have = &g
			groups[key] = have
			keys = append(keys, key)
		} else if i == 1 || i == 0 && f.size > have.main.size {
			have.main, have.name = f, g.name
		}
		have.parts++
		have.size += f.size
		have.paths = append(have.paths, f.path)
	}
	sort.Strings(keys)
	return gather(keys, func(k string) []Item {
		g := groups[k]
		var info modelfile.Info
		if !onlineOnly(g.main.path) {
			info, _ = modelfile.Read(g.main.path)
		}
		stem := strings.TrimSuffix(g.name, filepath.Ext(g.name))
		it := Item{ID: source + ":" + short(k), Kind: catalog.Model, Name: first(g.title, modelTitle(stem, filepath.Dir(g.main.path))), Source: source, Path: first(g.dir, g.main.path), Size: g.size, When: g.main.when}
		if g.repo != "" {
			it.Web = "https://huggingface.co/" + g.repo
			it.Publisher, _, _ = strings.Cut(g.repo, "/")
			it.Tags = g.repo
		}
		it.Brand = first(modelfile.Brand(it.Name), modelfile.Brand(info.Arch))
		kind := first(info.Kind, folderKind(g.main.path))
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
		} else if g.parts > 1 {
			it.fact("Files", strconv.Itoa(g.parts))
		}
		if it.Name != stem {
			it.Tags += " " + g.name
		}
		if g.dir != "" {
			g.paths = []string{g.dir}
		}
		if !g.series {
			it.x("weights", g.main.path)
		}
		b, _ := json.Marshal(g.paths)
		it.x("files", string(b))
		return []Item{it}
	})
}

// hubFolder recognises the layout of Hugging Face's cache in other places:
// ...\models--org--name\snapshots\<commit>\file.
func hubFolder(p string) (dir, repo string) {
	for d := filepath.Dir(p); d != filepath.Dir(d); d = filepath.Dir(d) {
		if n, ok := strings.CutPrefix(filepath.Base(d), "models--"); ok && n != "" {
			return d, strings.Replace(n, "--", "/", 1)
		}
	}
	return "", ""
}

var reNumber = regexp.MustCompile(`\d+`)

// set is a series of files with a row of its own.
type set struct{ key, title string }

// numbered finds series such as 001.safetensors to 075.safetensors. They are
// pieces of one thing, so they share a row.
func numbered(files []modelPath) map[string]set {
	type key struct {
		dir, text string
		digits    int
	}
	sets := map[key][]string{}
	for _, f := range files {
		name := filepath.Base(f.path)
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		if at := reNumber.FindAllStringIndex(stem, 2); len(at) == 1 && at[0][1]-at[0][0] > 1 {
			k := key{filepath.Dir(f.path), stem[:at[0][0]] + "*" + stem[at[0][1]:] + strings.ToLower(filepath.Ext(name)), at[0][1] - at[0][0]}
			sets[k] = append(sets[k], f.path)
		}
	}
	out := map[string]set{}
	for k, l := range sets {
		text := strings.TrimSuffix(k.text, filepath.Ext(k.text))
		if len(l) < 3 || len(l) < 8 && text != "*" {
			continue
		}
		name := strings.Trim(strings.Replace(text, "*", "", 1), " -_.")
		switch strings.ToLower(name) {
		case "", "epoch", "step", "steps", "iter", "ckpt", "checkpoint", "layer", "shard", "part", "chunk", "model", "weights":
			name = folderTitle(k.dir)
		}
		for _, p := range l {
			out[p] = set{filepath.Join(k.dir, k.text), first(name, text)}
		}
	}
	return out
}

// How a part of a model is stored: decoder_model_merged_quantized.
const pieceKind = `(_model|_merged|_with_past|[-_.](q\d\w*|quantized|fp16|fp32|bf16|f16|f32|int8|int4|uint8|bnb4))*`

var (
	// Names that say what a file is for, not which model it is.
	rePlainModel = regexp.MustCompile(`(?i)^(model|pytorch_model|diffusion_pytorch_model|adapter_model|consolidated|weights)([-_.](q\d\w*|quantized|fp16|fp32|bf16|f16|f32|int8|int4|uint8|bnb4|ema|non_ema|\d+))*$`)
	rePiece      = regexp.MustCompile(`(?i)^(unet|vae|((text|vision|image|audio)_)?encoder|decoder|transformer|vocoder|embed_tokens|(text|vision|audio)_model)(_\d)?` + pieceKind + `$`)
	rePieceKind  = regexp.MustCompile(`(?i)` + pieceKind + `$`)
	reProjector  = regexp.MustCompile(`(?i)^mmproj([-_.](model|f16|f32|bf16|fp16|q8_0|q4_0))*$`)
	reCommit     = regexp.MustCompile(`^[0-9a-f]{20,64}$`)
)

// modelTitle is a name for a model file: its own, or that of the folder when
// the file is only called model.safetensors.
func modelTitle(stem, dir string) string {
	low := strings.ToLower(stem)
	switch {
	case reProjector.MatchString(stem):
		if t := folderTitle(dir); t != "" {
			return t + " (vision)"
		}
	case rePlainModel.MatchString(stem):
		return first(folderTitle(dir), stem)
	case low == "best" || low == "last" || low == "final" || low == "latest" || rePiece.MatchString(stem):
		if t := folderTitle(dir); t != "" && !strings.HasSuffix(t, ")") {
			return t + " (" + strings.ReplaceAll(rePieceKind.ReplaceAllString(low, ""), "_", " ") + ")"
		}
	case strings.EqualFold(filepath.Base(dir), "whisper") && !strings.Contains(low, "whisper"):
		return "Whisper " + stem
	}
	return stem
}

// folderTitle names a model after the folder it lies in, looking past folders
// that only say how it is stored. Parts of a pipeline keep their role.
func folderTitle(dir string) string {
	role := ""
	for d, up := dir, 0; d != filepath.Dir(d) && up < 5; d, up = filepath.Dir(d), up+1 {
		n := filepath.Base(d)
		switch l := strings.ToLower(n); l {
		case "onnx", "snapshots", "blobs", "main", "weights", "model", "models", "checkpoint", "checkpoints", "fp16", "fp32", "int8", "gguf", "safetensors",
			"pytorch", "original", "files", "latest", "final", "assets", "resources", "resource", "data", "bin", "lib", "ckpt", "ckpts", "pretrained", "pretrained_models":
			continue
		case "unet", "vae", "transformer", "transformer_2", "text_encoder", "text_encoder_2", "text_encoder_3", "image_encoder", "prior", "decoder", "encoder", "vocoder", "refiner":
			role = first(role, strings.ReplaceAll(l, "_", " "))
			continue
		default:
			if reCommit.MatchString(l) {
				continue
			}
		}
		if role != "" {
			return n + " (" + role + ")"
		}
		return n
	}
	return ""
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
		FilesIn(dir, func(p string, d fs.DirEntry) {
			ext := strings.ToLower(filepath.Ext(p))
			if isModelExt(p) || ext == ".bin" || ext == ".parquet" {
				exts[ext] = true
			}
			if d.Type()&fs.ModeSymlink != 0 {
				if isModelExt(p) && weights == "" {
					weights = p
				}
				return
			}
			if fi, err := d.Info(); err == nil {
				it.Size += fi.Size()
				it.When = max(it.When, fi.ModTime().Unix())
				if isModelExt(p) && fi.Size() > wsize {
					weights, wsize = p, fi.Size()
				}
			}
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
		it.x("weights", weights)
		return []Item{it}
	}), nil
}
