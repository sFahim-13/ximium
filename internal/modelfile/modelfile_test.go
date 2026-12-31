package modelfile

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"testing"
)

func ggufFile(kvs ...any) []byte {
	var b bytes.Buffer
	w := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	str := func(s string) { w(uint64(len(s))); b.WriteString(s) }
	b.WriteString("GGUF")
	w(uint32(3))
	w(uint64(291))
	w(uint64(len(kvs) / 2))
	for i := 0; i < len(kvs); i += 2 {
		str(kvs[i].(string))
		switch v := kvs[i+1].(type) {
		case string:
			w(uint32(8))
			str(v)
		case uint32:
			w(uint32(4))
			w(v)
		case []string:
			w(uint32(9))
			w(uint32(8))
			w(uint64(len(v)))
			for _, s := range v {
				str(s)
			}
		case []int32:
			w(uint32(9))
			w(uint32(5))
			w(uint64(len(v)))
			w(v)
		}
	}
	return b.Bytes()
}

func TestGGUF(t *testing.T) {
	f := ggufFile("general.architecture", "qwen3", "general.tags", []string{"chat", "text"}, "x.arr", []int32{1, 2, 3},
		"general.name", "Qwen3 8B Instruct", "general.size_label", "8B", "qwen3.context_length", uint32(40960),
		"general.file_type", uint32(15), "tokenizer.ggml.model", "gpt2", "later", "ignored")
	in, err := ReadFrom(bytes.NewReader(f), "a.gguf")
	if err != nil {
		t.Fatal(err)
	}
	if in.Arch != "qwen3" || in.Params != "8B" || in.Quant != "Q4_K_M" || in.Context != 40960 || in.Name != "Qwen3 8B Instruct" {
		t.Fatalf("%+v", in)
	}
	for i := range f { // cut short and damaged files must fail cleanly
		ReadFrom(bytes.NewReader(f[:i]), "a.gguf")
		g := bytes.Clone(f)
		g[i] ^= 0xff
		ReadFrom(bytes.NewReader(g), "a.gguf")
	}
}

func TestSafetensors(t *testing.T) {
	h, _ := json.Marshal(map[string]any{
		"__metadata__": map[string]string{"modelspec.architecture": "stable-diffusion-xl-v1-base"},
		"model.a":      map[string]any{"dtype": "F16", "shape": []int{50000, 50000}, "data_offsets": []int{0, 1}},
		"model.scale":  map[string]any{"dtype": "F32", "shape": []int{}, "data_offsets": []int{0, 1}},
	})
	b := binary.LittleEndian.AppendUint64(nil, uint64(len(h)))
	in, err := ReadFrom(bytes.NewReader(append(b, h...)), "x.safetensors")
	if err != nil || in.Params != "2.5B" || in.Quant != "F16" || in.Arch != "stable-diffusion-xl-v1-base" {
		t.Fatalf("%+v %v", in, err)
	}
}

// The shapes are those of real models with a single layer.
func TestPacked(t *testing.T) {
	type m = map[string]tensor
	for name, c := range map[string]struct {
		h             m
		params, quant string
	}{
		"AWQ": {m{"model.embed_tokens.weight": {"F16", []int64{32768, 4096}}, "l.q_proj.qweight": {"I32", []int64{4096, 512}}, "l.q_proj.qzeros": {"I32", []int64{32, 512}},
			"l.q_proj.scales": {"F16", []int64{32, 4096}}, "l.up_proj.qweight": {"I32", []int64{40960, 5120}}, "l.up_proj.qzeros": {"I32", []int64{320, 5120}}, "l.up_proj.scales": {"F16", []int64{320, 40960}}}, "1.8B", "AWQ 4-bit"},
		"GPTQ":           {m{"l.q_proj.qweight": {"I32", []int64{1024, 4096}}, "l.q_proj.qzeros": {"I32", []int64{128, 1024}}, "l.q_proj.scales": {"F16", []int64{128, 4096}}, "l.q_proj.g_idx": {"I32", []int64{4096}}}, "16M", "GPTQ 8-bit"},
		"no zero points": {m{"l.q_proj.qweight": {"I32", []int64{512, 4096}}, "l.q_proj.scales": {"F16", []int64{32, 4096}}}, "16M", "GPTQ 4-bit"},
		"bitsandbytes": {m{"l.q_proj.weight": {"U8", []int64{8388608, 1}}, "l.q_proj.weight.absmax": {"F32", []int64{262144}}, "l.q_proj.weight.quant_map": {"F32", []int64{16}},
			"l.q_proj.weight.quant_state.bitsandbytes__nf4": {"U8", []int64{85}}, "l.norm.weight": {"F16", []int64{4096}}}, "16M", "NF4"},
		"llm-compressor": {m{"l.q_proj.weight_packed": {"I32", []int64{4096, 512}}, "l.q_proj.weight_scale": {"F16", []int64{4096, 32}}, "l.q_proj.weight_shape": {"I64", []int64{2}}}, "16M", "4-bit"},
		"gpt-oss":        {m{"l.fc1_weight.blocks": {"U8", []int64{32, 5760, 90, 16}}, "l.fc1_weight.scales": {"U8", []int64{32, 5760, 90}}, "l.q_proj.weight": {"BF16", []int64{4096, 2880}}}, "542M", "MXFP4"},
		"plain":          {m{"l.q_proj.weight": {"BF16", []int64{4096, 4096}}, "l.q_proj.bias": {"F32", []int64{4096}}}, "16M", "BF16"},
		"FP8":            {m{"l.q_proj.weight": {"F8_E4M3", []int64{4096, 4096}}, "l.q_proj.scale_weight": {"F32", nil}, "scaled_fp8": {"F8_E4M3", []int64{2}}}, "16M", "FP8"},
	} {
		if p, q := weigh(c.h); p != c.params || q != c.quant {
			t.Errorf("%s: %s %s, want %s %s", name, p, q, c.params, c.quant)
		}
	}
}

func TestNames(t *testing.T) {
	for n, want := range map[string][2]string{
		"Qwen3-8B-Q4_K_M.gguf":                 {"8B", "Q4_K_M"},
		"gemma-4-E4B-it-UD-Q5_K_XL.gguf":       {"E4B", "Q5_K_XL"},
		"Mixtral-8x7B-Instruct-v0.1.Q4_0.gguf": {"8X7B", "Q4_0"},
		"llama-3.2-1b-instruct-IQ3_XXS.gguf":   {"1B", "IQ3_XXS"},
		"flux1-dev-fp8.safetensors":            {"", "FP8"},
		"smollm2-360m-instruct-bf16.gguf":      {"360M", "BF16"},
		"gpt-oss-20b-mxfp4.gguf":               {"20B", "MXFP4"},
		"Qwen3.6-35B-A3B-UD-IQ2_M.gguf":        {"35B", "IQ2_M"},
	} {
		if p, q := Params(n), Quant(n); p != want[0] || q != want[1] {
			t.Errorf("%s: %q %q", n, p, q)
		}
	}
	if s, i, n, ext, ok := Shard("big-Q8_0-00002-of-00011.gguf"); !ok || s != "big-Q8_0" || i != 2 || n != 11 || ext != ".gguf" {
		t.Error("shard")
	}
	for n, want := range map[string]string{"llama3.1:8b": "meta", "nemotron-mini": "nvidia", "qwen2.5-coder:7b": "qwen", "deepseek-r1:8b": "deepseek", "phi4": "microsoft", "dolphin3": "dolphin", "nomic-embed-text": "", "gemma4:e4b": "gemma", "sdxl_base": "stability", "codellama:7b": "meta", "graphite": ""} {
		if got := Brand(n); got != want {
			t.Errorf("brand %s: %q want %q", n, got, want)
		}
	}
}
