package main

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"ximium/internal/app"
	"ximium/internal/sys"
)

//go:embed winres/icon256.png
var icon []byte

func prepare() {
	look()
	// The page is drawn by the processor, so that the graphics card is left
	// alone. This one also crashes with some drivers.
	for _, kv := range [][2]string{{"WEBKIT_DISABLE_DMABUF_RENDERER", "1"}, {"WEBKIT_DISABLE_COMPOSITING_MODE", "1"}} {
		if os.Getenv(kv[0]) == "" {
			_ = os.Setenv(kv[0], kv[1])
		}
	}
}

func domReady(context.Context) {}

// theme is the person's choice: system, light or dark.
var theme atomic.Value

const portal = "org.freedesktop.portal.Settings"

// readPortal asks the desktop whether it prefers dark colours.
func readPortal(bus *dbus.Conn) (dark, known bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	var v dbus.Variant
	err := bus.Object("org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop").
		CallWithContext(ctx, portal+".Read", 0, "org.freedesktop.appearance", "color-scheme").Store(&v)
	if err != nil {
		return false, false
	}
	return isDark(v)
}

func isDark(v dbus.Variant) (dark, known bool) {
	x := v.Value()
	if in, ok := x.(dbus.Variant); ok {
		x = in.Value()
	}
	n, ok := x.(uint32)
	return n == 1, ok
}

func darkSystem(*sys.System) bool {
	if bus, err := dbus.ConnectSessionBus(); err == nil {
		defer bus.Close()
		if dark, known := readPortal(bus); known {
			return dark
		}
	}
	return strings.Contains(strings.ToLower(os.Getenv("GTK_THEME")), "dark")
}

func setTheme(_ context.Context, t string) {
	theme.Store(t)
	switch t {
	case "light":
		preferDark(false)
	case "dark":
		preferDark(true)
	default:
		preferDark(darkSystem(nil))
	}
}

// followDesktop changes the colours when the desktop does.
func followDesktop() {
	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		return
	}
	if bus.AddMatchSignal(dbus.WithMatchInterface(portal), dbus.WithMatchMember("SettingChanged")) != nil {
		return
	}
	c := make(chan *dbus.Signal, 8)
	bus.Signal(c)
	for s := range c {
		if len(s.Body) < 3 || s.Body[0] != "org.freedesktop.appearance" || s.Body[1] != "color-scheme" || theme.Load() != "system" {
			continue
		}
		if v, ok := s.Body[2].(dbus.Variant); ok {
			dark, _ := isDark(v)
			preferDark(dark)
		}
	}
}

// dress adds what is special about a window on Linux.
func dress(o *options.App, a *app.App, _ *sys.System) {
	o.Linux = &linux.Options{Icon: icon, WebviewGpuPolicy: linux.WebviewGpuPolicyNever, ProgramName: "ximium"}
	start := o.OnStartup
	o.OnStartup = func(c context.Context) {
		setTheme(c, a.Theme())
		go followDesktop()
		start(c)
	}
}

func ask(c context.Context, title, text string) bool {
	r, err := runtime.MessageDialog(c, runtime.MessageDialogOptions{Type: runtime.QuestionDialog, Title: title, Message: text})
	return err != nil || r == "Yes"
}

// tell shows a problem when there is no window to show it in.
func tell(title, text string) {
	fmt.Fprintln(os.Stderr, title+": "+text)
	for _, c := range [][]string{{"zenity", "--error", "--title", title, "--text", text}, {"kdialog", "--title", title, "--error", text}, {"notify-send", title, text}} {
		if p, err := exec.LookPath(c[0]); err == nil && exec.Command(p, c[1:]...).Run() == nil {
			return
		}
	}
}
