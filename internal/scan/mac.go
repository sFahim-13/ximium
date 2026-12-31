package scan

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"

	"ximium/internal/catalog"
	"ximium/internal/sys"
)

// appDirs are the folders people keep apps in.
func appDirs(s *sys.System) []string {
	return []string{s.At("/Applications"), filepath.Join(s.Home, "Applications")}
}

// macApps lists the apps in these folders and one level further down, where
// suites have folders of their own.
func macApps(s *sys.System) []string {
	var out []string
	for _, d := range appDirs(s) {
		for _, n := range subdirs(d) {
			p := filepath.Join(d, n)
			if strings.HasSuffix(n, ".app") {
				out = append(out, p)
				continue
			}
			for _, m := range subdirs(p) {
				if strings.HasSuffix(m, ".app") {
					out = append(out, filepath.Join(p, m))
				}
			}
		}
	}
	return out
}

func infoPlist(app string) map[string]string {
	return plist(readSmall(filepath.Join(app, "Contents", "Info.plist"), 4<<20))
}

var (
	reCopyright = regexp.MustCompile(`(?i)(copyright|\(c\)|©|all rights reserved\.?|\b(19|20)\d\d\b(\s*[-–—,]\s*(\d{2,4}|present))?)`)
	reUninstall = regexp.MustCompile(`(?i)\buninstall`)
)

// maker reads the company out of a line such as "Copyright © 2026 Element Labs
// Inc. All rights reserved."
func maker(line string) string {
	line, _, _ = strings.Cut(line, "\n")
	line = reCopyright.ReplaceAllString(line, " ")
	line = strings.Trim(strings.Join(strings.Fields(line), " "), " .,-–—;")
	line = strings.TrimSpace(strings.TrimPrefix(line, "by "))
	if len(line) > 60 || len(line) < 2 {
		return ""
	}
	return line
}

// scanMacApps lists the apps on a Mac.
func scanMacApps(_ context.Context, s *sys.System) ([]Item, error) {
	from := map[string]string{} // app -> the cask it came with
	for token, apps := range caskApps(s) {
		for _, a := range apps {
			from[strings.ToLower(a)] = token
		}
	}
	items := gather(macApps(s), func(app string) []Item {
		k := infoPlist(app)
		id := k["CFBundleIdentifier"]
		name := strings.TrimSuffix(filepath.Base(app), ".app")
		if id == "com.ximworks.ximium" || k["CFBundleExecutable"] == "" && id == "" {
			return nil
		}
		if strings.HasPrefix(id, "com.apple.") && (id == "com.apple.Safari" || strings.HasPrefix(app, s.At("/Applications/Utilities")+"/")) {
			return nil // parts of macOS
		}
		it := Item{ID: "app:" + first(id, name), Kind: catalog.Program, Name: name, Version: first(k["CFBundleShortVersionString"], k["CFBundleVersion"]), Source: "app",
			Publisher: maker(first(k["NSHumanReadableCopyright"], k["CFBundleGetInfoString"])), Path: app, When: modTime(app), Icon: true, Tags: strings.TrimSpace(id + " " + k["CFBundleName"])}
		if strings.HasPrefix(id, "com.apple.") {
			it.Publisher = "Apple"
		}
		if n := k["CFBundleName"]; n != "" && n != name {
			it.Tags += " " + n
		}
		if sys.Exists(filepath.Join(app, "Contents", "_MASReceipt", "receipt")) {
			it.Source = "appstore"
		}
		if token := from[strings.ToLower(app)]; token != "" {
			it.Source = "cask"
			it.x("pkg", token)
			it.Tags += " " + token
		}
		it.x("icon", app)
		it.x("app", app)
		it.x("bundle", id)
		if e := k["CFBundleExecutable"]; e != "" {
			it.x("exe", filepath.Join(app, "Contents", "MacOS", e))
		}
		if t := first2(catalog.Named(it.X["pkg"]), catalog.Prog(name)); t != nil {
			it.use(t)
			it.Name = t.Name
			if p := filepath.Join(app, "Contents", "Resources", "ollama"); t.ID == "ollama" && sys.Exists(p) {
				it.x("exe", p) // the server; the app itself is only its icon in the menu bar
			}
			if name != t.Name {
				it.Tags += " " + name
			}
		}
		if reUninstall.MatchString(name) {
			it.Dep = true
		}
		return []Item{it}
	})
	// Two copies of one app, in both folders, are two rows.
	seen := map[string]bool{}
	for i := range items {
		if seen[items[i].ID] {
			items[i].ID += ":" + short(items[i].Path)
		}
		seen[items[i].ID] = true
	}
	return items, nil
}

func first2(a, b *catalog.Tool) *catalog.Tool {
	if a != nil {
		return a
	}
	return b
}
