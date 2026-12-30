package catalog

// LLM is a model family in the Ollama library, with the sizes worth offering.
type LLM struct {
	Name  string    `json:"name"`
	Title string    `json:"title"`
	Brand string    `json:"brand"`
	By    string    `json:"by"`
	Blurb string    `json:"blurb"`
	Use   string    `json:"use"` // chat, code, small, vision, embed
	Can   []string  `json:"can,omitempty"`
	Sizes []LLMSize `json:"sizes"`
}

// LLMSize is one download. GB and context are as listed in the library on
// 30 December 2026.
type LLMSize struct {
	Tag string  `json:"tag"`
	GB  float64 `json:"gb"`
	Ctx int     `json:"ctx"` // thousands of tokens
}

// Models is the short list on the Install page. Any other name can be typed.
var Models = []LLM{
	{"qwen3.8", "Qwen 3.8", "qwen", "Alibaba", "Strong all-rounder for coding, research and long agent runs.", "chat", []string{"vision", "tools", "thinking"},
		[]LLMSize{{"27b", 18, 256}}},
	{"gemma4", "Gemma 4", "gemma", "Google", "Works well at every size, from laptops up.", "chat", []string{"vision", "tools", "thinking"},
		[]LLMSize{{"e2b", 4.6, 128}, {"e4b", 6.6, 128}, {"12b", 7.7, 256}, {"26b", 16, 256}, {"31b", 19, 256}}},
	{"qwen3.5", "Qwen 3.5", "qwen", "Alibaba", "The widest choice of sizes, all with vision.", "chat", []string{"vision", "tools", "thinking"},
		[]LLMSize{{"0.8b", 1.2, 256}, {"2b", 2.7, 256}, {"4b", 3.3, 256}, {"9b", 6.6, 256}, {"27b", 17, 256}, {"35b", 22, 256}, {"122b", 81, 256}}},
	{"gpt-oss", "gpt-oss", "openai", "OpenAI", "Open-weight reasoning models for agent work.", "chat", []string{"tools", "thinking"},
		[]LLMSize{{"20b", 14, 128}, {"120b", 65, 128}}},
	{"ministral-3", "Ministral 3", "mistral", "Mistral", "Made for ordinary PCs, with vision.", "chat", []string{"vision", "tools"},
		[]LLMSize{{"3b", 3.0, 256}, {"8b", 6.0, 256}, {"14b", 9.1, 256}}},
	{"granite4.2", "Granite 4.2", "ibm", "IBM", "Business-friendly models that follow formats closely.", "chat", []string{"tools", "thinking"},
		[]LLMSize{{"3b", 2.2, 128}, {"8b", 5.3, 128}, {"30b", 18, 128}}},
	{"nemotron-3-nano", "Nemotron 3 Nano", "nvidia", "NVIDIA", "Efficient agent model with a very long context.", "chat", []string{"tools", "thinking"},
		[]LLMSize{{"4b", 2.8, 256}, {"30b", 18, 1000}}},
	{"deepseek-r1", "DeepSeek R1", "deepseek", "DeepSeek", "Thinks step by step before it answers.", "chat", []string{"tools", "thinking"},
		[]LLMSize{{"1.5b", 1.1, 128}, {"7b", 4.7, 128}, {"8b", 5.2, 128}, {"14b", 9.0, 128}, {"32b", 20, 128}, {"70b", 43, 128}}},
	{"qwen3.6", "Qwen 3.6", "qwen", "Alibaba", "Built for coding agents that work across many files.", "code", []string{"vision", "tools", "thinking"},
		[]LLMSize{{"27b", 18, 256}, {"35b", 23, 256}}},
	{"qwen3-coder", "Qwen3 Coder", "qwen", "Alibaba", "Fast coding model for long projects.", "code", []string{"tools"},
		[]LLMSize{{"30b", 19, 256}}},
	{"devstral-small-2", "Devstral Small 2", "mistral", "Mistral", "Explores codebases and edits several files at once.", "code", []string{"vision", "tools"},
		[]LLMSize{{"24b", 15, 384}}},
	{"llama3.2", "Llama 3.2", "meta", "Meta", "Tiny and quick, good for simple jobs.", "small", []string{"tools"},
		[]LLMSize{{"1b", 1.3, 128}, {"3b", 2.0, 128}}},
	{"phi4-mini", "Phi-4 mini", "microsoft", "Microsoft", "Small model with a knack for reasoning.", "small", []string{"tools"},
		[]LLMSize{{"3.8b", 2.5, 128}}},
	{"qwen3-vl", "Qwen3 VL", "qwen", "Alibaba", "Reads images, screenshots and documents.", "vision", []string{"vision", "tools", "thinking"},
		[]LLMSize{{"2b", 1.9, 256}, {"4b", 3.3, 256}, {"8b", 6.2, 256}, {"30b", 20, 256}, {"32b", 21, 256}}},
	{"glm-ocr", "GLM-OCR", "zai", "Z.ai", "Turns scans and photos of documents into text.", "vision", []string{"vision"},
		[]LLMSize{{"q8_0", 1.8, 128}, {"bf16", 2.7, 128}}},
	{"translategemma", "TranslateGemma", "gemma", "Google", "Translates between 55 languages.", "vision", []string{"vision"},
		[]LLMSize{{"4b", 3.3, 128}, {"12b", 8.1, 128}, {"27b", 17, 128}}},
	{"nomic-embed-text", "Nomic Embed Text", "nomic", "Nomic", "The usual first choice for search over your files.", "embed", []string{"embedding"},
		[]LLMSize{{"latest", 0.27, 2}}},
	{"embeddinggemma", "EmbeddingGemma", "gemma", "Google", "Small multilingual embeddings.", "embed", []string{"embedding"},
		[]LLMSize{{"300m", 0.62, 2}}},
	{"qwen3-embedding", "Qwen3 Embedding", "qwen", "Alibaba", "Better search quality at larger sizes.", "embed", []string{"embedding"},
		[]LLMSize{{"0.6b", 0.64, 32}, {"4b", 2.5, 40}, {"8b", 4.7, 40}}},
	{"bge-m3", "BGE-M3", "baai", "BAAI", "Handles long passages in over 100 languages.", "embed", []string{"embedding"},
		[]LLMSize{{"567m", 1.2, 8}}},
}
