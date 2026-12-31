//go:build !windows

// Command devserver runs Ximium in an ordinary browser on a made-up computer, so
// the whole app can be worked on for every system from any of them.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"ximium/internal/app"
	"ximium/internal/fixture"
)

func main() {
	fixture.Act()
	addr := flag.String("addr", "127.0.0.1:7420", "where to listen")
	kind := flag.String("system", "windows", "which made-up computer: windows, linux or darwin")
	root := flag.String("root", "", "its folder; /tmp/ximium-<system> unless given")
	dist := flag.String("dist", "frontend/dist", "built pages")
	pace := flag.String("pace", "1", "speed of the made-up installers; 0 is instant")
	flag.Parse()
	if *root == "" {
		*root = "/tmp/ximium-" + *kind
	}
	build, mark := map[string]func(string) error{"windows": fixture.Build, "linux": fixture.BuildLinux, "darwin": fixture.BuildMac}[*kind], "system.txt"
	if build == nil {
		log.Fatal("no such system: ", *kind)
	}
	if *kind == "windows" {
		mark = "registry.json"
	}
	if _, err := os.Stat(filepath.Join(*root, mark)); err != nil {
		if err := errors.Join(os.MkdirAll(*root, 0o755), build(*root)); err != nil {
			log.Fatal(err)
		}
	}
	if err := fixture.Arm(*root); err != nil {
		log.Fatal(err)
	}
	defer fixture.Tidy(*root)
	os.Setenv("XIMIUM_FAKE_PACE", *pace)
	if os.Getenv("OLLAMA_HOST") == "" {
		os.Setenv("OLLAMA_HOST", "127.0.0.1:11434")
	}

	a := app.New(fixture.System(*root))
	var mu sync.Mutex
	subs := map[chan []byte]bool{}
	a.Emit = func(name string, data any) {
		b, err := json.Marshal(map[string]any{"name": name, "data": data})
		if err != nil {
			log.Println(name, err)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		for c := range subs {
			select {
			case c <- b:
			default:
			}
		}
	}
	a.PickFolder = func(string, string) string { return a.Sys.Home }
	a.Start(context.Background())

	http.HandleFunc("POST /rpc/{method}", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		out, err := a.Call(r.PathValue("method"), string(b))
		if err != nil {
			w.WriteHeader(500)
			fmt.Fprint(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	http.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		c := make(chan []byte, 4096)
		mu.Lock()
		subs[c] = true
		mu.Unlock()
		defer func() { mu.Lock(); delete(subs, c); mu.Unlock() }()
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": hello\n\n")
		w.(http.Flusher).Flush()
		for {
			select {
			case <-r.Context().Done():
				return
			case b := <-c:
				fmt.Fprintf(w, "data: %s\n\n", b)
				w.(http.Flusher).Flush()
			}
		}
	})
	http.HandleFunc("GET /icon/", a.ServeIcon)
	http.Handle("GET /", http.FileServer(http.Dir(*dist)))
	log.Println("Ximium on http://" + *addr)
	log.Fatal(http.ListenAndServe(*addr, nil))
}
