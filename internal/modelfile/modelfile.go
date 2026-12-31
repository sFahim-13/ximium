// Package modelfile reads the headers of model files: enough to say what a
// file is without loading it, and without going near the GPU.
package modelfile

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// Info is what a header says about a model.
type Info struct {
	Format  string // GGUF, Safetensors
	Name    string
	Arch    string // llama, qwen3, sdxl ...
	Params  string // 8B, 270M
	Quant   string // Q4_K_M, BF16
	Context int64  // tokens
	Kind    string // LoRA, Vision projector ...
}

// Read looks at the start of a model file.
func Read(path string) (Info, error) {
	f, err := os.Open(path)
	if err != nil {
		return Info{}, err
	}
	defer f.Close()
	return ReadFrom(f, path)
}

// ReadFrom is Read for an open stream.
func ReadFrom(r io.Reader, name string) (Info, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	m, err := br.Peek(4)
	if err != nil {
		return Info{}, err
	}
	if string(m) == "GGUF" {
		return gguf(br)
	}
	if strings.HasSuffix(strings.ToLower(name), ".safetensors") {
		return safetensors(br)
	}
	return Info{}, errors.New("not a model format Ximium reads")
}

var fileTypes = map[uint64]string{
	0: "F32", 1: "F16", 2: "Q4_0", 3: "Q4_1", 7: "Q8_0", 8: "Q5_0", 9: "Q5_1", 10: "Q2_K", 11: "Q3_K_S", 12: "Q3_K_M",
	13: "Q3_K_L", 14: "Q4_K_S", 15: "Q4_K_M", 16: "Q5_K_S", 17: "Q5_K_M", 18: "Q6_K", 19: "IQ2_XXS", 20: "IQ2_XS",
	21: "Q2_K_S", 22: "IQ3_XS", 23: "IQ3_XXS", 24: "IQ1_S", 25: "IQ4_NL", 26: "IQ3_S", 27: "IQ3_M", 28: "IQ2_S",
	29: "IQ2_M", 30: "IQ4_XS", 31: "IQ1_M", 32: "BF16", 36: "TQ1_0", 37: "TQ2_0",
}

type ggufReader struct {
	r   *bufio.Reader
	ver uint32
	n   int64 // bytes read, to bound damaged files
	err error
}

const ggufLimit = 64 << 20

func (g *ggufReader) take(n int) []byte {
	if g.err != nil || n < 0 || g.n+int64(n) > ggufLimit {
		if g.err == nil {
			g.err = errors.New("gguf: header too large")
		}
		return make([]byte, max(0, min(n, 8)))
	}
	b := make([]byte, n)
	_, g.err = io.ReadFull(g.r, b)
	g.n += int64(n)
	return b
}

func (g *ggufReader) skip(n int64) {
	if g.err != nil {
		return
	}
	if n < 0 || g.n+n > ggufLimit {
		g.err = errors.New("gguf: header too large")
		return
	}
	k, err := g.r.Discard(int(n))
	g.n += int64(k)
	g.err = err
}

func (g *ggufReader) u32() uint32 { return binary.LittleEndian.Uint32(g.take(4)) }
func (g *ggufReader) length() uint64 {
	if g.ver == 1 {
		return uint64(g.u32())
	}
	return binary.LittleEndian.Uint64(g.take(8))
}

func (g *ggufReader) str(keep int) string {
	n := g.length()
	if g.err != nil || n > ggufLimit {
		if g.err == nil {
			g.err = errors.New("gguf: bad string")
		}
		return ""
	}
	if int(n) > keep {
		g.skip(int64(n))
		return ""
	}
	return string(g.take(int(n)))
}

func scalarSize(t uint32) int {
	switch t {
	case 0, 1, 7:
		return 1
	case 2, 3:
		return 2
	case 4, 5, 6:
		return 4
	case 10, 11, 12:
		return 8
	}
	return 0
}

func gguf(r *bufio.Reader) (Info, error) {
	g := &ggufReader{r: r}
	g.take(4)
	g.ver = g.u32()
	if g.err != nil || g.ver == 0 || g.ver > 16 {
		return Info{}, errors.New("gguf: unknown version")
	}
	g.length() // tensors
	kvs := g.length()
	in := Info{Format: "GGUF"}
	var base, tag string
	ft, haveFT := uint64(0), false
	for i := uint64(0); i < kvs && g.err == nil; i++ {
		key := g.str(512)
		typ := g.u32()
		if strings.HasPrefix(key, "tokenizer.") {
			break // everything of interest comes before the vocabulary
		}
		switch typ {
		case 8:
			v := g.str(4096)
			switch key {
			case "general.architecture":
				in.Arch = v
			case "general.name":
				in.Name = strings.TrimSpace(v)
			case "general.basename":
				base = v
			case "general.size_label":
				in.Params = v
			case "general.finetune":
				tag = v
			case "general.type":
				if v == "mmproj" {
					in.Kind = "Vision projector"
				} else if v == "adapter" {
					in.Kind = "LoRA"
				}
			}
		case 9:
			et := g.u32()
			n := g.length()
			if s := scalarSize(et); s > 0 && n < ggufLimit {
				g.skip(int64(n) * int64(s))
			} else if et == 8 {
				for j := uint64(0); j < n && g.err == nil; j++ {
					g.str(0)
				}
			} else {
				g.err = errors.New("gguf: nested array")
			}
		default:
			s := scalarSize(typ)
			if s == 0 {
				g.err = fmt.Errorf("gguf: value type %d", typ)
				break
			}
			var b [8]byte
			copy(b[:], g.take(s))
			v := binary.LittleEndian.Uint64(b[:])
			switch {
			case key == "general.file_type":
				ft, haveFT = v, true
			case strings.HasSuffix(key, ".context_length") && !strings.Contains(key, ".vision.") && !strings.Contains(key, ".audio."):
				in.Context = int64(v)
			}
		}
	}
	if in.Arch == "" {
		if g.err == nil {
			g.err = errors.New("gguf: no architecture")
		}
		return in, g.err
	}
	if in.Arch == "clip" {
		in.Kind = "Vision projector"
	}
	if haveFT {
		in.Quant = fileTypes[ft&0x3ff]
	}
	if in.Name == "" {
		in.Name = strings.TrimSpace(base + " " + tag)
	}
	if in.Params == "" {
		in.Params = Params(in.Name)
	}
	return in, nil
}

func safetensors(r *bufio.Reader) (Info, error) {
	var lb [8]byte
	if _, err := io.ReadFull(r, lb[:]); err != nil {
		return Info{}, err
	}
	n := binary.LittleEndian.Uint64(lb[:])
	if n < 2 || n > 32<<20 {
		return Info{}, errors.New("safetensors: bad header")
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return Info{}, err
	}
	var meta struct {
		M map[string]any `json:"__metadata__"`
	}
	_ = json.Unmarshal(b, &meta)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return Info{}, errors.New("safetensors: bad header")
	}
	delete(raw, "__metadata__")
	h := make(map[string]tensor, len(raw))
	in := Info{Format: "Safetensors"}
	lora := false
	for k, v := range raw {
		t := h[k]
		if json.Unmarshal(v, &t) != nil {
			continue
		}
		h[k] = t
		if strings.Contains(k, "lora_") || strings.Contains(k, ".lokr_") || strings.Contains(k, ".hada_") {
			lora = true
		}
	}
	if len(h) == 0 {
		return in, errors.New("safetensors: no tensors")
	}
	in.Params, in.Quant = weigh(h)
	if lora {
		in.Kind, in.Params = "LoRA", ""
	}
	s := func(k string) string { v, _ := meta.M[k].(string); return v }
	in.Name = s("modelspec.title")
	if in.Arch = s("modelspec.architecture"); in.Arch == "" {
		in.Arch = s("ss_base_model_version")
	}
	return in, nil
}

// tensor is one entry in the header of a safetensors file.
type tensor struct {
	Dtype string  `json:"dtype"`
	Shape []int64 `json:"shape"`
}

func (t tensor) numbers() int64 {
	c := int64(1)
	for _, d := range t.Shape {
		if d < 0 || d > 1<<40 {
			return 0
		}
		c *= d
	}
	return c
}

func (t tensor) last() int64 {
	if len(t.Shape) == 0 {
		return 0
	}
	return t.Shape[len(t.Shape)-1]
}

// weigh counts the parameters of a model and names the type most of them have.
// Models of 4 bits and less pack several weights into one number and keep
// scales and the like next to them, which are no weights.
func weigh(h map[string]tensor) (params, quant string) {
	var total int64
	types := map[string]int64{}
	for k, t := range h {
		n, typ := t.numbers(), dtypes[t.Dtype]
		if typ == "" {
			typ = t.Dtype
		}
		base, part := k, ""
		if i := strings.LastIndexByte(k, '.'); i >= 0 {
			base, part = k[:i], k[i+1:]
		}
		switch part {
		case "qweight": // AWQ and GPTQ, as many bits to a weight as the zero points have
			per := int64(8)
			if z, s := h[base+".qzeros"].last(), h[base+".scales"].last(); z > 0 && s%z == 0 && s/z > 1 && s/z <= 16 {
				per = s / z
			}
			typ = "AWQ"
			if t.last() == h[base+".scales"].last() {
				typ = "GPTQ"
			}
			n, typ = n*per, fmt.Sprintf("%s %d-bit", typ, 32/per)
		case "weight_packed": // llm-compressor
			n, typ = n*map[string]int64{"I32": 8, "I64": 16}[t.Dtype], "4-bit"
			if t.Dtype == "U8" || t.Dtype == "I8" {
				n = t.numbers() * 2
			}
		case "weight": // bitsandbytes
			for _, q := range []string{"nf4", "fp4"} {
				if _, ok := h[k+".quant_state.bitsandbytes__"+q]; ok {
					n, typ = n*2, strings.ToUpper(q)
				}
			}
		case "qzeros", "scales", "g_idx", "weight_scale", "weight_zero_point", "weight_g_idx", "weight_shape", "SCB", "weight_format",
			"absmax", "quant_map", "nested_absmax", "nested_quant_map", "bitsandbytes__nf4", "bitsandbytes__fp4", "scale_weight", "scaled_fp8":
			continue
		default: // gpt-oss
			if t.Dtype == "U8" && strings.HasSuffix(part, "blocks") {
				n, typ = n*2, "MXFP4"
			} else if t.Dtype == "U8" && strings.HasSuffix(part, "_scales") {
				continue
			}
		}
		total += n
		types[typ] += n
	}
	best := int64(-1)
	for d, c := range types {
		if c > best || c == best && d < quant {
			best, quant = c, d
		}
	}
	return count(total), quant
}

// dtypes are the types that people know under another name.
var dtypes = map[string]string{"F8_E4M3": "FP8", "F8_E5M2": "FP8", "I8": "INT8", "U8": "INT8", "I32": "INT32", "I64": "INT64"}

func count(n int64) string {
	switch {
	case n >= 1e12:
		return trim(float64(n)/1e12) + "T"
	case n >= 1e9:
		return trim(float64(n)/1e9) + "B"
	case n >= 1e6:
		return strconv.FormatInt(n/1e6, 10) + "M"
	}
	return ""
}

func trim(f float64) string {
	return strings.TrimSuffix(strconv.FormatFloat(f, 'f', 1, 64), ".0")
}

var (
	reParams = regexp.MustCompile(`(?i)(?:^|[^a-z0-9.])((?:\d+x)?[ea]?\d+(?:\.\d+)?[bm])(?:$|[^a-z0-9])`)
	reQuant  = regexp.MustCompile(`(?i)(?:^|[-._])((?:UD-)?(?:IQ|TQ|Q)\d(?:_[0-9A-Z]+)*|BF16|F16|F32|FP16|FP8|FP4|INT8|INT4|NF4|MXFP4|FP8_SCALED)(?:$|[-._])`)
	reShard  = regexp.MustCompile(`(?i)^(.*?)[-_.](\d{5})-of-(\d{5})(\.[a-z]+)$`)
)

// Params finds a size such as 8B in a model or file name.
func Params(name string) string {
	m := reParams.FindStringSubmatch(name)
	if m == nil {
		return ""
	}
	return strings.ToUpper(m[1])
}

// Quant finds a quantisation such as Q4_K_M in a file name.
func Quant(name string) string {
	all := reQuant.FindAllStringSubmatch(name, -1)
	if len(all) == 0 {
		return ""
	}
	return strings.TrimPrefix(strings.ToUpper(all[len(all)-1][1]), "UD-")
}

// Shard splits "model-00002-of-00005.gguf" into its parts.
func Shard(name string) (stem string, i, n int, ext string, ok bool) {
	m := reShard.FindStringSubmatch(name)
	if m == nil {
		return name, 0, 0, "", false
	}
	i, _ = strconv.Atoi(m[2])
	n, _ = strconv.Atoi(m[3])
	return m[1], i, n, m[4], true
}

// brands maps words in a model name to the maker's icon, most specific first.
var brands = []struct{ word, brand string }{
	{"gpt-oss", "openai"}, {"whisper", "openai"}, {"clip-vit", "openai"}, {"deepseek", "deepseek"}, {"nemotron", "nvidia"},
	{"hermes", "nousresearch"}, {"dolphin", "dolphin"}, {"llava", "llava"}, {"codegemma", "gemma"}, {"gemma", "gemma"},
	{"qwen", "qwen"}, {"qwq", "qwen"}, {"wan2", "alibaba"}, {"wan_", "alibaba"}, {"mixtral", "mistral"}, {"mistral", "mistral"}, {"ministral", "mistral"},
	{"devstral", "mistral"}, {"codestral", "mistral"}, {"magistral", "mistral"}, {"pixtral", "mistral"}, {"voxtral", "mistral"},
	{"granite", "ibm"}, {"command-", "cohere"}, {"aya", "aya"}, {"chatglm", "chatglm"}, {"glm", "zhipu"}, {"kimi", "kimi"},
	{"minimax", "minimax"}, {"hunyuan", "hunyuan"}, {"ltx", "lightricks"}, {"flux", "flux"}, {"stable-diffusion", "stability"},
	{"sdxl", "stability"}, {"sd_xl", "stability"}, {"sd3", "stability"}, {"stable", "stability"}, {"smol", "huggingface"}, {"internlm", "internlm"},
	{"lfm", "liquid"}, {"olmo", "ai2"}, {"molmo", "ai2"}, {"tulu", "ai2"}, {"bge-", "baai"}, {"rwkv", "rwkv"}, {"exaone", "lg"},
	{"falcon", "tii"}, {"mimo", "xiaomimimo"}, {"muse", "meta"}, {"llama", "meta"}, {"phi", "microsoft"}, {"yi-", "yi"}, {"solar", "upstage"}, {"grok", "grok"}, {"ideogram", "ideogram"},
}

// Brand guesses the maker of a model from its name.
func Brand(name string) string {
	n := strings.ToLower(name)
	n = strings.TrimPrefix(n, "library/")
	for _, b := range brands {
		if i := strings.Index(n, b.word); i >= 0 && (i == 0 || !letter(n[i-1]) || len(b.word) > 4) {
			return b.brand
		}
	}
	return ""
}

func letter(c byte) bool { return c >= 'a' && c <= 'z' }
