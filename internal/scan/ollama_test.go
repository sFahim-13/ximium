package scan

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"ximium/internal/sys"
)

func TestAskOllama(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			t.Errorf("asked for %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"models":[
			{"name":"qwen3.5:9b","modified_at":"2026-12-01T10:00:00Z","size":6600000000,"digest":"abc","details":{"family":"qwen35","parameter_size":"9B","quantization_level":"Q4_K_M"}},
			{"name":"someone/writer:7b","size":4000000000,"digest":"def","details":{}},
			{"name":"hf.co/a/b:Q4_K_M","size":1,"digest":"ghi","details":{}},
			{"name":"big:cloud","size":300,"digest":"jkl","remote_host":"https://ollama.com:443","details":{}}]}`)
	}))
	defer srv.Close()
	s := sys.Unixlike("linux", t.TempDir(), "/home/dev")
	s.SetEnv(map[string]string{"OLLAMA_HOST": srv.URL})
	got := askOllama(context.Background(), s)
	if len(got) != 4 {
		t.Fatalf("%d models", len(got))
	}
	q := got[0]
	if q.ID != "ollama:qwen3.5:9b" || q.Size != 6600000000 || q.Brand != "qwen" || q.Web != "https://ollama.com/library/qwen3.5" || q.X["model"] != "qwen3.5:9b" || q.When == 0 || len(q.Facts) != 3 {
		t.Errorf("%+v", q)
	}
	if got[1].Web != "https://ollama.com/someone/writer" || got[2].Web != "" || got[3].X["cloud"] != "1" {
		t.Errorf("%+v", got[1:])
	}
}
