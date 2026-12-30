//go:build !windows

package scan

import "strings"

// Tests put the version in a file next to the program.
func FileVersion(path string) string {
	return strings.TrimSpace(string(readSmall(path+".version", 100)))
}

func indirectString(string) string { return "" }

func uiLanguage() string { return "en-US" }
