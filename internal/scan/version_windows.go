package scan

import (
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// FileVersion reads the version resource of a program.
func FileVersion(path string) string {
	n, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil || n == 0 || n > 16<<20 {
		return ""
	}
	buf := make([]byte, n)
	if err := windows.GetFileVersionInfo(path, 0, n, unsafe.Pointer(&buf[0])); err != nil {
		return ""
	}
	// The product version text is what people know a program by.
	var tr *struct{ lang, page uint16 }
	var size uint32
	if windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\VarFileInfo\Translation`, unsafe.Pointer(&tr), &size) == nil && size >= 4 {
		for _, k := range []string{"ProductVersion", "FileVersion"} {
			var p *uint16
			q := fmt.Sprintf(`\StringFileInfo\%04x%04x\%s`, tr.lang, tr.page, k)
			if windows.VerQueryValue(unsafe.Pointer(&buf[0]), q, unsafe.Pointer(&p), &size) == nil && size > 0 {
				if v := reDigits.FindString(strings.ReplaceAll(windows.UTF16PtrToString(p), ", ", ".")); v != "" {
					return strings.TrimSuffix(v, ".0.0")
				}
			}
		}
	}
	var fi *windows.VS_FIXEDFILEINFO
	if windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\`, unsafe.Pointer(&fi), &size) == nil && fi != nil {
		v := fmt.Sprintf("%d.%d.%d.%d", fi.FileVersionMS>>16, fi.FileVersionMS&0xffff, fi.FileVersionLS>>16, fi.FileVersionLS&0xffff)
		if v != "0.0.0.0" {
			return strings.TrimSuffix(v, ".0")
		}
	}
	return ""
}

var loadIndirect = windows.NewLazySystemDLL("shlwapi.dll").NewProc("SHLoadIndirectString")

// indirectString looks up a name that a Store app keeps in its resources.
func indirectString(ref string) string {
	in, err := windows.UTF16PtrFromString(ref)
	if err != nil {
		return ""
	}
	var buf [512]uint16
	if r, _, _ := loadIndirect.Call(uintptr(unsafe.Pointer(in)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0); r != 0 {
		return ""
	}
	return strings.TrimSpace(windows.UTF16ToString(buf[:]))
}

// uiLanguage is the language Windows speaks, such as "en-US".
func uiLanguage() string {
	if l, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME); err == nil && len(l) > 0 {
		return l[0]
	}
	return "en-US"
}
