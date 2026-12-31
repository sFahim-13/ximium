// Ximium finds, runs and installs local AI tools on a Windows PC.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"ximium/internal/app"
	"ximium/internal/proc"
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
	if len(os.Args) == 3 {
		switch os.Args[1] {
		case "--ctrl-c": // presses Ctrl+C in another console, see proc.Interrupt
			os.Exit(proc.InterruptMain(os.Args[2]))
		case "--drive-scan": // reads the file tables with administrator rights
			os.Exit(app.DriveScanMain(os.Args[2]))
		case "--selftest": // checks this PC and writes a report
			f, err := os.Create(os.Args[2])
			if err != nil {
				os.Exit(1)
			}
			code := app.SelfTest(f)
			f.Close()
			os.Exit(code)
		}
	}
	// When Ximium is open already, that window may come to the front instead.
	syscall.NewLazyDLL("user32.dll").NewProc("AllowSetForegroundWindow").Call(0xffffffff)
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
	theme := map[string]windows.Theme{"light": windows.Light, "dark": windows.Dark}[a.Theme()]
	back := options.NewRGB(0xfb, 0xfb, 0xfa)
	if a.Theme() == "dark" || a.Theme() == "system" && sys.Num(s.Reg.Values("HKCU", `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, sys.View64), "AppsUseLightTheme") == 0 {
		back = options.NewRGB(0x1e, 0x1f, 0x21)
	}
	light, lightText, dark, darkText := windows.RGB(0xe6, 0xe7, 0xe9), windows.RGB(0x3c, 0x3f, 0x44), windows.RGB(0x14, 0x15, 0x16), windows.RGB(0xc4, 0xc6, 0xca)
	state := options.Normal
	if at.Max {
		state = options.Maximised
	}
	var ctx context.Context
	err = wails.Run(&options.App{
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
			a.OnTheme = func(t string) {
				switch t {
				case "light":
					runtime.WindowSetLightTheme(c)
				case "dark":
					runtime.WindowSetDarkTheme(c)
				default:
					runtime.WindowSetSystemDefaultTheme(c)
				}
			}
			a.Start(c)
		},
		OnDomReady: func(context.Context) {
			// Set by the toolkit for the page alone; programs started from here
			// must not inherit them.
			for _, k := range []string{"PIPE_FOR_SCRIPT_DEBUGGER", "ADDITIONAL_BROWSER_ARGUMENTS", "RELEASE_CHANNEL_PREFERENCE", "BROWSER_EXECUTABLE_FOLDER", "USER_DATA_FOLDER"} {
				_ = os.Unsetenv("WEBVIEW2_" + k)
			}
		},
		OnBeforeClose: func(c context.Context) bool {
			if what := a.Unfinished(); what != "" {
				// The toolkit's own question box has no say over its buttons.
				if !ask("Ximium is still busy", what+"\n\nClose Ximium and stop it?") {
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
		Windows: &windows.Options{
			Theme: theme, WebviewGpuIsDisabled: true, DisablePinchZoom: true, WebviewBrowserPath: os.Getenv("XIMIUM_WEBVIEW2"),
			WebviewUserDataPath: filepath.Join(s.DataDir, "WebView"),
			CustomTheme: &windows.ThemeSettings{
				LightModeTitleBar: light, LightModeTitleBarInactive: light, LightModeTitleText: lightText, LightModeTitleTextInactive: windows.RGB(0x8a, 0x8d, 0x93),
				LightModeBorder: windows.RGB(0xc4, 0xc6, 0xca), LightModeBorderInactive: windows.RGB(0xd3, 0xd5, 0xd8),
				DarkModeTitleBar: dark, DarkModeTitleBarInactive: dark, DarkModeTitleText: darkText, DarkModeTitleTextInactive: windows.RGB(0x7c, 0x80, 0x87),
				DarkModeBorder: windows.RGB(0x34, 0x36, 0x3a), DarkModeBorderInactive: windows.RGB(0x2a, 0x2c, 0x2f),
			},
		},
	})
	if err != nil {
		tell("Ximium could not start", err.Error())
		os.Exit(1)
	}
}

var messageBox = syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW")

func box(title, text string, flags uintptr) uintptr {
	t, _ := syscall.UTF16PtrFromString(title)
	x, _ := syscall.UTF16PtrFromString(text)
	r, _, _ := messageBox.Call(0, uintptr(unsafe.Pointer(x)), uintptr(unsafe.Pointer(t)), flags)
	return r
}

func ask(title, text string) bool {
	return box(title, text, 0x4 /* yes, no */ |0x30 /* warning */ |0x100 /* no first */ |0x10000 /* in front */) == 6
}

func tell(title, text string) { box(title, text, 0x10|0x10000) }
