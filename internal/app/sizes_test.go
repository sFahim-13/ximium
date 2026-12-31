//go:build !windows

package app

import (
	"os"
	"path/filepath"
	"testing"

	"ximium/internal/scan"
	"ximium/internal/sys"
)

func TestVersionIn(t *testing.T) {
	for line, want := range map[string]string{
		"ffmpeg version 2026-08-09-git-6bbc22dc09-full_build-www.gyan.dev Copyright (c) 2000-2026 the FFmpeg developers": "2026-08-09",
		"ffmpeg version 8.0.1-essentials_build-www.gyan.dev Copyright (c) 2000-2025 the FFmpeg developers":               "8.0.1",
		"ffmpeg version N-121938-gd8f30cf2ed-20261229 Copyright (c) 2000-2026 the FFmpeg developers":                     "N-121938",
		"git version 2.51.0.windows.1":                         "2.51.0",
		"gh version 2.62.0 (2024-11-14)":                       "2.62.0",
		"uv 0.9.2 (abc123 2025-10-10)":                         "0.9.2",
		"1.3.9":                                                "1.3.9",
		"deno 2.5.4 (stable, release, x86_64-pc-windows-msvc)": "2.5.4",
		"go version go1.27.5 windows/amd64":                    "1.27.5",
		"Docker version 28.5.1, build e180ab8":                 "28.5.1",
		`openjdk version "21.0.4" 2024-07-16`:                  "21.0.4",
		`openjdk version "25" 2025-09-16`:                      "25",
		"cmake version 4.1.2":                                  "4.1.2",
		"codex-cli 0.53.0":                                     "0.53.0",
		"crush version v0.15.2":                                "0.15.2",
		"2.0.30 (Claude Code)":                                 "2.0.30",
		"some tool 1.4.0-beta.2":                               "1.4.0-beta.2",
		"usage: tool [options]":                                "",
		"The version of this tool cannot be told":              "",
	} {
		if got := versionIn(line); got != want {
			t.Errorf("%q: got %q, want %q", line, got, want)
		}
	}
}

func TestOwnFolder(t *testing.T) {
	s := sys.Fake("/pc")
	a := &App{Sys: s}
	for p, want := range map[string]bool{
		"/pc/Program Files/Tool": true, "/pc/Users/dev/AppData/Local/Programs/Tool": true, "/pc/Games/Big Game": true, "/pc/Users/dev/tools/x": true,
		"/pc/Program Files": false, "/pc/Users/dev": false, "/pc/Users": false, "/": false, "/pc/Windows/System32": false, "/pc/Users/dev/Downloads": false,
		"/pc/Users/dev/AppData/Local/Programs": false,
	} {
		if got := a.ownFolder(p); got != want {
			t.Errorf("%s: %v", p, got)
		}
	}
}

func TestCrowded(t *testing.T) {
	items := []scan.Item{{Source: "windows", Path: "/pf/Family"}, {Source: "windows", Path: "/pf/Family/One"}, {Source: "windows", Path: "/pf/Alone"}, {Source: "npm", Path: "/pf/Alone/x"}}
	if !crowded(items, 0) || crowded(items, 1) || crowded(items, 2) {
		t.Error(crowded(items, 0), crowded(items, 1), crowded(items, 2))
	}
}

// Versions learned by asking in the old way are asked for again, sizes stay.
func TestOldAnswers(t *testing.T) {
	s := sys.Fake(t.TempDir())
	if err := os.MkdirAll(s.DataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(s.DataDir, "sizes.json"), []byte(`{"path:ffmpeg":{"t":1,"v":"15.2.0"},"npm:x":{"t":2,"s":300},"path:go":{"t":3,"v":"1.27","a":2}}`), 0o644)
	a := &App{Sys: s}
	a.loadSizes()
	if _, ok := a.sizes["path:ffmpeg"]; ok || a.sizes["npm:x"].Size != 300 || a.sizes["path:go"].Version != "1.27" {
		t.Errorf("%+v", a.sizes)
	}
}
