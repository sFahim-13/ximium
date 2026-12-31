// Package shell is the part of Ximium that touches the Windows desktop: opening
// pages, folders and terminals, the Recycle Bin, and program icons.
package shell

import (
	"debug/pe"
	"errors"
	"slices"
	"strings"
)

// ErrSlow says that the system has not come up with an icon in time.
var ErrSlow = errors.New("the system does not answer")

// quote wraps an argument for cmd.exe.
func quote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t&()[]{}^=;!'+,`~") {
		return s
	}
	return `"` + s + `"`
}

// CommandLine joins a command for cmd /k.
func CommandLine(cmd []string) string {
	q := make([]string, len(cmd))
	for i, c := range cmd {
		q[i] = quote(c)
	}
	return strings.Join(q, " ")
}

// prompt is the line a terminal starts with: a note, then the command.
func prompt(note string, cmd []string) string {
	line := CommandLine(cmd)
	if note != "" {
		line = "echo " + note + "& " + line
	}
	return line
}

// Console reports whether a program shows itself in a terminal only. Some with
// windows of their own are marked as console programs too, Blender for one.
func Console(exe string) bool {
	f, err := pe.Open(exe)
	if err != nil {
		return false
	}
	defer f.Close()
	var kind uint16
	switch h := f.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		kind = h.Subsystem
	case *pe.OptionalHeader32:
		kind = h.Subsystem
	}
	if kind != pe.IMAGE_SUBSYSTEM_WINDOWS_CUI {
		return false
	}
	uses, _ := f.ImportedSymbols()
	return !slices.ContainsFunc(uses, func(s string) bool { return strings.HasPrefix(s, "CreateWindowEx") })
}

// SplitCommand separates a registry command such as
// `"C:\Program Files\X\unins.exe" /S` into the program and the rest. The path
// is not always quoted, so exists decides where an unquoted one ends.
func SplitCommand(line string, exists func(string) bool) (exe, args string) {
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, `"`) {
		if i := strings.IndexByte(line[1:], '"'); i >= 0 {
			return line[1 : 1+i], strings.TrimSpace(line[i+2:])
		}
		return strings.Trim(line, `"`), ""
	}
	for i := 0; i < len(line); i++ {
		if line[i] == ' ' {
			p := line[:i]
			if exists(p) || exists(p+".exe") {
				return p, strings.TrimSpace(line[i:])
			}
		}
	}
	if exists(line) {
		return line, ""
	}
	exe, args, _ = strings.Cut(line, " ")
	return exe, strings.TrimSpace(args)
}
