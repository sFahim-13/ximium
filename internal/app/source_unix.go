//go:build !windows

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"path"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"ximium/internal/catalog"
	"ximium/internal/ver"
)

// download is a file to fetch for a tool, and what it should add up to.
type download struct {
	url, sum, version string
	file              string            // its name, which says what kind of file it is
	app               bool              // an app of a Mac
	bins              map[string]string // commands inside an app: name -> path below the .app
}

// Where the lists of files come from. Tests put a server of their own here.
var (
	caskAPI   = "https://formulae.brew.sh/api/cask/"
	githubAPI = "https://api.github.com/repos/"
	githubWeb = "https://github.com/"
	nodeWeb   = "https://nodejs.org/dist/"
	codeAPI   = "https://update.code.visualstudio.com/api/update/"
	onlyFrom  = "https://" // what these lists may lead to
)

func getJSON(ctx context.Context, u string, into any) error {
	res, err := get(ctx, u, "")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(into)
}

// lookUp works out what to download for one way of installing.
func (a *App) lookUp(ctx context.Context, t *catalog.Tool, m catalog.Method) (download, error) {
	switch m.Via {
	case "cask":
		return a.fromCask(ctx, t, m.Pkg)
	case "github":
		return a.fromGitHub(ctx, t, m)
	case "vscode":
		return a.fromMicrosoft(ctx)
	}
	return download{}, errors.New("Ximium cannot install this")
}

// Releases of macOS as Homebrew calls them, newest first.
var macNames = []struct {
	major int
	name  string
}{{27, "golden_gate"}, {26, "tahoe"}, {15, "sequoia"}, {14, "sonoma"}, {13, "ventura"}, {12, "monterey"}, {11, "big_sur"}}

func macVersion() string {
	b, _ := exec.Command("/usr/bin/sw_vers", "-productVersion").Output()
	return strings.TrimSpace(string(b))
}

type caskFile struct {
	Version    string                       `json:"version"`
	URL        string                       `json:"url"`
	Sum        *string                      `json:"sha256"`
	Needs      json.RawMessage              `json:"depends_on"`
	Artifacts  []map[string]json.RawMessage `json:"artifacts"`
	Variations map[string]json.RawMessage   `json:"variations"`
}

// pick applies what Homebrew's list says about one system and processor.
func (c *caskFile) pick(os, arch, mac string) error {
	var keys []string
	if os == "linux" {
		keys = []string{map[string]string{"amd64": "x86_64_linux", "arm64": "arm64_linux"}[arch]}
	} else {
		prefix := ""
		if arch == "arm64" {
			prefix = "arm64_"
		}
		major := 0
		_, _ = fmt.Sscanf(mac, "%d", &major)
		for _, n := range macNames {
			if n.major <= major {
				keys = append(keys, prefix+n.name)
			}
			if arch == "arm64" && n.major == major {
				break // without an entry of its own the main one is right
			}
		}
	}
	for _, k := range keys {
		if v, ok := c.Variations[k]; ok {
			return json.Unmarshal(v, c)
		}
	}
	if os == "linux" {
		return errNoFile
	}
	return nil
}

var errNoFile = errors.New("there is no version for this kind of computer")

func (a *App) fromCask(ctx context.Context, t *catalog.Tool, token string) (download, error) {
	var c caskFile
	if err := getJSON(ctx, caskAPI+token+".json", &c); err != nil {
		return download{}, err
	}
	mac := ""
	if a.Sys.On("darwin") {
		mac = macVersion()
	}
	if err := c.pick(a.Sys.OS, runtime.GOARCH, mac); err != nil {
		return download{}, fmt.Errorf("%s: %w", t.Name, err)
	}
	var needs struct {
		Arch  []struct{ Type string } `json:"arch"`
		MacOS map[string][]string     `json:"macos"`
	}
	_ = json.Unmarshal(c.Needs, &needs)
	if len(needs.Arch) > 0 {
		have := map[string]string{"amd64": "intel", "arm64": "arm"}[runtime.GOARCH]
		if !slices.ContainsFunc(needs.Arch, func(x struct{ Type string }) bool { return x.Type == have }) {
			if have == "intel" {
				return download{}, fmt.Errorf("%s only runs on a Mac with an Apple chip", t.Name)
			}
			return download{}, fmt.Errorf("%s: %w", t.Name, errNoFile)
		}
	}
	if v := needs.MacOS[">="]; mac != "" && len(v) > 0 && ver.Compare(mac, v[0]) < 0 {
		return download{}, fmt.Errorf("%s needs macOS %s or newer, and this Mac has %s", t.Name, v[0], mac)
	}
	d := download{url: c.URL, file: path.Base(c.URL), bins: map[string]string{}}
	d.version, _, _ = strings.Cut(c.Version, ",")
	if c.Sum != nil && *c.Sum != "no_check" {
		d.sum = *c.Sum
	}
	if !strings.HasPrefix(c.URL, onlyFrom) {
		return d, errors.New("its address is not a safe one")
	}
	if l := strings.ToLower(d.file); a.Sys.On("linux") && (strings.HasSuffix(l, ".dmg") || strings.HasSuffix(l, ".pkg") || d.sum == "") {
		return d, fmt.Errorf("%s: %w", t.Name, errNoFile)
	}
	for _, x := range c.Artifacts {
		d.app = d.app || a.Sys.On("darwin") && x["app"] != nil
		var parts []json.RawMessage
		var from string
		var to struct{ Target string }
		if json.Unmarshal(x["binary"], &parts) != nil || len(parts) == 0 || json.Unmarshal(parts[0], &from) != nil {
			continue
		}
		if len(parts) > 1 {
			_ = json.Unmarshal(parts[1], &to)
		}
		// $APPDIR/Ollama.app/Contents/Resources/ollama
		if rest, ok := strings.CutPrefix(from, "$APPDIR/"); ok {
			if _, in, ok := strings.Cut(rest, ".app/"); ok {
				d.bins[path.Base(firstOf(to.Target, from))] = in
			}
		}
	}
	return d, nil
}

type githubRelease struct {
	Tag    string        `json:"tag_name"`
	Assets []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Digest string `json:"digest"`
}

// releaseOf looks up a release, the newest one without a tag. GitHub's service
// for programs answers 60 questions an hour for everyone behind one address,
// which may be a whole town. Its web page for people says the same.
func releaseOf(ctx context.Context, repo, tag string) (r githubRelease, err error) {
	at := "/releases/latest"
	if tag != "" {
		at = "/releases/tags/" + url.PathEscape(tag)
	}
	if err = getJSON(ctx, githubAPI+repo+at, &r); err == nil || ctx.Err() != nil {
		return r, err
	}
	if p, e := releasePage(ctx, repo, tag); e == nil {
		return p, nil
	}
	if strings.Contains(err.Error(), "403") || strings.Contains(err.Error(), "429") {
		err = errors.New("GitHub answers only a few questions an hour, and that number is used up. Try again in an hour")
	}
	return r, err
}

var (
	reAssetLink = regexp.MustCompile(`href="[^"]*/releases/download/[^"/]+/([^"/]+)"`)
	reDigest    = regexp.MustCompile(`sha256:[0-9a-f]{64}`)
)

func releasePage(ctx context.Context, repo, tag string) (githubRelease, error) {
	base := githubWeb + repo + "/releases/"
	if tag == "" { // the address of the newest one leads to the page of its tag
		res, err := get(ctx, base+"latest", "")
		if err != nil {
			return githubRelease{}, err
		}
		res.Body.Close()
		var ok bool
		if _, tag, ok = strings.Cut(res.Request.URL.Path, "/releases/tag/"); !ok {
			return githubRelease{}, errors.New("no release")
		}
	}
	res, err := get(ctx, base+"expanded_assets/"+url.PathEscape(tag), "")
	if err != nil {
		return githubRelease{}, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	r := githubRelease{Tag: tag}
	links := reAssetLink.FindAllSubmatchIndex(b, -1)
	for i, l := range links {
		end := len(b)
		if i+1 < len(links) {
			end = links[i+1][0]
		}
		name, _ := url.PathUnescape(string(b[l[2]:l[3]]))
		r.Assets = append(r.Assets, githubAsset{name, base + "download/" + url.PathEscape(tag) + "/" + url.PathEscape(name), string(reDigest.Find(b[l[1]:end]))})
	}
	if len(r.Assets) == 0 && err == nil {
		err = errors.New("the release has no files")
	}
	return r, err
}

func (a *App) fromGitHub(ctx context.Context, t *catalog.Tool, m catalog.Method) (download, error) {
	want := m.Files[a.Sys.OS+"/"+runtime.GOARCH]
	if want == "" {
		return download{}, fmt.Errorf("%s: %w", t.Name, errNoFile)
	}
	r, err := releaseOf(ctx, m.Pkg, "")
	if err != nil {
		return download{}, err
	}
	if len(r.Assets) == 1 && r.Assets[0].Name == "nightly-tag.txt" { // llama.cpp says which build a release is
		res, err := get(ctx, githubWeb+m.Pkg+"/releases/download/"+r.Tag+"/nightly-tag.txt", "")
		if err != nil {
			return download{}, err
		}
		b, _ := io.ReadAll(io.LimitReader(res.Body, 200))
		res.Body.Close()
		tag := strings.TrimSpace(string(b))
		if check(reVersionArg, tag) != nil {
			return download{}, errors.New("the release names no build")
		}
		if r, err = releaseOf(ctx, m.Pkg, tag); err != nil {
			return download{}, err
		}
	}
	d := download{version: strings.TrimLeft(r.Tag, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ-_/")}
	d.file = strings.NewReplacer("{v}", d.version, "{t}", r.Tag).Replace(want)
	d.app = strings.HasSuffix(d.file, ".dmg")
	for _, f := range r.Assets {
		if f.Name == d.file {
			d.url = f.URL
			d.sum, _ = strings.CutPrefix(f.Digest, "sha256:")
			return d, nil
		}
	}
	return d, fmt.Errorf("the newest %s has no file called %s", t.Name, d.file)
}

func (a *App) fromMicrosoft(ctx context.Context) (download, error) {
	var v struct {
		URL     string `json:"url"`
		Sum     string `json:"sha256hash"`
		Version string `json:"productVersion"`
	}
	kind := map[string]string{"amd64": "linux-x64", "arm64": "linux-arm64"}[runtime.GOARCH]
	if err := getJSON(ctx, codeAPI+kind+"/stable/latest", &v); err != nil {
		return download{}, err
	}
	if !strings.HasPrefix(v.URL, onlyFrom) {
		return download{}, errors.New("Microsoft's update service gave no address")
	}
	return download{url: v.URL, sum: v.Sum, version: v.Version, file: "code.tar.gz"}, nil
}

// fromNode finds the newest long-term release of Node.js that suits a tool.
func (a *App) fromNode(ctx context.Context, want string) (download, error) {
	var list []struct {
		Version string
		Files   []string
		LTS     any
	}
	if err := getJSON(ctx, nodeWeb+"index.json", &list); err != nil {
		return download{}, err
	}
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
	kind, file := "linux-"+arch, "linux-"+arch
	if a.Sys.On("darwin") {
		kind, file = "osx-"+arch+"-tar", "darwin-"+arch
	}
	best := ""
	for _, v := range list {
		n := strings.TrimPrefix(v.Version, "v")
		if lts, _ := v.LTS.(string); lts == "" || !slices.Contains(v.Files, kind) || want != "" && !ver.Satisfies(n, want) {
			continue
		}
		if best == "" || ver.Compare(n, best) > 0 {
			best = n
		}
	}
	if best == "" {
		return download{}, fmt.Errorf("no long-term release of Node.js fits %s", plainRange(want))
	}
	d := download{version: best, file: "node-v" + best + "-" + file + ".tar.gz"}
	d.url = nodeWeb + "v" + best + "/" + d.file
	res, err := get(ctx, nodeWeb+"v"+best+"/SHASUMS256.txt", "")
	if err != nil {
		return d, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) == 2 && f[1] == d.file {
			d.sum = f[0]
		}
	}
	return d, err
}

// big has no limit on the whole download, only on a silence (see fetch.File).
var big = &http.Client{}
