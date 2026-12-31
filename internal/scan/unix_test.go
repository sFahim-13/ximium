//go:build !windows

package scan_test

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"ximium/internal/catalog"
	"ximium/internal/fixture"
	"ximium/internal/scan"
	"ximium/internal/sys"
)

var update = flag.Bool("update", false, "write testdata anew")

// The lists in testdata are what Ximium shows for a made-up Ubuntu and a
// made-up Mac.
func TestUnixComputers(t *testing.T) {
	for kind, build := range map[string]func(string) error{"linux": fixture.BuildLinux, "darwin": fixture.BuildMac} {
		t.Run(kind, func(t *testing.T) {
			root := sys.Real(t.TempDir())
			if err := build(root); err != nil {
				t.Fatal(err)
			}
			s := fixture.System(root)
			e := scan.New(s)
			e.Scan(context.Background())
			e.Scan(context.Background(), "files")
			var out []string
			seen := map[string]bool{}
			for _, it := range e.Items() {
				if seen[it.ID] {
					t.Errorf("%s is there twice", it.ID)
				}
				seen[it.ID] = true
				l := fmt.Sprintf("%-9s %-10s %-30s %-14s", it.Kind, it.Source, it.Name, it.Version)
				if it.Dep {
					l += " dep"
				}
				if it.Tool != "" {
					l += " =" + it.Tool
				}
				l += " " + strings.Join(it.Can, ",")
				for _, k := range []string{"exe", "unit", "pkg", "scope"} {
					if v := it.X[k]; v != "" && it.Kind != catalog.Model {
						l += " " + k + ":" + strings.ReplaceAll(v, root, "")
					}
				}
				out = append(out, l)
			}
			for _, r := range e.Results() {
				if r.Err != "" {
					t.Errorf("%s: %s", r.ID, r.Err)
				}
			}
			sort.Strings(out)
			got := strings.Join(out, "\n") + "\n"
			file := filepath.Join("testdata", kind+".txt")
			if *update {
				_ = os.MkdirAll("testdata", 0o755)
				if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, _ := os.ReadFile(file)
			if got != string(want) {
				a, b := strings.Split(string(want), "\n"), map[string]bool{}
				for _, l := range out {
					b[l] = true
				}
				for _, l := range a {
					if l != "" && !b[l] {
						t.Errorf("missing: %s", l)
					}
					delete(b, l)
				}
				for l := range b {
					t.Errorf("new:     %s", l)
				}
			}
		})
	}
}
