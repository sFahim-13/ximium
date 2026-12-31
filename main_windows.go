package main

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"ximium/internal/app"
	"ximium/internal/proc"
	"ximium/internal/sys"
)

func systemCommand(name string, args []string) (code int, ok bool) {
	if len(args) != 1 {
		return 0, false
	}
	switch name {
	case "--ctrl-c": // presses Ctrl+C in another console, see proc.Interrupt
		return proc.InterruptMain(args[0]), true
	case "--drive-scan": // reads the file tables with administrator rights
		return app.DriveScanMain(args[0]), true
	}
	return 0, false
}

// look comes before anything that Ximium does on this computer. It asks
// services to end with Ctrl+C, so they have to listen to that, even if whoever
// started Ximium does not want to hear of it.
func look() { syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler").Call(0, 0) }

// prepare runs before anything else. When Ximium is open already, that window
// may come to the front instead.
func prepare() {
	look()
	syscall.NewLazyDLL("user32.dll").NewProc("AllowSetForegroundWindow").Call(0xffffffff)
}

func darkSystem(s *sys.System) bool {
	return sys.Num(s.Reg.Values("HKCU", `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, sys.View64), "AppsUseLightTheme") == 0
}

func setTheme(c context.Context, theme string) {
	switch theme {
	case "light":
		runtime.WindowSetLightTheme(c)
	case "dark":
		runtime.WindowSetDarkTheme(c)
	default:
		runtime.WindowSetSystemDefaultTheme(c)
	}
}

// domReady takes away what the toolkit set for the page alone; programs started
// from here must not inherit it.
func domReady(context.Context) {
	for _, k := range []string{"PIPE_FOR_SCRIPT_DEBUGGER", "ADDITIONAL_BROWSER_ARGUMENTS", "RELEASE_CHANNEL_PREFERENCE", "BROWSER_EXECUTABLE_FOLDER", "USER_DATA_FOLDER"} {
		_ = os.Unsetenv("WEBVIEW2_" + k)
	}
}

// dress adds what is special about a window on Windows.
func dress(o *options.App, a *app.App, s *sys.System) {
	light, lightText, dark, darkText := windows.RGB(0xe6, 0xe7, 0xe9), windows.RGB(0x3c, 0x3f, 0x44), windows.RGB(0x14, 0x15, 0x16), windows.RGB(0xc4, 0xc6, 0xca)
	o.Windows = &windows.Options{
		Theme:                map[string]windows.Theme{"light": windows.Light, "dark": windows.Dark}[a.Theme()],
		WebviewGpuIsDisabled: true, DisablePinchZoom: true, WebviewBrowserPath: os.Getenv("XIMIUM_WEBVIEW2"),
		WebviewUserDataPath: filepath.Join(s.DataDir, "WebView"),
		CustomTheme: &windows.ThemeSettings{
			LightModeTitleBar: light, LightModeTitleBarInactive: light, LightModeTitleText: lightText, LightModeTitleTextInactive: windows.RGB(0x8a, 0x8d, 0x93),
			LightModeBorder: windows.RGB(0xc4, 0xc6, 0xca), LightModeBorderInactive: windows.RGB(0xd3, 0xd5, 0xd8),
			DarkModeTitleBar: dark, DarkModeTitleBarInactive: dark, DarkModeTitleText: darkText, DarkModeTitleTextInactive: windows.RGB(0x7c, 0x80, 0x87),
			DarkModeBorder: windows.RGB(0x34, 0x36, 0x3a), DarkModeBorderInactive: windows.RGB(0x2a, 0x2c, 0x2f),
		},
	}
}

var messageBox = syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW")

func box(title, text string, flags uintptr) uintptr {
	t, _ := syscall.UTF16PtrFromString(title)
	x, _ := syscall.UTF16PtrFromString(text)
	r, _, _ := messageBox.Call(0, uintptr(unsafe.Pointer(x)), uintptr(unsafe.Pointer(t)), flags)
	return r
}

// ask shows a question. The toolkit's own box has no say over its buttons.
func ask(_ context.Context, title, text string) bool {
	return box(title, text, 0x4 /* yes, no */ |0x30 /* warning */ |0x100 /* no first */ |0x10000 /* in front */) == 6
}

func tell(title, text string) { box(title, text, 0x10|0x10000) }
