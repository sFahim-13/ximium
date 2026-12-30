// Package shell is the part of Yapp that touches the Windows desktop: opening
// pages, folders and terminals, the Recycle Bin, and program icons.
package shell

import (
	"sort"
	"strings"
)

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

// Tab is what a terminal shows.
type Tab struct {
	Cmd  []string
	Note string // printed before it starts
	// Set holds variables the command must see. Windows Terminal may give its
	// tabs an environment of its own, so the prompt itself sets these.
	Set map[string]string
}

func (t Tab) line() string {
	var parts []string
	for k, v := range t.Set {
		parts = append(parts, "set "+k+"="+v)
	}
	sort.Strings(parts)
	if t.Note != "" {
		parts = append(parts, "echo "+t.Note)
	}
	return strings.Join(append(parts, CommandLine(t.Cmd)), "& ")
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
