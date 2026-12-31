//go:build !windows

package app

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"ximium/internal/catalog"
	"ximium/internal/fixture"
	"ximium/internal/scan"
	"ximium/internal/shell"
	"ximium/internal/sys"
)

var store = &fixture.Store{Casks: map[string]string{}, Repos: map[string]map[string][]byte{}, Tags: map[string]string{}, Files: map[string][]byte{}, Shy: map[string]bool{}}

// pack makes an archive of small files. Names with a star can be started.
func pack(name string, files map[string]string) []byte {
	var b bytes.Buffer
	if strings.HasSuffix(name, ".zip") {
		z := zip.NewWriter(&b)
		for n, text := range files {
			n, run := strings.CutPrefix(n, "*")
			h := &zip.FileHeader{Name: n, Method: zip.Deflate}
			h.SetMode(0o644)
			if run {
				h.SetMode(0o755)
			}
			w, _ := z.CreateHeader(h)
			_, _ = w.Write([]byte(text))
		}
		_ = z.Close()
		return b.Bytes()
	}
	g := gzip.NewWriter(&b)
	w := tar.NewWriter(g)
	for n, text := range files {
		n, run := strings.CutPrefix(n, "*")
		h := &tar.Header{Name: n, Mode: 0o644, Size: int64(len(text)), Typeflag: tar.TypeReg}
		if to, ok := strings.CutPrefix(text, "-> "); ok {
			h.Typeflag, h.Linkname, h.Size, text = tar.TypeSymlink, to, 0, ""
		} else if run {
			h.Mode = 0o755
		}
		_ = w.WriteHeader(h)
		_, _ = w.Write([]byte(text))
	}
	_ = w.Close()
	_ = g.Close()
	return b.Bytes()
}

func script(say string) string { return "#!/bin/sh\necho " + shell.Quote(say) + "\n" }

// openStore puts a release of a few tools on a server here.
func openStore() {
	release := func(id, tag string, files map[string]string) {
		m := catalog.Get(id).Ways("linux")[0]
		store.Tags[m.Pkg] = tag
		store.Repos[m.Pkg] = map[string][]byte{"checksums.txt": []byte("x")}
		for _, os := range []string{"linux", "darwin"} {
			n := strings.NewReplacer("{v}", strings.TrimLeft(tag, "bv"), "{t}", tag).Replace(catalog.Get(id).Ways(os)[0].Files[os+"/"+runtime.GOARCH])
			store.Repos[m.Pkg][n] = pack(n, files)
		}
	}
	release("uv", "0.12.4", map[string]string{"*uv-x86_64-unknown-linux-gnu/uv": script("uv 0.12.4"), "*uv-x86_64-unknown-linux-gnu/uvx": script("uvx 0.12.4")})
	release("gh", "v2.99.0", map[string]string{"*gh_2.99.0_linux_amd64/bin/gh": script("gh version 2.99.0"), "gh_2.99.0_linux_amd64/share/man/man1/gh.1": "x", "gh_2.99.0_linux_amd64/LICENSE": "MIT"})
	release("crush", "v0.99.1", map[string]string{"*crush_0.99.1/crush": script("crush version v0.99.1"), "crush_0.99.1/completions/crush.bash": "x"})
	release("bun", "bun-v1.5.0", map[string]string{"*bun-linux-x64/bun": script("1.5.0")})
	store.Shy["charmbracelet/crush"] = true // GitHub's service has had enough questions
	store.Tags["ggml-org/llama.cpp"] = "v0.0.9"

	codex := pack("x.tar.gz", map[string]string{"*bin/codex": script("codex-cli 0.99.0"), "bin/helper": "-> codex"})
	store.Files["files/codex.tar.gz"] = codex
	zed := pack("x.tar.gz", map[string]string{"*zed.app/bin/zed": script("Zed 1.9.0"), "*zed.app/libexec/zed-editor": script("no"),
		"zed.app/share/applications/dev.zed.Zed.desktop":     "[Desktop Entry]\nName=Zed\nComment=A high-performance, multiplayer code editor.\nExec=zed %U\nIcon=zed\nType=Application\n[Desktop Action NewWorkspace]\nExec=zed --new %U\n",
		"zed.app/share/icons/hicolor/512x512/apps/zed.png":   "png",
		"zed.app/share/icons/hicolor/1024x1024/apps/zed.png": "big png",
		"zed.app/share/applications/../../lib/libx.so.1":     "x",
		"zed.app/licenses.md":                                "x"})
	store.Files["files/zed.tar.gz"] = zed
	srv := httptest.NewServer(store)
	store.URL = srv.URL
	node := func(v string) string {
		dir := "node-v" + v + "-" + map[string]string{"linux": "linux", "darwin": "darwin"}[runtime.GOOS] + "-" + map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
		sums := ""
		for _, os := range []string{"linux", "darwin"} {
			n := strings.Replace(dir, "-"+runtime.GOOS+"-", "-"+os+"-", 1)
			b := pack(".tar.gz", map[string]string{"*" + n + "/bin/node": script("v" + v), n + "/bin/npm": "-> ../lib/node_modules/npm/bin/npm-cli.js", "*" + n + "/lib/node_modules/npm/bin/npm-cli.js": "//",
				n + "/lib/node_modules/npm/package.json": `{"name":"npm","version":"11.0.0"}`})
			store.Files["node/v"+v+"/"+n+".tar.gz"] = b
			sums += fixture.Sum(b) + "  " + n + ".tar.gz\n"
		}
		store.Files["node/v"+v+"/SHASUMS256.txt"] = []byte(sums)
		return `{"version":"v` + v + `","files":["linux-x64","linux-arm64","osx-arm64-tar","osx-x64-tar"],"lts":`
	}
	store.Files["node/index.json"] = []byte("[" + node("27.0.0") + "false}," + node("26.15.1") + `"Krypton"},` + node("22.23.0") + `"Jod"}]`)
	cask := func(token, version, file, artifacts string) {
		sum := fixture.Sum(store.Files["files/"+file])
		u := srv.URL + "/files/" + file
		store.Casks[token] = fmt.Sprintf(`{"token":%q,"version":%q,"url":%q,"sha256":%q,"depends_on":{"macos":{">=":["13"]}},"artifacts":[%s],
			"variations":{"x86_64_linux":{"url":%q,"sha256":%q},"arm64_linux":{"url":%q,"sha256":%q},"tahoe":{"url":%q,"sha256":%q}}}`, token, version, u, sum, artifacts, u, sum, u, sum, u, sum)
	}
	cask("codex", "0.99.0", "codex.tar.gz", `{"binary":["bin/codex"]}`)
	cask("zed", "1.9.0", "zed.tar.gz", `{"app":["Zed.app"]},{"binary":["$APPDIR/Zed.app/Contents/MacOS/cli",{"target":"zed"}]}`)
	onlyFrom = srv.URL
	isAdmin = func() bool { return false } // so that the made-up system is asked for the password
	caskAPI, githubAPI, githubWeb, nodeWeb = srv.URL+"/cask/", srv.URL+"/api/repos/", srv.URL+"/web/", srv.URL+"/node/"
}

func linuxRig(t *testing.T, env ...string) *rig { return rigOf(t, fixture.BuildLinux, env...) }
func macRig(t *testing.T, env ...string) *rig   { return rigOf(t, fixture.BuildMac, env...) }

func (r *rig) install(id string) {
	r.t.Helper()
	r.done(r.call("install", map[string]string{"tool": id}))
}

func (r *rig) tool(id, source string) (version, path string) {
	r.t.Helper()
	for _, it := range r.Eng.Items() {
		if it.Tool == id && it.Source == source {
			return it.Version, it.Path
		}
	}
	return "", ""
}

func TestUnixDownloads(t *testing.T) {
	r := linuxRig(t)
	for id, want := range map[string]string{"codex": "0.99.0", "gh": "2.99.0", "crush": "0.99.1", "bun": "1.5.0"} {
		r.install(id)
		v, dir := r.tool(id, "ximium")
		if v != want {
			t.Errorf("%s is %q, want %s", id, v, want)
		}
		cmd := strings.Fields(catalog.Get(id).Cmd)[0]
		at := filepath.Join(r.Sys.Bin(), cmd)
		if to, err := filepath.EvalSymlinks(at); err != nil || !sys.Under(to, dir) {
			t.Errorf("%s leads to %q (%v), want something in %s", at, to, err, dir)
		}
	}
	if left, _ := os.ReadDir(r.file("downloads")); len(left) > 0 {
		t.Errorf("%d downloads were left behind", len(left))
	}

	// a program with a window gets its place in the menu
	r.install("zed")
	_, dir := r.tool("zed", "ximium")
	b, err := os.ReadFile(filepath.Join(r.Sys.Local, "applications", "ximium-zed.desktop"))
	if err != nil || !strings.Contains(string(b), "Name=Zed\n") || !strings.Contains(string(b), "Exec="+dir+"/bin/zed %U") {
		t.Errorf("menu entry: %v\n%s", err, b)
	}
	for _, it := range r.Eng.Items() {
		if it.Tool == "zed" && it.Source != "ximium" {
			t.Errorf("zed is listed again as %s", it.ID)
		}
	}

	// an update takes the place of the old copy, and removing it leaves nothing
	r.done(r.call("act", map[string]string{"id": r.byName("Codex", "ximium").ID, "action": "update"}))
	for _, id := range []string{"codex", "zed"} {
		it := r.byName(catalog.Get(id).Name, "ximium")
		r.done(r.call("act", map[string]string{"id": it.ID, "action": "uninstall"}))
		if sys.Exists(it.Path) {
			t.Errorf("%s is still there", it.Path)
		}
	}
	for _, p := range []string{filepath.Join(r.Sys.Bin(), "codex"), filepath.Join(r.Sys.Bin(), "zed"), filepath.Join(r.Sys.Local, "applications", "ximium-zed.desktop")} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%s was left behind", p)
		}
	}
}

func TestUnixNode(t *testing.T) {
	// where nvm chose a Node.js, it stays
	r := linuxRig(t)
	r.install("opencode")
	if it := r.byName("OpenCode", "npm"); !strings.Contains(it.Path, ".nvm/versions/node/v24.18.0/lib/node_modules") {
		t.Errorf("opencode went to %s", it.Path)
	}
	// without one it comes along, and tools go into the home folder
	_ = os.RemoveAll(filepath.Join(r.Sys.Home, ".nvm"))
	r.Eng.Scan(r.ctx)
	r.call("plan", map[string]string{"tool": "opencode"})
	v := r.done(r.call("install", map[string]string{"tool": "node"}))
	if ver, _ := r.tool("node", "ximium"); ver != "26.15.1" {
		t.Errorf("Node.js is %q\n%s", ver, r.log(v.ID))
	}
	b, _ := os.ReadFile(filepath.Join(r.Sys.Opt(), "node", "lib", "node_modules", "npm", "npmrc"))
	if string(b) != "prefix="+filepath.Join(r.Sys.Home, ".local")+"\n" {
		t.Errorf("npmrc: %s", b)
	}
	r.done(r.call("act", map[string]string{"id": r.byName("Node.js", "ximium").ID, "action": "uninstall"}))
	if _, err := os.Lstat(filepath.Join(r.Sys.Bin(), "node")); err == nil {
		t.Error("the command node was left behind")
	}
}

func TestUnixPackages(t *testing.T) {
	r := linuxRig(t)
	r.done(r.call("install.package", map[string]string{"via": "system", "name": "tree"}))
	if v := r.item("apt:tree").Version; v != "99.1.0" {
		t.Errorf("tree is %s", v)
	}
	if b, _ := os.ReadFile(filepath.Join(r.root, "asked.txt")); !strings.Contains(string(b), "/usr/bin/apt-get -y") || !strings.HasSuffix(string(b), "install tree") {
		t.Errorf("asked for the password with %q", b)
	}
	bad := r.finish(r.call("install.package", map[string]string{"via": "system", "name": "missing-one"}))
	if bad.State != "failed" || !strings.Contains(bad.Err, "Unable to locate package") {
		t.Errorf("a package that is not there: %s %s", bad.State, bad.Err)
	}
	r.done(r.call("act", map[string]string{"id": "apt:jq", "action": "update"}))
	if v := r.item("apt:jq").Version; v != "99.1.0" {
		t.Errorf("jq is %s", v)
	}
	many := r.done(r.call("update.system", map[string][]string{"ids": {"apt:tmux", "apt:ripgrep"}}))
	if a, b := r.item("apt:tmux").Version, r.item("apt:ripgrep").Version; a != "99.1.0" || b != "99.1.0" || many.Title != "2 Ubuntu packages" {
		t.Errorf("%s: %s and %s", many.Title, a, b)
	}
	if b, _ := os.ReadFile(filepath.Join(r.root, "asked.txt")); !strings.HasSuffix(string(b), "--only-upgrade install tmux ripgrep") {
		t.Errorf("asked for the password with %q", b)
	}
	r.fails("update.system", map[string][]string{"ids": {"npm:n8n"}}, "")
	// what else would go has to be shown first
	no := r.finish(r.call("act", map[string]string{"id": "apt:docker.io", "action": "uninstall"}))
	if no.State != "failed" || !strings.Contains(no.Err, "would also remove containerd") {
		t.Errorf("docker went without a word: %s %s", no.State, no.Err)
	}
	g := r.call("goes", map[string]string{"id": "apt:docker.io"}).(Goes)
	if !slices.Equal(g.Also, []string{"containerd"}) || g.Stop != "" {
		t.Errorf("goes: %+v", g)
	}
	r.done(r.call("act", map[string]string{"id": "apt:docker.io", "action": "uninstall"}))
	if _, ok := r.Eng.Find("apt:containerd"); ok {
		t.Error("containerd is still there")
	}
	r.fails("act", map[string]string{"id": "apt:bash", "action": "uninstall"}, "")

	r.done(r.call("install.package", map[string]string{"via": "flatpak", "name": "org.example.Notes"}))
	if v := r.item("flatpak:org.example.Notes").Version; v != "99.1.0" {
		t.Errorf("Notes is %s", v)
	}
	r.done(r.call("act", map[string]string{"id": "flatpak:org.example.Notes", "action": "uninstall"}))

	for via, want := range map[string]string{"system": "htop", "flatpak": "io.github.example.Finder"} {
		hits := r.call("search", map[string]string{"via": via, "q": "htop"}).([]Hit)
		if len(hits) == 0 || hits[0].Name != want || hits[0].Version == "" || hits[0].Blurb == "" {
			t.Errorf("%s found %+v", via, hits)
		}
	}
	up := r.systemUpdates(r.ctx, r.Eng.Items())
	if up["apt:ffmpeg"].Latest != "7.1.2" || up["flatpak:com.jeffser.Alpaca"].Latest != "8.5.0" || up["apt:libavcodec61"].Latest != "" {
		t.Errorf("updates: %+v", up)
	}
}

func TestUnixRefused(t *testing.T) {
	r := linuxRig(t, "XIMIUM_FAKE_REFUSE=1")
	no := r.finish(r.call("install.package", map[string]string{"via": "system", "name": "tree"}))
	if no.State != "failed" || !strings.EqualFold(no.Err, shell.ErrDeclined.Error()) {
		t.Errorf("a refused password: %s %s", no.State, no.Err)
	}
}

func TestUnixTools(t *testing.T) {
	r := linuxRig(t)
	r.install("crewai")
	r.byName("CrewAI", "uv")
	r.done(r.call("act", map[string]string{"id": r.byName("Aider", "uv").ID, "action": "update"}))
	if v := r.byName("Aider", "uv").Version; v != "99.0.0" {
		t.Errorf("aider is %s", v)
	}
	r.done(r.call("act", map[string]string{"id": r.byName("Aider", "uv").ID, "action": "uninstall"}))
	r.done(r.call("act", map[string]string{"id": r.byName("Whisper", "pip").ID, "action": "update"}))
	r.done(r.call("act", map[string]string{"id": r.byName("Whisper", "pip").ID, "action": "uninstall"}))
	r.done(r.call("act", map[string]string{"id": r.byName("Gemini CLI", "npm").ID, "action": "update"}))
	r.done(r.call("act", map[string]string{"id": r.byName("Gemini CLI", "npm").ID, "action": "uninstall"}))
}

// Fedora splits Git into packages that need each other.
func TestPartsGoTogether(t *testing.T) {
	r := linuxRig(t)
	r.write(filepath.Join(r.root, "usr", "bin", "rpm"), `#!/bin/sh
shift 2
case "$*" in
git) echo '	git = 2.98.0-1.fc45 is needed by (installed) perl-Git-2.98.0-1.fc45.noarch';;
perl-Git) echo '	perl(Git) is needed by (installed) git-2.98.0-1.fc45.x86_64';;
nodejs) echo '	nodejs is needed by (installed) nodejs-npm-1:11.6.0-1.fc45.x86_64'
	echo '	nodejs is needed by (installed) yarnpkg-1.22.22-5.fc45.noarch';;
nodejs-npm) echo '	npm is needed by (installed) nodejs-24.18.0-1.fc45.x86_64';;
esac >&2
exit 1
`)
	if err := os.Chmod(filepath.Join(r.root, "usr", "bin", "rpm"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.waitFor("rpm to be found", func() bool { return r.Sys.Which("rpm") != "" })
	for pkg, want := range map[string][2]string{"git": {"perl-Git", ""}, "nodejs": {"", "nodejs-npm yarnpkg"}, "jq": {"", ""}} {
		also, needs, err := r.alsoGone(r.ctx, &scan.Item{Source: "rpm", X: map[string]string{"pkg": pkg}})
		if got := [2]string{strings.Join(also, " "), strings.Join(needs, " ")}; got != want || err != nil {
			t.Errorf("%s: %q %v, want %q", pkg, got, err, want)
		}
	}
}

func TestUnixServices(t *testing.T) {
	r := linuxRig(t)
	alone(t)
	id := r.byName("n8n", "npm").ID
	r.call("act", map[string]string{"id": id, "action": "start"})
	r.waitFor("n8n to run", func() bool { return r.running(id) })
	r.call("act", map[string]string{"id": id, "action": "stop"})
	r.waitFor("n8n to end", func() bool { return !r.running(id) })

	// one that belongs to the system is started through it
	redis := r.byName("Redis", "apt").ID
	r.call("act", map[string]string{"id": redis, "action": "start"})
	r.waitFor("Redis to run", func() bool { return r.running(redis) })
	if b, _ := os.ReadFile(filepath.Join(r.root, "run", "redis-server.service.pid")); len(b) == 0 {
		t.Error("Redis was not started as a service of the system")
	}
	r.call("act", map[string]string{"id": redis, "action": "stop"})
	r.waitFor("Redis to end", func() bool { return !r.running(redis) })
}

func TestMac(t *testing.T) {
	r := macRig(t)
	alone(t)
	r.done(r.call("act", map[string]string{"id": "brew:jq", "action": "update"}))
	if v := r.item("brew:jq").Version; v != "99.1.0" {
		t.Errorf("jq is %s", v)
	}
	r.done(r.call("install.package", map[string]string{"via": "brew", "name": "tree"}))
	r.done(r.call("act", map[string]string{"id": "brew:tree", "action": "uninstall"}))
	bad := r.finish(r.call("install.package", map[string]string{"via": "brew", "name": "missing-one"}))
	if bad.State != "failed" || !strings.Contains(bad.Err, "No available formula") {
		t.Errorf("a formula that is not there: %s %s", bad.State, bad.Err)
	}
	r.install("gh")
	r.install("opencode") // with the npm of Homebrew's Node.js
	if it := r.byName("OpenCode", "npm"); !strings.Contains(it.Path, "/opt/homebrew/lib/node_modules/") {
		t.Errorf("opencode went to %s", it.Path)
	}
	hits := r.call("search", map[string]string{"via": "brew", "q": "htop"}).([]Hit)
	if len(hits) != 2 || hits[0].Name != "htop" || hits[0].Version != "1.4.0" {
		t.Errorf("found %+v", hits)
	}
	up := r.systemUpdates(r.ctx, r.Eng.Items())
	if up["brew:jq"].Latest != "1.8.2" || up["app:org.mozilla.firefox"].Latest != "149.0.1" || up["brew:openssl@3"].Latest != "" {
		b, _ := json.Marshal(up)
		t.Errorf("updates: %s", b)
	}
	id := r.byName("Redis", "brew").ID
	r.call("act", map[string]string{"id": id, "action": "start"})
	r.waitFor("Redis to run", func() bool { return r.running(id) })
	r.call("act", map[string]string{"id": id, "action": "stop"})
	r.waitFor("Redis to end", func() bool { return !r.running(id) })
}
