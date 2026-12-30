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
