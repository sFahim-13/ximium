package scan

import (
	"context"
	"encoding/xml"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"ximium/internal/catalog"
	"ximium/internal/sys"
)

const uninstallKey = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`

// regEntry is one program from Apps & features.
type regEntry struct {
	hive, key                string
	view                     int
	name, version, publisher string
	full                     string // the name exactly as registered
	location, icon, web      string
	uninstall, quiet         string
	size, when               int64
	msi                      bool
	langs                    []string // Office: one entry for all its languages
}

var rePyBundle = regexp.MustCompile(`^Python (\d+\.\d+\.\d+)\S* \((\d+)-bit\)$`)

// shared keeps an answer for a second: several sources need the same one
// during a scan.
type shared[T any] struct {
	mu  sync.Mutex
	sys *sys.System
	at  time.Time
	v   T
}

func (c *shared[T]) get(s *sys.System, read func(*sys.System) T) T {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sys != s || time.Since(c.at) > time.Second {
		c.v, c.sys = read(s), s
		c.at = time.Now()
	}
	return c.v
}

func (c *shared[T]) forget() {
	c.mu.Lock()
	c.at = time.Time{}
	c.mu.Unlock()
}

var (
	lastEntries shared[[]regEntry]
	lastPythons shared[[]pyEnv]
)

// uninstallEntries reads what Settings > Installed apps shows, minus Store
// apps.
func uninstallEntries(s *sys.System) []regEntry { return lastEntries.get(s, readUninstall) }

// forgetEntries makes the next scan look afresh.
func forgetEntries() {
	lastEntries.forget()
	lastPythons.forget()
}

func readUninstall(s *sys.System) []regEntry {
	type loc struct {
		hive string
		view int
		key  string
	}
	var locs []loc
	for _, r := range []loc{{"HKLM", sys.View64, ""}, {"HKLM", sys.View32, ""}, {"HKCU", sys.View64, ""}} {
		for _, k := range s.Reg.Keys(r.hive, uninstallKey, r.view) {
			locs = append(locs, loc{r.hive, r.view, k})
		}
	}
	found := make([]*regEntry, len(locs))
	each(len(locs), func(i int) {
		l := locs[i]
		v := s.Reg.Values(l.hive, uninstallKey+`\`+l.key, l.view)
		name := sys.Str(v, "DisplayName")
		un := sys.Str(v, "UninstallString")
		msi := sys.Num(v, "WindowsInstaller") == 1
		if name == "" || un == "" && !msi || sys.Num(v, "SystemComponent") == 1 || sys.Str(v, "ParentKeyName") != "" || strings.HasSuffix(strings.ToLower(l.key), ".sdb") {
			return
		}
		switch sys.Str(v, "ReleaseType") {
		case "Security Update", "Update Rollup", "Hotfix", "Update":
			return
		}
		e := &regEntry{
			hive: l.hive, view: l.view, key: l.key, name: name, full: name, msi: msi, uninstall: un,
			version: sys.Str(v, "DisplayVersion"), publisher: sys.Str(v, "Publisher"),
			location: strings.Trim(sys.Str(v, "InstallLocation"), `"`), icon: sys.Str(v, "DisplayIcon"),
			quiet: sys.Str(v, "QuietUninstallString"), size: int64(sys.Num(v, "EstimatedSize")) << 10,
		}
		if w := webURL(sys.Str(v, "URLInfoAbout")); w != "" {
			e.web = w
		}
		if d := sys.Str(v, "InstallDate"); len(d) == 8 {
			if t, err := time.ParseInLocation("20060102", d, time.Local); err == nil {
				e.when = t.Unix()
			}
		}
		found[i] = e
	})
	seen := map[string]bool{}
	var out []regEntry
	for _, e := range found {
		if e == nil {
			continue
		}
		k := strings.ToLower(e.name + "\x00" + e.version)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, *e)
	}
	return joinOffice(out, uiLanguage())
}

// Office registers once per language, a dozen rows on some laptops.
var reOffice = regexp.MustCompile(`(?i)^(\w+) - ([a-z]{2,3}(?:-[a-z0-9]{2,8})+)$`)

// joinOffice leaves one entry per Office product: the one in the language of
// Windows, or in English, or the first.
func joinOffice(in []regEntry, want string) []regEntry {
	at := map[string]int{}
	var out []regEntry
	for _, e := range in {
		m := reOffice.FindStringSubmatch(e.key)
		if m == nil || !strings.Contains(strings.ToLower(e.uninstall), "officeclicktorun") {
			out = append(out, e)
			continue
		}
		lang := strings.ToLower(m[2])
		i, ok := at[m[1]]
		if !ok {
			e.langs = []string{lang}
			at[m[1]] = len(out)
			out = append(out, e)
			continue
		}
		rank := func(l string) int {
			switch l {
			case strings.ToLower(want):
				return 2
			case "en-us":
				return 1
			}
			return 0
		}
		all := append(out[i].langs, lang)
		best := 0
		for _, l := range out[i].langs {
			best = max(best, rank(l))
		}
		if rank(lang) > best {
			out[i] = e
		}
		out[i].langs = all
	}
	for i := range out {
		if len(out[i].langs) > 0 {
			sort.Strings(out[i].langs)
			for _, l := range out[i].langs {
				if n := len(out[i].name) - len(l); n > 3 && strings.EqualFold(out[i].name[n:], l) {
					out[i].name = strings.TrimRight(out[i].name[:n], " -")
				}
			}
		}
	}
	return out
}

// Things people think of as plumbing rather than programs.
var runtimeRules = []struct {
	re    *regexp.Regexp
	brand string
}{
	{regexp.MustCompile(`(?i)^NVIDIA CUDA`), "nvidia"},
	{regexp.MustCompile(`(?i)^Microsoft Visual C\+\+ .*Redistributable`), "cplusplus"},
	{regexp.MustCompile(`(?i)^Microsoft (Windows Desktop Runtime|\.NET|ASP\.NET Core)`), "dotnet"},
	{regexp.MustCompile(`(?i)^(Eclipse Temurin|OpenJDK|Java\b|Java\(TM\)|Amazon Corretto|Microsoft Build of OpenJDK|Azul Zulu)`), "openjdk"},
	{regexp.MustCompile(`(?i)^Go Programming Language`), "go"},
	{regexp.MustCompile(`(?i)^(Anaconda3|Miniconda3|Miniforge3)\b`), "anaconda"},
	{regexp.MustCompile(`(?i)^PowerShell 7`), ""},
	{regexp.MustCompile(`(?i)^Windows Subsystem for Linux`), "linux"},
	{regexp.MustCompile(`(?i)^CMake\b`), ""},
	{regexp.MustCompile(`(?i)^(Rust |rustup)`), "rust"},
	{regexp.MustCompile(`(?i)^Podman\b`), "podman"},
}

// exeFromIcon returns the program an icon setting points at.
func exeFromIcon(icon string) string {
	icon = strings.Trim(icon, `" `)
	if i := strings.LastIndexByte(icon, ','); i > 0 && len(icon)-i <= 6 {
		icon = strings.Trim(icon[:i], `" `)
	}
	return icon
}

var reNameVersion = regexp.MustCompile(`(?i)[ ,-]*(\bversion )?\bv?(\d+(?:\.\d+)+[\w+.-]*)`)

// tidyName leaves out what the version column says already, and spaces that
// somebody typed twice.
func tidyName(name, version string) string {
	name = strings.Join(strings.Fields(name), " ")
	if version == "" {
		return name
	}
	out := reNameVersion.ReplaceAllStringFunc(name, func(m string) string {
		v := strings.ReplaceAll(reNameVersion.FindStringSubmatch(m)[2], "+", ".")
		if v == version || strings.HasPrefix(version, v+".") || strings.HasPrefix(v, version) {
			return ""
		}
		return m
	})
	if out = strings.Trim(out, " ,-"); len(out) > 2 {
		return out
	}
	return name
}

var reArch = regexp.MustCompile(`(?i)\s*\([^()]*\b(x64|x86|amd64|arm64|64-bit|32-bit|64 bit|user)\b[^()]*\)$|\s+(x64|64-bit)$`)

var reAnyArch = regexp.MustCompile(`(?i)\s*(\([^()]*\b(x64|x86|amd64|arm64|64-bit|32-bit|64 bit|32 bit)\b[^()]*\)|\b(x64|x86|amd64|arm64|64-bit|32-bit))$`)

func scanPrograms(ctx context.Context, s *sys.System) ([]Item, error) {
	items, err := listPrograms(ctx, s)
	// Two rows that read the same help nobody: say which is which, with the
	// "(x64)" and "(x86)" that were left out.
	same := map[string][]int{}
	for i, it := range items {
		n := strings.ToLower(reAnyArch.ReplaceAllString(it.Name, ""))
		same[n] = append(same[n], i)
	}
	for _, l := range same {
		if len(l) > 1 {
			for _, i := range l {
				items[i].Name = tidyName(items[i].X["regname"], items[i].Version)
			}
		}
	}
	return items, err
}

func listPrograms(_ context.Context, s *sys.System) ([]Item, error) {
	pys := map[string]bool{}
	for _, h := range []string{"HKCU", "HKLM"} {
		for _, tag := range s.Reg.Keys(h, `Software\Python\PythonCore`, sys.View64) {
			pys[tag] = true
		}
	}
	return gather(uninstallEntries(s), func(e regEntry) []Item {
		if m := rePyBundle.FindStringSubmatch(e.name); m != nil && pys[majorMinor(m[1])] {
			return nil // listed with its packages by the Python source
		}
		if strings.HasPrefix(e.name, "Ximium") && strings.EqualFold(e.key, "Ximium") {
			return nil // it cannot remove itself while it runs
		}
		it := Item{
			ID: "reg:" + e.hive + ":" + e.key, Kind: catalog.Program, Name: e.name, Version: e.version,
			Publisher: e.publisher, Source: "windows", Path: e.location, Size: e.size, When: e.when, Web: e.web,
		}
		if e.view == sys.View32 {
			it.ID += ":32"
		}
		if t := catalog.Prog(e.name); t != nil {
			it.use(t)
			it.Name = t.Name
		} else {
			for _, r := range runtimeRules {
				if r.re.MatchString(e.name) {
					it.Kind, it.Brand = catalog.Runtime, r.brand
					break
				}
			}
			if it.Kind == catalog.Program {
				it.Name = reArch.ReplaceAllString(it.Name, "")
			}
			it.Name = tidyName(it.Name, e.version)
		}
		if it.Name != e.full {
			it.Tags += " " + e.full
		}
		exe := exeFromIcon(e.icon)
		it.Path = folderOf(s, &e, exe, it.Name)
		icon, main := iconOf(s, &e, exe, it.Path, it.Name)
		if icon != "" {
			it.Icon = true
			it.x("icon", icon)
		}
		if !isProgram(exe) {
			exe = main
		}
		if len(e.langs) > 1 {
			it.fact("Languages", strings.Join(e.langs, ", "))
			it.x("settings", "1") // each language has an uninstaller of its own
		}
		if t := catalog.Get(it.Tool); t != nil && t.Run != nil {
			for _, x := range t.Run.Exe {
				for _, d := range []string{filepath.Dir(exe), it.Path} {
					if p := filepath.Join(d, x); d != "" && d != "." && sys.Exists(p) && it.X["exe"] == "" {
						it.x("exe", p)
					}
				}
			}
		}
		if it.X["exe"] == "" && isProgram(exe) {
			it.x("exe", exe)
		}
		it.x("regname", e.full)
		it.x("uninstall", e.uninstall)
		it.x("quiet", e.quiet)
		if e.msi {
			it.x("msi", e.key)
		}
		return []Item{it}
	}), nil
}

// folderOf works out where a program lives. Installers are careless about it:
// some leave the location out, some name the folder of the whole family.
func folderOf(s *sys.System, e *regEntry, exe, name string) string {
	if dir := filepath.Clean(e.location); e.location != "" && sys.IsDir(dir) {
		for _, n := range []string{strings.Join(strings.Fields(e.name), " "), name} {
			if sub := filepath.Join(dir, n); n != "" && !strings.ContainsAny(n, `\/:*?"<>|`) && sys.IsDir(sub) {
				return sub
			}
		}
		return dir
	}
	dir := ""
	if strings.EqualFold(filepath.Ext(exe), ".exe") && !keptCopy(exe) {
		dir = filepath.Dir(exe)
	}
	// The uninstaller sits at the top of the program's folder.
	if un := programIn(e.uninstall); un != "" && !keptCopy(un) && looksLikeUninstaller(un) && !strings.HasPrefix(strings.ToLower(filepath.Base(un)), "setup") {
		if top := filepath.Dir(un); (dir == "" || sys.Under(dir, top)) && sys.Exists(un) && !sys.Under(top, s.SystemRoot) && !strings.Contains(strings.ToLower(top), "common files") {
			dir = top
		}
	}
	if dir != "" && !sys.IsDir(dir) {
		return ""
	}
	return dir
}

// isProgram reports whether p is something to start, not to remove.
func isProgram(p string) bool {
	return strings.EqualFold(filepath.Ext(p), ".exe") && !keptCopy(p) && !looksLikeUninstaller(p) && sys.Exists(p)
}

// keptCopy reports whether p is a setup or an icon that was put aside for
// repairs. Neither is the program, whatever the registry says.
func keptCopy(p string) bool {
	p = strings.ToLower(strings.ReplaceAll(p, `\`, "/"))
	return strings.Contains(p, "/package cache/") || strings.Contains(p, "/windows/installer/")
}

// programIn returns the program at the start of a command line.
func programIn(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if strings.HasPrefix(cmd, `"`) {
		p, _, _ := strings.Cut(cmd[1:], `"`)
		return p
	}
	if i := strings.Index(strings.ToLower(cmd), ".exe"); i > 0 {
		return cmd[:i+4]
	}
	return ""
}

// iconOf finds a picture for a program, and the program itself when the
// registry does not name it: the icon Windows Installer keeps, an icon file in
// the folder, or the program there that is called like the entry.
func iconOf(s *sys.System, e *regEntry, exe, dir, name string) (icon, main string) {
	if exe != "" && sys.Exists(exe) {
		icon = e.icon
	}
	if icon == "" {
		icon = msiIcon(s, e.key)
	}
	if !isProgram(exe) {
		if exe != "" && !sys.Exists(exe) {
			main = likeliest(filepath.Dir(exe), strings.TrimSuffix(filepath.Base(exe), filepath.Ext(exe)), false)
		}
		if main == "" && dir != "" {
			main = likeliest(dir, name, false)
		}
	}
	if icon == "" {
		icon = main
	}
	if icon == "" && dir != "" {
		for _, n := range []string{"app.ico", "icon.ico", name + ".ico"} {
			if p := filepath.Join(dir, n); sys.Exists(p) {
				return p, main
			}
		}
		icon = likeliest(dir, name, true)
	}
	return icon, main
}

// msiIcon is the picture Windows Installer keeps for a product.
func msiIcon(s *sys.System, product string) string {
	code := packGUID(product)
	if code == "" {
		return ""
	}
	for _, r := range [][2]string{{"HKLM", `SOFTWARE\Classes\Installer\Products\`}, {"HKCU", `Software\Microsoft\Installer\Products\`}} {
		if p := sys.Str(s.Reg.Values(r[0], r[1]+code, sys.View64), "ProductIcon"); p != "" && sys.Exists(exeFromIcon(p)) {
			return p
		}
	}
	return ""
}

// packGUID writes {01234567-89AB-CDEF-0123-456789ABCDEF} the way Windows
// Installer does in its keys.
func packGUID(g string) string {
	h := strings.NewReplacer("{", "", "}", "", "-", "").Replace(g)
	if len(h) != 32 || len(g) != 38 {
		return ""
	}
	out := make([]byte, 0, 32)
	at := 0
	for _, n := range []int{8, 4, 4, 2, 2, 2, 2, 2, 2, 2, 2} {
		for i := n - 1; i >= 0; i-- {
			out = append(out, h[at+i])
		}
		at += n
	}
	return strings.ToUpper(string(out))
}

// letters reduces a name to what can be compared.
func letters(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 127 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// likeliest picks the program in a folder that is called most like name. With
// any it settles for the biggest one.
func likeliest(dir, name string, any bool) string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	want := letters(name)
	best, bestScore, big, bigSize := "", 0, "", int64(0)
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.EqualFold(filepath.Ext(n), ".exe") || looksLikeUninstaller(n) {
			continue
		}
		have := letters(n[:len(n)-4])
		if have == "" || strings.Contains(have, "crash") || strings.Contains(have, "update") || strings.Contains(have, "helper") || strings.Contains(have, "redist") || strings.Contains(have, "setup") {
			continue
		}
		score := 0
		switch {
		case have == want:
			score = 1000
		case len(want) > 2 && strings.HasPrefix(have, want):
			score = 500 - len(have) // blender-launcher, studio64
		case len(have) > 2 && strings.HasPrefix(want, have):
			score = 100 + len(have)
		case len(have) > 4 && strings.Contains(want, have):
			score = 50 + len(have) // Photoshop for Adobe Photoshop 2026
		}
		if score > bestScore {
			best, bestScore = filepath.Join(dir, n), score
		}
		if any {
			if fi, err := e.Info(); err == nil && fi.Size() > bigSize {
				big, bigSize = filepath.Join(dir, n), fi.Size()
			}
		}
	}
	return first(best, big)
}

func looksLikeUninstaller(p string) bool {
	b := strings.ToLower(filepath.Base(p))
	return strings.HasPrefix(b, "unins") || strings.Contains(b, "uninstall") || strings.HasPrefix(b, "setup") ||
		strings.HasSuffix(b, "setup.exe") || strings.HasPrefix(b, "maintenancetool") || b == "msiexec.exe"
}

const msixKey = `Software\Classes\Local Settings\Software\Microsoft\Windows\CurrentVersion\AppModel\Repository\Packages`

// Parts of Windows and pieces that other apps need. Most have no entry in the
// Start menu either, but saying so here saves reading their manifests.
var reMsixSkip = regexp.MustCompile(`(?i)^(Microsoft\.(NET|VCLibs|UI\.Xaml|WindowsAppRuntime|WinAppRuntime|Services\.Store|DirectX|LanguageExperiencePack|AAD|Accounts|AsyncText|BioEnrollment|CredDialog|ECApp|LockApp|Win32WebView|WidgetsPlatform|Winget\.Source|ApplicationCompat|HEIF|HEVC|AV1|VP9|WebMedia|WebpImage|RawImage|MPEG2|StorePurchase|SecHealthUI|XboxIdentity|Xbox\.TCUI|XboxSpeech|XboxGameCallable|Advertising|Edge\.GameAssist|StartExperiences|DesktopAppInstaller)|MicrosoftWindows\.|MicrosoftCorporationII\.WinAppRuntime|Windows\.|NcsiUwpApp|\w{8}-\w{4}-)`)

type appxManifest struct {
	Properties struct {
		DisplayName string `xml:"DisplayName"`
		Publisher   string `xml:"PublisherDisplayName"`
		Logo        string `xml:"Logo"`
		Framework   string `xml:"Framework"`
	} `xml:"Properties"`
	Applications struct {
		Application []appxApp `xml:"Application"`
	} `xml:"Applications"`
}

type appxApp struct {
	ID     string `xml:"Id,attr"`
	Visual struct {
		Name  string `xml:"DisplayName,attr"`
		Logo  string `xml:"Square44x44Logo,attr"`
		Entry string `xml:"AppListEntry,attr"`
	} `xml:"VisualElements"`
}

// Packages never change, a new version is a new package, so each is read once.
var storeSeen sync.Map // folder -> Item

// scanStore finds Microsoft Store and other packaged apps: the ones with an
// entry in the Start menu. The rest are companions of ordinary programs.
func scanStore(_ context.Context, s *sys.System) ([]Item, error) {
	return gather(s.Reg.Keys("HKCU", msixKey, sys.View64), func(full string) []Item {
		// Name_Version_Arch_ResourceId_PublisherHash
		p := strings.Split(full, "_")
		if len(p) != 5 || p[3] != "" || reMsixSkip.MatchString(p[0]) {
			return nil
		}
		v := s.Reg.Values("HKCU", msixKey+`\`+full, sys.View64)
		root := sys.Str(v, "PackageRootFolder")
		if root == "" || sys.Under(root, filepath.Join(s.SystemRoot, "SystemApps")) {
			return nil
		}
		file := filepath.Join(root, "AppxManifest.xml")
		if _, err := os.Stat(file); errors.Is(err, fs.ErrNotExist) {
			return nil // left behind, or registered from inside another program
		}
		if it, ok := storeSeen.Load(root); ok {
			it := it.(Item)
			it.X = maps.Clone(it.X)
			return []Item{it}
		}
		it := Item{ID: "msix:" + p[0], Kind: catalog.Program, Version: p[1], Source: "store", Path: root}
		var m appxManifest
		b := readSmall(file, 4<<20)
		if b != nil && xml.Unmarshal(b, &m) == nil {
			if strings.EqualFold(m.Properties.Framework, "true") {
				return nil
			}
			var app *appxApp
			shown := 0
			for i := range m.Applications.Application {
				if a := &m.Applications.Application[i]; !strings.EqualFold(a.Visual.Entry, "none") {
					if shown++; app == nil {
						app = a
					}
				}
			}
			switch {
			case app != nil:
				it.x("aumid", p[0]+"_"+p[4]+"!"+app.ID)
			case p[0] == "MicrosoftCorporationII.WindowsSubsystemForLinux" && len(m.Applications.Application) > 0:
				app = &m.Applications.Application[0]
				it.Kind, it.Brand, it.Tags = catalog.Runtime, "linux", "wsl"
			default:
				return nil
			}
			names := []string{storeText(full, p[0], app.Visual.Name), indirectString(sys.Str(v, "DisplayName")), storeText(full, p[0], m.Properties.DisplayName)}
			if shown > 1 { // a suite goes by the name of the package
				names[0], names[1], names[2] = names[1], names[2], names[0]
			}
			it.Name = first(names...)
			it.Publisher = storeText(full, p[0], m.Properties.Publisher)
			if l := storeLogo(root, app.Visual.Logo, m.Properties.Logo); l != "" {
				it.Icon = true
				it.x("logo", l)
			}
		}
		if it.Name == "" {
			it.Name = first(plainText(sys.Str(v, "DisplayName")), prettyMsix(p[0]))
		}
		if t := catalog.Msix(p[0]); t != nil {
			start := it.Name
			it.use(t)
			it.Tags += " " + start
			if !strings.HasPrefix(start, t.Name+" ") { // but not ChatGPT Classic
				it.Name = t.Name
			}
		}
		it.x("fullname", full)
		it.x("family", p[0]+"_"+p[4])
		it.Tags += " " + p[0]
		if b != nil {
			keep := it
			keep.X = maps.Clone(it.X)
			storeSeen.Store(root, keep)
		}
		return []Item{it}
	}), nil
}

// plainText passes on names that are not references to a resource.
func plainText(s string) string {
	if strings.HasPrefix(s, "ms-resource:") || strings.HasPrefix(s, "@{") {
		return ""
	}
	return strings.TrimSpace(s)
}

// storeText reads a text from a manifest, which may name a resource of the
// package instead: ms-resource:AppName, ms-resource:App/Name or a full address.
func storeText(full, pkg, text string) string {
	ref, ok := strings.CutPrefix(text, "ms-resource:")
	if !ok {
		return plainText(text)
	}
	tries := []string{"//" + pkg + "/Resources/" + strings.TrimLeft(ref, "/"), "//" + pkg + "/" + strings.TrimLeft(ref, "/")}
	if strings.HasPrefix(ref, "//") {
		tries = []string{ref}
	}
	for _, t := range tries {
		if n := plainText(indirectString("@{" + full + "?ms-resource:" + t + "}")); n != "" {
			return n
		}
	}
	return ""
}

// prettyMsix turns "5319275A.WhatsAppDesktop" into "WhatsApp Desktop".
func prettyMsix(n string) string {
	if i := strings.LastIndexByte(n, '.'); i >= 0 && i+1 < len(n) {
		n = n[i+1:]
	}
	var b strings.Builder
	for i, r := range n {
		if i > 0 && r >= 'A' && r <= 'Z' && n[i-1] >= 'a' && n[i-1] <= 'z' {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// storeLogo finds the best file for a logo; packages ship several scales and
// name them logo.scale-200.png and so on.
func storeLogo(root string, names ...string) string {
	for _, n := range names {
		if n == "" {
			continue
		}
		p := filepath.Join(root, filepath.FromSlash(strings.ReplaceAll(n, `\`, "/")))
		ext := filepath.Ext(p)
		stem := strings.TrimSuffix(p, ext)
		ents, err := os.ReadDir(filepath.Dir(p))
		if err != nil {
			continue
		}
		best, bestSize := "", int64(0)
		pre := strings.ToLower(filepath.Base(stem))
		for _, e := range ents {
			en := strings.ToLower(e.Name())
			if !strings.HasPrefix(en, pre) || !strings.HasSuffix(en, strings.ToLower(ext)) || strings.Contains(en, "contrast-") {
				continue
			}
			rest := strings.TrimSuffix(en[len(pre):], strings.ToLower(ext))
			if rest != "" && !strings.HasPrefix(rest, ".scale") && !strings.HasPrefix(rest, ".targetsize") && !strings.HasPrefix(rest, ".altform-unplated") {
				continue
			}
			if fi, err := e.Info(); err == nil && fi.Size() > bestSize && fi.Size() < 256<<10 {
				best, bestSize = filepath.Join(filepath.Dir(p), e.Name()), fi.Size()
			}
		}
		if best != "" {
			return best
		}
	}
	return ""
}

// Registered reports whether a program is still in Apps & features.
func Registered(s *sys.System, it *Item) bool {
	name := it.X["regname"]
	for _, e := range readUninstall(s) {
		if name != "" && e.full == name || name == "" && e.uninstall != "" && e.uninstall == it.X["uninstall"] {
			return true
		}
	}
	return false
}
