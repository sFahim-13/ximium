//go:build darwin && cgo

package shell

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework Foundation
#include <AppKit/AppKit.h>
#include <objc/runtime.h>
#include <stdlib.h>

extern void xQuitAsked(void); // in quit_darwin.go

static char *xTrash(const char *path) {
	@autoreleasepool {
		NSError *err = nil;
		NSURL *url = [NSURL fileURLWithPath:[NSString stringWithUTF8String:path]];
		if ([[NSFileManager defaultManager] trashItemAtURL:url resultingItemURL:nil error:&err]) return NULL;
		return strdup(err ? [[err localizedDescription] UTF8String] : "no reason given");
	}
}

// xIcon draws what the Finder shows for an app or file.
static void *xIcon(const char *path, int px, int *len) {
	@autoreleasepool {
		*len = 0;
		NSImage *img = [[NSWorkspace sharedWorkspace] iconForFile:[NSString stringWithUTF8String:path]];
		if (!img) return NULL;
		NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithBitmapDataPlanes:NULL pixelsWide:px pixelsHigh:px bitsPerSample:8 samplesPerPixel:4
			hasAlpha:YES isPlanar:NO colorSpaceName:NSDeviceRGBColorSpace bytesPerRow:0 bitsPerPixel:0];
		if (!rep) return NULL;
		[NSGraphicsContext saveGraphicsState];
		NSGraphicsContext *ctx = [NSGraphicsContext graphicsContextWithBitmapImageRep:rep];
		[NSGraphicsContext setCurrentContext:ctx];
		[ctx setImageInterpolation:NSImageInterpolationHigh];
		[img drawInRect:NSMakeRect(0, 0, px, px) fromRect:NSZeroRect operation:NSCompositingOperationCopy fraction:1.0];
		[ctx flushGraphics];
		[NSGraphicsContext restoreGraphicsState];
		NSData *png = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
		if (!png) return NULL;
		void *out = malloc([png length]);
		memcpy(out, [png bytes], [png length]);
		*len = (int)[png length];
		return out;
	}
}

// xQuit asks an app to quit, as its menu would. It says 0 for what is no app.
static int xQuit(int pid) {
	@autoreleasepool {
		NSRunningApplication *app = [NSRunningApplication runningApplicationWithProcessIdentifier:pid];
		return app && [app activationPolicy] != NSApplicationActivationPolicyProhibited && [app terminate];
	}
}

// xAppearance sets the colours of every window: 0 as the system has them, 1
// light, 2 dark.
static void xAppearance(int which) {
	dispatch_async(dispatch_get_main_queue(), ^{
		NSAppearanceName n = which == 2 ? NSAppearanceNameDarkAqua : NSAppearanceNameAqua;
		[NSApp setAppearance:which ? [NSAppearance appearanceNamed:n] : nil];
	});
}

// Wails says no to a quit that does not come from its own window or menu, and
// closes on its own a moment later. A Mac that is shutting down takes the no
// for an answer and stays on. This says "later" and then yes.
static NSApplicationTerminateReply xTerminate(id self, SEL cmd, NSApplication *app) {
	xQuitAsked();
	return NSTerminateLater;
}

static void xCatchQuit(void) {
	Class c = objc_getClass("AppDelegate");
	if (c) class_replaceMethod(c, @selector(applicationShouldTerminate:), (IMP)xTerminate, "Q@:@");
}

static void xAnswerQuit(int yes) {
	dispatch_async(dispatch_get_main_queue(), ^{ [NSApp replyToApplicationShouldTerminate:yes != 0]; });
}

static int xBar(void) {
	@autoreleasepool {
		[NSApplication sharedApplication];
		return (int)[NSWindow frameRectForContentRect:NSZeroRect styleMask:NSWindowStyleMaskTitled].size.height;
	}
}

static int xDark(void) {
	@autoreleasepool {
		return [[[NSUserDefaults standardUserDefaults] stringForKey:@"AppleInterfaceStyle"] isEqualToString:@"Dark"];
	}
}
*/
import "C"

import (
	"errors"
	"sync/atomic"
	"time"
	"unsafe"

	"ximium/internal/proc"
)

func init() { proc.QuitApp = func(pid int) bool { return C.xQuit(C.int(pid)) != 0 } }

// DarkMode reports whether the Mac is set to dark colours.
func DarkMode() bool { return C.xDark() != 0 }

// OnQuit lets f decide when the Mac asks Ximium to quit, as it does before it
// shuts down. After a yes the program ends at once, so f has to tidy up.
func OnQuit(f func() bool) {
	onQuit = f
	C.xCatchQuit()
}

func answerQuit(yes bool) {
	n := C.int(0)
	if yes {
		n = 1
	}
	C.xAnswerQuit(n)
}

// TitleBar is the height of the bar at the top of a window.
func TitleBar() int { return int(C.xBar()) }

// Appearance changes the colours of the window: system, light or dark.
func Appearance(theme string) {
	C.xAppearance(C.int(map[string]int{"light": 1, "dark": 2}[theme]))
}

func trashItem(p string) error {
	c := C.CString(p)
	defer C.free(unsafe.Pointer(c))
	if msg := C.xTrash(c); msg != nil {
		defer C.free(unsafe.Pointer(msg))
		return errors.New(C.GoString(msg))
	}
	return nil
}

var late atomic.Int32 // icons that are overdue

// Icon returns what the Finder shows for an app or file, twice as large as
// asked for, because nearly every Mac has a screen that needs it. A Mac that
// leaves a few of them unanswered is not asked for more until it catches up.
func Icon(path string, _, size int) ([]byte, error) {
	if late.Load() > 2 {
		return nil, ErrSlow
	}
	drawn := make(chan []byte, 1)
	go func() { drawn <- icon(path, 2*size) }()
	select {
	case b := <-drawn:
		if b == nil {
			return nil, errors.New("no icon")
		}
		return b, nil
	case <-time.After(5 * time.Second):
		late.Add(1)
		go func() { <-drawn; late.Add(-1) }()
		return nil, ErrSlow
	}
}

func icon(path string, size int) []byte {
	c := C.CString(path)
	defer C.free(unsafe.Pointer(c))
	var n C.int
	p := C.xIcon(c, C.int(size), &n)
	if p == nil {
		return nil
	}
	defer C.free(p)
	return C.GoBytes(p, n)
}
