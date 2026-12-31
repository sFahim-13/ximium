package scan

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestModelTitle(t *testing.T) {
	for in, want := range map[string]string{
		"/x/qwen3-8b-q4_k_m.gguf":                                     "qwen3-8b-q4_k_m",
		"/x/Kokoro-82M-ONNX/onnx/model.onnx":                          "Kokoro-82M-ONNX",
		"/x/Kokoro-82M-ONNX/onnx/model_q8f16.onnx":                    "Kokoro-82M-ONNX",
		"/x/Some-Encoder/pytorch_model.pt":                            "Some-Encoder",
		"/x/sdxl-base/unet/diffusion_pytorch_model.fp16.safetensors":  "sdxl-base (unet)",
		"/x/sdxl-base/text_encoder_2/model.safetensors":               "sdxl-base (text encoder 2)",
		"/x/cache/whisper/medium.pt":                                  "Whisper medium",
		"/x/cache/whisper/whisper-large.pt":                           "whisper-large",
		"/x/runs/cats/weights/best.pt":                                "cats (best)",
		"/x/Vision-7B-GGUF/mmproj-model-f16.gguf":                     "Vision-7B-GGUF (vision)",
		"/x/Vision-7B-GGUF/mmproj-Vision-7B-f16.gguf":                 "mmproj-Vision-7B-f16",
		"/x/ComfyUI/models/vae/ae.safetensors":                        "ae",
		"/x/Speech/vocoder.safetensors":                               "Speech (vocoder)",
		"/x/Speech/text_encoder_2.safetensors":                        "Speech (text encoder 2)",
		"/x/whisper-base.en/onnx/decoder_model_merged_quantized.onnx": "whisper-base.en (decoder)",
		"/x/whisper-base.en/onnx/decoder_with_past_model.onnx":        "whisper-base.en (decoder)",
		"/x/Tiny-VL-ONNX/onnx/vision_encoder_q4f16.onnx":              "Tiny-VL-ONNX (vision encoder)",
		"/x/Tiny-VL-ONNX/onnx/embed_tokens_fp16.onnx":                 "Tiny-VL-ONNX (embed tokens)",
		"/x/Tiny-CLIP/onnx/vision_model_quantized.onnx":               "Tiny-CLIP (vision)",
		"/x/abc/0123456789abcdef0123456789abcdef01234567/model.onnx":  "abc",
		"/model.onnx": "model",
	} {
		name := filepath.Base(in)
		if got := modelTitle(strings.TrimSuffix(name, filepath.Ext(name)), filepath.Dir(in)); got != want {
			t.Errorf("%s: got %q, want %q", in, got, want)
		}
	}
}

func TestModelGroups(t *testing.T) {
	var files []modelPath
	add := func(p string, size int64) { files = append(files, modelPath{filepath.FromSlash(p), size, 1}) }
	add("/d/hub/models--acme--tiny-tts/snapshots/0123456789abcdef0123456789abcdef01234567/model.safetensors", 100)
	add("/d/hub/models--acme--tiny-tts/snapshots/0123456789abcdef0123456789abcdef01234567/voices/af.pt", 50)
	for _, n := range []string{"001", "002", "003", "074"} {
		add("/d/Big Voice/tensors/"+n+".safetensors", 10)
	}
	add("/d/m/llama-3-8b.gguf", 9)
	add("/d/m/llama-3-70b.gguf", 9)
	add("/d/m/big-00001-of-00002.gguf", 20)
	add("/d/m/big-00002-of-00002.gguf", 21)
	got := map[string]Item{}
	for _, it := range modelItems(files, "file") {
		got[it.Name] = it
	}
	if len(got) != 5 {
		t.Errorf("%d rows: %v", len(got), got)
	}
	tts := got["tiny-tts"]
	if tts.Size != 150 || tts.Publisher != "acme" || tts.Web != "https://huggingface.co/acme/tiny-tts" || filepath.Base(tts.Path) != "models--acme--tiny-tts" {
		t.Errorf("tiny-tts: %+v", tts)
	}
	if !strings.Contains(tts.X["files"], "models--acme--tiny-tts") || strings.Contains(tts.X["files"], "snapshots") {
		t.Errorf("deleting it takes %s", tts.X["files"])
	}
	if v := got["tensors"]; v.Size != 40 || len(v.Facts) == 0 {
		t.Errorf("series: %+v", v)
	}
	if v := got["big"]; v.Size != 41 {
		t.Errorf("split: %+v", v)
	}
}

func TestDue(t *testing.T) {
	ago := func(h int) int64 { return time.Now().Add(-time.Duration(h) * time.Hour).Unix() }
	for _, c := range []struct {
		d         DriveScan
		due, late bool
	}{
		{DriveScan{}, true, true},
		{DriveScan{At: ago(2), Rules: driveRules}, false, false},
		{DriveScan{At: ago(2), Rules: driveRules - 1}, true, false},
		{DriveScan{At: ago(30), Rules: driveRules}, true, false},
		{DriveScan{At: ago(80), Rules: driveRules}, true, true},
		{DriveScan{At: ago(-30), Rules: driveRules}, true, false},
	} {
		if due, late := c.d.Due(); due != c.due || late != c.late {
			t.Errorf("%+v: due %v, late %v", c.d, due, late)
		}
	}
}

func TestTidyName(t *testing.T) {
	for _, c := range [][3]string{
		{"Runtime - 8.0.21 (x64)", "8.0.21.35325", "Runtime (x64)"},
		{"Zipper 7.23 (64-bit)", "7.23.0", "Zipper (64-bit)"},
		{"side-canvas version 1.6.4", "1.6.4", "side-canvas"},
		{"Paint  Shop", "", "Paint Shop"},
		{"Office 2019", "16.0.1", "Office 2019"},
		{"Node 20.1", "18.2", "Node 20.1"},
		{"7.23", "7.23", "7.23"},
		{"JDK 21.0.9+10 (x64)", "21.0.9.10", "JDK (x64)"},
		{"Redist 2015-2022 - 14.40.33810", "14.40.33810.0", "Redist 2015-2022"},
	} {
		if got := tidyName(c[0], c[1]); got != c[2] {
			t.Errorf("%q %q: got %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestPackGUID(t *testing.T) {
	if got := packGUID("{90160000-008C-0000-1000-0000000FF1CE}"); got != "00006109C80000000100000000F01FEC" {
		t.Error(got)
	}
	if packGUID("Git_is1") != "" {
		t.Error("made a code out of a name")
	}
}

func TestJoinOffice(t *testing.T) {
	un := `"C:\Program Files\Common Files\Microsoft Shared\ClickToRun\OfficeClickToRun.exe" scenario=install`
	in := []regEntry{
		{key: "Home2024Retail - de-de", name: "Office Home 2024 - de-de", uninstall: un},
		{key: "Home2024Retail - en-us", name: "Office Home 2024 - en-us", uninstall: un},
		{key: "Home2024Retail - hi-in", name: "Office Home 2024 - hi-in", uninstall: un},
		{key: "Other - en-us", name: "Other - en-us", uninstall: `"C:\x\unins.exe"`},
	}
	got := joinOffice(in, "hi-IN")
	if len(got) != 2 || got[0].name != "Office Home 2024" || got[0].key != "Home2024Retail - hi-in" || strings.Join(got[0].langs, " ") != "de-de en-us hi-in" {
		t.Errorf("%+v", got)
	}
	if got := joinOffice(in, "fr-FR"); got[0].key != "Home2024Retail - en-us" {
		t.Errorf("without the language of Windows: %+v", got[0])
	}
}
