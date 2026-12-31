//go:build !windows

package docker

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// Sockets are the places where a Docker engine, or one that speaks its
// language, may listen. It is empty until Ximium looks at the computer it runs
// on: the Docker of a machine that runs tests is none of their business.
var Sockets []string

// UsualSockets lists where the common engines put theirs.
func UsualSockets(home string) []string {
	var out []string
	if h, ok := strings.CutPrefix(os.Getenv("DOCKER_HOST"), "unix://"); ok {
		out = append(out, h)
	}
	out = append(out, "/var/run/docker.sock")
	for _, p := range []string{".docker/run/docker.sock", ".docker/desktop/docker.sock", ".orbstack/run/docker.sock", ".colima/default/docker.sock", ".colima/docker.sock", ".rd/docker.sock"} {
		out = append(out, filepath.Join(home, p))
	}
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		out = append(out, filepath.Join(d, "docker.sock"), filepath.Join(d, "podman", "podman.sock"))
	}
	return out
}

func dial(ctx context.Context) (net.Conn, error) {
	list := Sockets
	if p := os.Getenv("XIMIUM_DOCKER"); p != "" {
		list = []string{p}
	}
	err := errors.New("no Docker engine")
	for _, p := range list {
		if _, e := os.Stat(p); e != nil {
			continue
		}
		c, e := (&net.Dialer{}).DialContext(ctx, "unix", p)
		if e == nil {
			return c, nil
		}
		err = e
	}
	return nil, err
}
