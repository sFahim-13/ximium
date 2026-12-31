package scan

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ximium/internal/catalog"
	"ximium/internal/sys"
	"ximium/internal/ver"
)

// scanRuntimes finds languages and tools that do not register themselves with
// Windows: version managers, unzipped copies, per-user toolchains.
func scanRuntimes(_ context.Context, s *sys.System) ([]Item, error) {
	if s.Unix() {
		return unixRuntimes(s), nil
	}
	var out []Item
	entries := uninstallEntries(s)
	registered := func(re func(string) bool, v string) bool {
		for _, e := range entries {
			if re(e.name) && (v == "" || strings.HasPrefix(e.version, v) || strings.HasPrefix(v, e.version) && e.version != "") {
				return true
			}
		}
		return false
	}
	add := func(id, name, version, source, brand, path string) *Item {
		out = append(out, Item{ID: id, Kind: catalog.Runtime, Name: name, Version: version, Source: source, Brand: brand, Path: path, When: modTime(path)})
		return &out[len(out)-1]
	}
	isNode := func(n string) bool { t := catalog.Prog(n); return t != nil && t.ID == "node" }

	// Node.js: every version a version manager keeps, plus the one on PATH.
	seen := map[string]bool{}
	node := func(exe, source, v string) {
		real := sys.Real(exe)
		if !sys.Exists(real) || seen[strings.ToLower(real)] {
			return
		}
		seen[strings.ToLower(real)] = true
		if v == "" {
			v = first(strings.TrimPrefix(FileVersion(real), "v"), reDigits.FindString(filepath.Base(filepath.Dir(real))))
		}
		if source == "standalone" && registered(isNode, v) {
			return
		}
		it := add("node:"+short(real), "Node.js", v, source, "", filepath.Dir(real))
		it.use(catalog.Get("node"))
		it.x("exe", real)
	}
	for _, h := range []string{s.Env("NVM_HOME"), filepath.Join(s.Roaming, "nvm"), filepath.Join(s.Local, "nvm")} {
		if h != "" {
			for _, p := range glob(h, "v*", "node.exe") {
				node(p, "nvm", strings.TrimPrefix(filepath.Base(filepath.Dir(p)), "v"))
			}
		}
	}
	for _, h := range []string{s.Env("FNM_DIR"), filepath.Join(s.Roaming, "fnm"), filepath.Join(s.Local, "fnm")} {
		if h != "" {
			for _, p := range glob(h, "node-versions", "v*", "installation", "node.exe") {
				node(p, "fnm", strings.TrimPrefix(filepath.Base(filepath.Dir(filepath.Dir(p))), "v"))
			}
		}
	}
	for _, p := range glob(s.Local, "Volta", "tools", "image", "node", "*", "node.exe") {
		node(p, "volta", filepath.Base(filepath.Dir(p)))
	}
	if p := s.Which("node"); p != "" && strings.EqualFold(filepath.Ext(p), ".exe") {
		node(p, "standalone", "")
	}

	out = append(out, rustup(s)...)

	// .NET SDKs share one folder.
	sdk := filepath.Join(s.ProgramFiles, "dotnet", "sdk")
	vs := subdirs(sdk)
	sort.Slice(vs, func(i, j int) bool { return ver.Compare(vs[i], vs[j]) > 0 })
	for _, v := range vs {
		if v == "" || v[0] < '0' || v[0] > '9' || registered(func(n string) bool { return strings.HasPrefix(n, "Microsoft .NET SDK") }, v) {
			continue
		}
		it := add("dotnet-sdk:"+v, ".NET SDK", v, "standalone", "dotnet", filepath.Join(sdk, v))
		it.Web = "https://dotnet.microsoft.com"
	}

	// JDKs that IDEs download.
	for _, p := range glob(s.Home, ".jdks", "*") {
		out = append(out, jdk(s, p, filepath.Base(p))...)
	}

	// Single programs on PATH that nothing else explains.
	owned := ownedDirs(s)
	for _, x := range singles {
		p := s.Which(x.cmd)
		if p == "" || !strings.EqualFold(filepath.Ext(p), ".exe") || s.Windows && sys.Under(p, s.SystemRoot) || sys.IsStoreStub(p) {
			continue
		}
		skip := registered(func(n string) bool {
			n = strings.ToLower(n)
			return n == x.reg || strings.HasPrefix(n, x.reg+" ")
		}, "")
		for _, d := range owned {
			skip = skip || sys.Under(p, d)
		}
		if real := sys.Real(p); sys.Exists(real) && !skip {
			// A copy bundled inside a registered program belongs to it.
			for _, e := range entries {
				skip = skip || e.location != "" && len(e.location) > 3 && sys.Under(real, e.location)
			}
			p = real
		}
		if skip {
			continue
		}
		it := add("path:"+x.cmd, x.name, FileVersion(p), "standalone", x.brand, p)
		it.Size, it.Web, it.Tags = fileSize(p), x.web, x.words
		if t := catalog.Get(x.cmd); t != nil && t.Kind == catalog.Runtime {
			it.use(t)
		}
		if x.cmd == "go" && it.Version == "" {
			v, _, _ := strings.Cut(string(readSmall(filepath.Join(filepath.Dir(filepath.Dir(p)), "VERSION"), 4096)), "\n")
			it.Version = strings.TrimPrefix(strings.TrimSpace(v), "go")
		}
		if x.cmd == "adb" { // its own number is that of the protocol
			headers2(filepath.Join(filepath.Dir(p), "source.properties"), func(k, v string) {
				if k == "Pkg.Revision" {
					it.Version = v
				}
			})
		}
		it.x("exe", p)
		if !PyLauncher(p) {
			it.x("probe", x.ask) // how to ask the program itself if the file does not say
		}
	}
	return out, nil
}

// singles are tools of one file that people keep on PATH: the command, its
// name, brand, page, words to find it by, how it registers with Windows, and
// how to ask for its version.
var singles = []struct{ cmd, name, brand, web, words, reg, ask string }{
	{"ffmpeg", "FFmpeg", "ffmpeg", "https://ffmpeg.org", "video audio", "ffmpeg", "-version"},
	{"git", "Git", "git", "https://git-scm.com", "version control", "git", "--version"},
	{"gh", "GitHub CLI", "github", "https://cli.github.com", "", "github cli", "--version"},
	{"uv", "uv", "uv", "https://docs.astral.sh/uv", "astral python", "uv", "--version"},
	{"bun", "Bun", "bun", "https://bun.sh", "javascript", "bun", "--version"},
	{"pnpm", "pnpm", "pnpm", "https://pnpm.io", "javascript package manager", "pnpm", "--version"},
	{"deno", "Deno", "deno", "https://deno.com", "javascript typescript", "deno", "--version"},
	{"go", "Go", "go", "https://go.dev", "golang", "go programming language", "version"},
	{"docker", "Docker CLI", "docker", "https://www.docker.com", "containers", "docker desktop", "--version"},
	{"java", "Java", "openjdk", "https://openjdk.org", "jre jdk", "java", "-version"},
	{"nvcc", "CUDA compiler", "nvidia", "https://developer.nvidia.com/cuda-toolkit", "cuda nvidia gpu", "nvidia cuda", ""},
	{"cmake", "CMake", "", "https://cmake.org", "build", "cmake", "--version"},
	{"adb", "Android platform tools", "android", "https://developer.android.com/tools/releases/platform-tools", "adb android", "android sdk platform-tools", "--version"},
}

// rustup lists Rust toolchains.
func rustup(s *sys.System) []Item {
	var out []Item
	root := filepath.Join(first(s.Env("RUSTUP_HOME"), filepath.Join(s.Home, ".rustup")), "toolchains")
	for _, t := range subdirs(root) {
		d := filepath.Join(root, t)
		name, v := "Rust "+t, ""
		switch channel, _, _ := strings.Cut(t, "-"); channel { // of stable-x86_64-pc-windows-msvc
		case "stable", "beta", "nightly":
			name, v = "Rust "+channel, rustVersion(d)
		default:
			if t[0] >= '0' && t[0] <= '9' {
				name, v = "Rust", channel
			}
		}
		out = append(out, Item{ID: "rust:" + t, Kind: catalog.Runtime, Name: name, Version: v, Source: "rustup", Brand: "rust", Path: d, When: modTime(d),
			Blurb: "Rust toolchain", Web: "https://www.rust-lang.org", Tags: "cargo rustc " + t})
	}
	return out
}

// jdk describes the Java in a folder, if there is one.
func jdk(s *sys.System, dir, name string) []Item {
	if !sys.Exists(filepath.Join(dir, "bin", s.Exe("java"))) {
		return nil
	}
	v := ""
	headers2(filepath.Join(dir, "release"), func(k, x string) {
		if k == "JAVA_VERSION" {
			v = strings.Trim(x, `"`)
		}
	})
	return []Item{{ID: "jdk:" + name, Kind: catalog.Runtime, Name: "Java (JDK)", Version: first(v, reDigits.FindString(name)), Source: "standalone", Brand: "openjdk", Path: dir, When: modTime(dir), Tags: name}}
}

// rustVersion reads what a channel such as "stable" stands for at the moment.
func rustVersion(toolchain string) string {
	f, err := os.Open(filepath.Join(toolchain, "lib", "rustlib", "multirust-channel-manifest.toml"))
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 16<<10), 1<<20)
	for in := false; sc.Scan(); {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			in = line == "[pkg.rustc]" || line == "[pkg.rust]"
		} else if k, v, ok := strings.Cut(line, "="); in && ok && strings.TrimSpace(k) == "version" {
			return reDigits.FindString(v) // "1.92.0 (ded5c06cf 2026-12-08)"
		}
	}
	return ""
}

// headers2 reads KEY=value files.
func headers2(path string, fn func(k, v string)) {
	for _, line := range strings.Split(string(readSmall(path, 1<<20)), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			fn(k, v)
		}
	}
}
