// Ximium finds, runs and installs local AI tools on Windows, Linux and Mac.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"ximium/internal/app"
	"ximium/internal/scan"
	"ximium/internal/sys"
)

//go:embed all:frontend/dist
var dist embed.FS

// Window is what the page can call.
type Window struct{ app *app.App }

// Call answers one request. args is JSON.
func (w *Window) Call(method, args string) (any, error) { return w.app.Call(method, args) }

// frame is where the window was when it was last closed.
type frame struct {
	W, H int
	Max  bool
}

func main() {
	if len(os.Args) > 1 {
		if code, ok := command(os.Args[1], os.Args[2:]); ok {
			os.Exit(code)
		}
	}
	prepare()
	s := sys.Current()
	app.Adopt(s.DataDir, filepath.Join(s.Local, "Yapp")) // what it was called until version 1.0.6
	a := app.New(s)
	file := filepath.Join(s.DataDir, "window.json")
	at := frame{W: 1240, H: 780}
	if b, err := os.ReadFile(file); err == nil {
		_ = json.Unmarshal(b, &at)
	}
	at.W, at.H = max(at.W, 820), max(at.H, 520)

	pages, err := fs.Sub(dist, "frontend/dist")
	if err != nil {
		panic(err)
	}
	back := options.NewRGB(0xfb, 0xfb, 0xfa)
	if a.Theme() == "dark" || a.Theme() == "system" && darkSystem(s) {
		back = options.NewRGB(0x1e, 0x1f, 0x21)
	}
	state := options.Normal
	if at.Max {
		state = options.Maximised
	}
	var ctx context.Context
	o := &options.App{
		Title: "Ximium", Width: at.W, Height: at.H, MinWidth: 820, MinHeight: 520, WindowStartState: state, BackgroundColour: back,
		AssetServer: &assetserver.Options{Assets: pages, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/icon/") {
				a.ServeIcon(w, r)
				return
			}
			http.NotFound(w, r)
		})},
		Bind: []any{&Window{a}}, EnableDefaultContextMenu: true, // the page keeps it for text fields
		OnStartup: func(c context.Context) {
			ctx = c
			a.Emit = func(name string, data any) { runtime.EventsEmit(c, name, data) }
			a.PickFolder = func(title, start string) string {
				d, _ := runtime.OpenDirectoryDialog(c, runtime.OpenDialogOptions{Title: title, DefaultDirectory: start})
				return d
			}
			a.Minimised = func() bool { return runtime.WindowIsMinimised(c) }
			a.OnTheme = func(t string) { setTheme(c, t) }
			a.Start(c)
		},
		OnDomReady: domReady,
		OnBeforeClose: func(c context.Context) bool {
			if what := a.Unfinished(); what != "" {
				if !ask(c, "Ximium is still busy", what+"\n\nClose Ximium and stop it?") {
					return true
				}
			}
			at.Max = runtime.WindowIsMaximised(c)
			if !at.Max && !runtime.WindowIsMinimised(c) {
				at.W, at.H = runtime.WindowGetSize(c)
			}
			b, _ := json.Marshal(at)
			_ = scan.WriteFile(file, b)
			return false
		},
		OnShutdown: func(context.Context) { a.Close() },
		SingleInstanceLock: &options.SingleInstanceLock{UniqueId: "ximium-9e1b7c52", OnSecondInstanceLaunch: func(options.SecondInstanceData) {
			if ctx != nil {
				runtime.WindowUnminimise(ctx)
				runtime.WindowShow(ctx)
			}
		}},
	}
	dress(o, a, s)
	if err := wails.Run(o); err != nil {
		tell("Ximium could not start", err.Error())
		os.Exit(1)
	}
}

// command runs what Ximium does without its window.
func command(name string, args []string) (code int, ok bool) {
	switch {
	case name == "--selftest" && len(args) == 1: // looks at this computer and writes a report
		look()
		return report(args[0], app.SelfTest), true
	case name == "--do" && len(args) > 1: // installs, starts and so on: report, what, which tools
		look()
		return report(args[0], func(f io.Writer) int { return app.Do(f, args[1], args[2:]) }), true
	}
	return systemCommand(name, args)
}

func report(path string, write func(io.Writer) int) int {
	if path == "-" {
		return write(os.Stdout)
	}
	f, err := os.Create(path)
	if err != nil {
		return 1
	}
	defer f.Close()
	return write(f)
}
