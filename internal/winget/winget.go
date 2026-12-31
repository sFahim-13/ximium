// Package winget understands what the Windows Package Manager prints.
package winget

import (
	"strings"
	"unicode"
)

// Row is one line of a winget table.
type Row struct {
	Name, ID, Version, Available, Source string
	CutName, CutID                       bool // shortened to fit, ends in …
}

// width is how many columns a character takes up in a console.
func width(r rune) int {
	switch {
	case unicode.Is(unicode.Mn, r) || r == 0x200d || r >= 0xfe00 && r <= 0xfe0f:
		return 0
	case r >= 0x1100 && (r <= 0x115f || r >= 0x2e80 && r <= 0xa4cf && r != 0x303f || r >= 0xac00 && r <= 0xd7a3 ||
		r >= 0xf900 && r <= 0xfaff || r >= 0xfe30 && r <= 0xfe6f || r >= 0xff00 && r <= 0xff60 || r >= 0xffe0 && r <= 0xffe6 ||
		r >= 0x1f300 && r <= 0x1f64f || r >= 0x1f900 && r <= 0x1f9ff || r >= 0x20000 && r <= 0x3fffd):
		return 2
	}
	return 1
}

// starts returns the console columns at which words begin.
func starts(s string) []int {
	var out []int
	col, space := 0, true
	for _, r := range s {
		if r != ' ' && space {
			out = append(out, col)
		}
		space = r == ' '
		col += width(r)
	}
	return out
}

func cut(s string, at []int) []string {
	out := make([]string, len(at))
	var b strings.Builder
	col, k := 0, -1
	flush := func() {
		if k >= 0 {
			out[k] = strings.TrimSpace(b.String())
		}
		b.Reset()
	}
	for _, r := range s {
		for k+1 < len(at) && col >= at[k+1] {
			flush()
			k++
		}
		b.WriteRune(r)
		col += width(r)
	}
	flush()
	return out
}

// Table reads the rows of every table in the output. columns names what each
// column holds, because the headings are in the language of Windows. Tables
// with a different number of columns are matched from both ends: the first two
// are always the name and the ID, the last is the source.
func Table(lines []string, upgrade bool) []Row {
	var out []Row
	var at []int
	prev := ""
	for _, l := range lines {
		if i := strings.LastIndexByte(l, '\r'); i >= 0 {
			l = l[i+1:]
		}
		l = strings.TrimRight(l, " \r\n")
		if len(l) > 20 && strings.Trim(l, "-") == "" {
			at = starts(prev)
			if len(at) < 3 {
				at = nil
			}
			prev = l
			continue
		}
		prev = l
		if at == nil {
			continue
		}
		if strings.TrimSpace(l) == "" {
			at = nil
			continue
		}
		c := cut(l, at)
		r := Row{Name: c[0], ID: c[1], Version: c[2]}
		if r.ID == "" || strings.ContainsRune(r.ID, ' ') || r.Version == "" {
			at = nil // a sentence below the table
			continue
		}
		if upgrade && len(c) >= 4 {
			r.Available = c[3]
		}
		if len(c) >= 4 && !(upgrade && len(c) == 4) {
			r.Source = c[len(c)-1]
		}
		r.CutName, r.CutID = strings.HasSuffix(r.Name, "…"), strings.HasSuffix(r.ID, "…")
		r.Name, r.ID = strings.TrimSuffix(r.Name, "…"), strings.TrimSuffix(r.ID, "…")
		out = append(out, r)
	}
	return out
}

// Messages for the codes people actually meet. The rest are left as numbers.
var codes = map[uint32]string{
	0x8A150005: "The install was stopped",
	0x8A150006: "The installer could not be started",
	0x8A150008: "The download failed. Check the internet connection and try again",
	0x8A15000B: "winget's list of sources is damaged. Run \"winget source reset --force\" as administrator",
	0x8A15000F: "winget's package list is missing. Run \"winget source update\" and try again",
	0x8A150010: "There is no version of this program for this PC",
	0x8A150011: "The download did not match its published fingerprint, so it was not installed. This often fixes itself within a day",
	0x8A150014: "winget does not have this package any more",
	0x8A150019: "This needs administrator rights",
	0x8A15002B: "It is already up to date",
	0x8A15002D: "Windows security stopped the installer",
	0x8A15002E: "The download was incomplete. Try again",
	0x8A15003A: "This PC's administrator does not allow it",
	0x8A150049: "The installer failed",
	0x8A15004F: "The installed version is already newer",
	0x8A150056: "This installer refuses to run as administrator. Start Ximium normally and try again",
	0x8A150057: "Its files are in use or were changed. Close the program and try again",
	0x8A150061: "It is already installed",
	0x8A150068: "This package is pinned, so winget will not update it",
	0x8A15006D: "The Windows install service is busy. Try again in a moment",
	0x8A150101: "The program is running. Close it and try again",
	0x8A150102: "Another installer is running. Wait for it to finish and try again",
	0x8A150103: "One of its files is in use. Close the program and try again",
	0x8A150104: "Something it depends on is missing",
	0x8A150105: "There is not enough free space on the drive",
	0x8A150106: "There is not enough memory",
	0x8A150107: "The installer needs an internet connection",
	0x8A150109: "Installed. Restart Windows to finish",
	0x8A15010A: "Windows has to restart before this can be installed",
	0x8A15010B: "Installed. Windows is restarting",
	0x8A15010C: "The installer was cancelled",
	0x8A15010D: "Another version is already installed",
	0x8A15010E: "A newer version is already installed",
	0x8A15010F: "This PC's administrator does not allow it",
	0x8A150111: "The program is in use. Close it and try again",
}

// Explain turns an exit code into a sentence, or "" when it is unknown.
func Explain(code uint32) string { return codes[code] }

// Fine reports codes that are not failures: nothing to do, or done apart from
// a restart.
func Fine(code uint32) bool {
	switch code {
	case 0, 0x8A15002B, 0x8A150061, 0x8A150109, 0x8A15010B, 0x8A15004F:
		return true
	}
	return false
}
