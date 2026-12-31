//go:build !windows

package docker

import (
	"context"
	"errors"
	"net"
	"os"
)

// Away from Windows Ximium only ever looks at a made-up PC, and the Docker of
// the machine that runs it has no place there. XIMIUM_DOCKER names one to use.
func dial(ctx context.Context) (net.Conn, error) {
	p := os.Getenv("XIMIUM_DOCKER")
	if p == "" {
		return nil, errors.New("no Docker engine")
	}
	return (&net.Dialer{}).DialContext(ctx, "unix", p)
}
