//go:build !windows

package scan

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// A container can publish several ports, and Docker names them in no
// particular order. The page is on the one that the catalog knows.
func TestContainerPorts(t *testing.T) {
	dir, err := os.MkdirTemp("", "x") // a socket's path has to be short
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "d.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Setenv("XIMIUM_DOCKER", sock)
	mux := http.NewServeMux()
	mux.HandleFunc("/_ping", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("OK")) })
	mux.HandleFunc("/images/json", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("[]")) })
	mux.HandleFunc("/containers/json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[
{"Id":"aaaaaaaaaaaaaaaa","Names":["/qdrant"],"Image":"qdrant/qdrant:latest","State":"running","Ports":[{"PrivatePort":6334,"PublicPort":6334,"Type":"tcp"},{"PrivatePort":6333,"PublicPort":7333,"Type":"tcp"}]},
{"Id":"bbbbbbbbbbbbbbbb","Names":["/mine"],"Image":"me/mine","State":"running","Ports":[{"PrivatePort":53,"PublicPort":53,"Type":"udp"},{"PrivatePort":9443,"PublicPort":9443,"Type":"tcp"},{"PrivatePort":80,"PublicPort":8080,"Type":"tcp"}]},
{"Id":"cccccccccccccccc","Names":["/inside"],"Image":"me/inside","State":"running","Ports":[{"PrivatePort":80,"Type":"tcp"}]}]`))
	})
	go func() { _ = http.Serve(l, mux) }()

	got, err := scanDocker(context.Background(), nil)
	if err != nil || len(got) != 3 {
		t.Fatalf("%+v, %v", got, err)
	}
	for i, want := range []string{"7333", "8080", ""} {
		if p := got[i].X["port"]; p != want {
			t.Errorf("%s: port %q, not %q", got[i].Name, p, want)
		}
	}
}
