//go:build !windows

package sys

import (
	"context"
	"os"
	"time"
)

// Watch looks at the folders every second, which is enough for development.
func Watch(ctx context.Context, targets []Target, changed func(id string)) {
	last := make([]time.Time, len(targets))
	first := true
	for {
		for i, t := range targets {
			if t.Dir == "" {
				continue
			}
			var at time.Time
			if st, err := os.Stat(t.Dir); err == nil {
				at = st.ModTime()
			}
			if !first && !at.Equal(last[i]) {
				changed(t.ID)
			}
			last[i] = at
		}
		first = false
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}
