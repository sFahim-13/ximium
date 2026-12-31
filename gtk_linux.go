//go:build production

package main

/*
#cgo pkg-config: gtk+-3.0
#include <gtk/gtk.h>

static gboolean ximium_dark(gpointer dark) {
	GtkSettings *s = gtk_settings_get_default();
	if (s) g_object_set(s, "gtk-application-prefer-dark-theme", GPOINTER_TO_INT(dark), NULL);
	return G_SOURCE_REMOVE;
}

static void ximium_prefer_dark(int dark) { g_idle_add(ximium_dark, GINT_TO_POINTER(dark)); }
*/
import "C"

// preferDark has GTK draw the frame dark or light. The page inside learns the
// same from it.
func preferDark(dark bool) {
	n := C.int(0)
	if dark {
		n = 1
	}
	C.ximium_prefer_dark(n)
}
