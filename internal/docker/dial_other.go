//go:build !windows

package docker

import (
	"context"
	"net"
	"os"
)

func dial(ctx context.Context) (net.Conn, error) {
	p := os.Getenv("XIMIUM_DOCKER")
	if p == "" {
		p = "/var/run/docker.sock"
	}
	return (&net.Dialer{}).DialContext(ctx, "unix", p)
}
