package shell

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// iconRoots are the places with icon themes, the person's own first.
func iconRoots() []string {
	home, _ := os.UserHomeDir()
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	dirs := os.Getenv("XDG_DATA_DIRS")
	if dirs == "" {
		dirs = "/usr/local/share:/usr/share"
	}
	all := append([]string{data}, filepath.SplitList(dirs)...)
	all = append(all, filepath.Join(data, "flatpak/exports/share"), "/var/lib/flatpak/exports/share", "/var/lib/snapd/desktop")
	var out []string
	for _, d := range all {
		d = filepath.Join(d, "icons")
		if isDir(d) {
			out = append(out, d)
		}
	}
	return append(out, filepath.Join(home, ".icons"))
}

// Themes that are looked at when the usual one has no picture.
var themes = sync.OnceValue(func() []string {
	list := []string{"hicolor"}
	for _, r := range iconRoots() {
		ents, _ := os.ReadDir(r)
		for _, e := range ents {
			switch e.Name() {
			case "Adwaita", "Yaru", "breeze", "Papirus", "elementary", "Mint-Y", "gnome", "Cosmic":
				list = append(list, e.Name())
			}
		}
	}
	return list
})

// findIcon looks a name up in the icon themes. size is what is wanted, and
// anything larger is better than anything smaller.
func findIcon(name string, size int, roots, themes []string) string {
	name = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(name, ".png"), ".svg"), ".xpm")
	best, bestAt := "", 1<<30
	for _, th := range themes {
		for _, r := range roots {
			dir := filepath.Join(r, th)
			for _, pat := range []string{"*/apps/", "apps/*/", "*/legacy/"} { // most have the size first, some last
				hits, _ := filepath.Glob(filepath.Join(dir, pat+globEscape(name)+".[ps][nv]g"))
				for _, h := range hits {
					d := rank(strings.Split(strings.TrimPrefix(h, dir+"/"), "/"), size)
					if d < bestAt {
						best, bestAt = h, d
					}
				}
			}
		}
		if best != "" {
			return best
		}
	}
	for _, r := range append([]string{"/usr/share/icons", "/usr/share/pixmaps"}, roots...) {
		for _, e := range []string{".svg", ".png"} {
			if p := filepath.Join(r, name+e); isFile(p) {
				return p
			}
		}
	}
	return ""
}

func globEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(s)
}

func rank(parts []string, size int) int {
	for _, p := range parts {
		if p == "scalable" {
			return 1
		}
		if p == "symbolic" {
			return 1 << 20
		}
		n, _, _ := strings.Cut(p, "x")
		n, twice, _ := strings.Cut(n, "@")
		if px, err := strconv.Atoi(n); err == nil {
			if twice != "" {
				px *= 2
			}
			if px >= size {
				return 2 + px - size
			}
			return 2000 + size - px
		}
	}
	return 5000
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// Icon returns the picture of a program: a file, or a name in the icon themes.
func Icon(ref string, _, size int) ([]byte, error) {
	if ref == "" {
		return nil, errors.New("no icon")
	}
	p := ref
	if !filepath.IsAbs(p) {
		p = findIcon(ref, size, iconRoots(), themes())
	}
	if e := strings.ToLower(filepath.Ext(p)); p == "" || e != ".png" && e != ".svg" && e != ".jpg" && e != ".webp" {
		return nil, errors.New("no icon")
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 2<<20))
}
