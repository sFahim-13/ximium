//go:build windows

package app

import (
	"context"
	"errors"

	"ximium/internal/catalog"
	"ximium/internal/proc"
	"ximium/internal/scan"
	"ximium/internal/sys"
	"ximium/internal/tasks"
)

// What only Linux and Mac have, see unix.go.

type work = func(ctx context.Context, r *tasks.Run) error

// Goes says what else a removal would take along. Windows has no such thing.
type Goes struct {
	Also []string `json:"also"`
	Stop string   `json:"stop,omitempty"`
}

var errOther = errors.New("Ximium cannot do this on Windows")

func (a *App) unixPlan(*catalog.Tool, catalog.Method, *Plan)                {}
func (a *App) goes(*scan.Item) Goes                                         { return Goes{Also: []string{}} }
func (a *App) updateSystem([]string) (tasks.Task, error)                    { return tasks.Task{}, errOther }
func (a *App) distroTool() (kind, exe string)                               { return "", "" }
func (a *App) brew() string                                                 { return "" }
func (a *App) shops() []string                                              { return []string{} }
func (a *App) distro() string                                               { return "" }
func (a *App) tools() []*catalog.Tool                                       { return catalog.On("windows") }
func unixGPUs(*sys.System) []GPU                                            { return nil }
func (a *App) isUnit(*scan.Item) bool                                       { return false }
func (a *App) startUnit(*scan.Item, *catalog.Tool, *pending)                {}
func (a *App) commandOf(*scan.Item, string) string                          { return "" }
func (a *App) unixLaunch(*scan.Item) error                                  { return errOther }
func (a *App) unixUpdate(*scan.Item) (work, error)                          { return nil, errOther }
func (a *App) unixRemove(*scan.Item) (work, error)                          { return nil, errOther }
func (a *App) unixPackage(string, string) (work, error)                     { return nil, errOther }
func (a *App) unixSearch(context.Context, string, string) ([]Hit, error)    { return nil, errOther }
func (a *App) systemUpdates(context.Context, []scan.Item) map[string]Update { return nil }
func (a *App) ownNewest(context.Context, *scan.Item) (string, error)        { return "", nil }
func (a *App) onPath(*tasks.Run, string) error                              { return nil }
func (a *App) newNode(context.Context, *tasks.Run, string) error            { return errOther }
func (a *App) newUV(context.Context, *tasks.Run) error                      { return errOther }
func (a *App) newDocker(context.Context, *tasks.Run) error                  { return errOther }
func (a *App) dockerEngine(context.Context, *tasks.Run) error               { return errOther }

func (a *App) endUnits(_ *scan.Item, ps []proc.Proc) ([]proc.Proc, error) { return ps, nil }

func (a *App) unixInstall(context.Context, *tasks.Run, *catalog.Tool, catalog.Method) error {
	return errOther
}

func (a *App) asRoot(context.Context, *tasks.Run, string, func(string) bool, ...string) error {
	return errOther
}
