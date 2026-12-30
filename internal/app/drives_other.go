//go:build !windows

package app

import (
	"context"

	"yapp/internal/scan"
)

func (a *App) readTables(ctx context.Context) (scan.DriveScan, error) {
	d := scan.WalkDrives(ctx, a.Sys, false)
	d.Table = true
	return d, ctx.Err()
}
