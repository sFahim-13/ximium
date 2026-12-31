//go:build !windows

package app

import (
	"context"

	"ximium/internal/scan"
)

func (a *App) readTables(ctx context.Context) (scan.DriveScan, error) {
	d := scan.WalkDrives(ctx, a.Sys, false)
	d.Table = true
	return d, ctx.Err()
}
