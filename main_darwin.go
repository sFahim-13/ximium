package main

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"

	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"ximium/internal/app"
	"ximium/internal/shell"
	"ximium/internal/sys"
)

//go:embed winres/icon256.png
var icon []byte

func prepare() { look() }

func domReady(context.Context) {}

func darkSystem(*sys.System) bool { return shell.DarkMode() }

func setTheme(_ context.Context, t string) { shell.Appearance(t) }

// dress adds what is special about a window on a Mac. Copying and pasting only
// work with a menu that has them.
func dress(o *options.App, a *app.App, _ *sys.System) {
	o.Menu = menu.NewMenuFromItems(menu.AppMenu(), menu.EditMenu(), menu.WindowMenu())
	o.Mac = &mac.Options{TitleBar: mac.TitleBarDefault(), DisableZoom: false,
		About: &mac.AboutInfo{Title: "Ximium " + app.Version, Message: "All your AI tools. One small window.\n\nMade by XIM\nximworks.com/ximium\n\nFree software under the GPL 3", Icon: icon}}
	o.Height -= shell.TitleBar() // Wails takes it for the page alone, but measures the whole window
	start := o.OnStartup
	o.OnStartup = func(c context.Context) {
		setTheme(c, a.Theme())
		shell.OnQuit(func() bool {
			if o.OnBeforeClose(c) {
				return false
			}
			o.OnShutdown(c)
			return true
		})
		start(c)
	}
}

func ask(c context.Context, title, text string) bool {
	const yes, no = "Close Ximium", "Keep Open"
	r, err := runtime.MessageDialog(c, runtime.MessageDialogOptions{Type: runtime.QuestionDialog, Title: title, Message: text, Buttons: []string{yes, no}, DefaultButton: no, CancelButton: no})
	return err != nil || r == yes
}

func tell(title, text string) {
	fmt.Fprintln(os.Stderr, title+": "+text)
	_ = exec.Command("/usr/bin/osascript", "-e", "on run argv", "-e", "display alert (item 1 of argv) message (item 2 of argv) as critical", "-e", "end run", title, text).Run()
}
