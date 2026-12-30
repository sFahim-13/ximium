package scan

import (
	"context"
	"encoding/xml"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"yapp/internal/catalog"
	"yapp/internal/sys"
)

const uninstallKey = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`

// regEntry is one program from Apps & features.
type regEntry struct {
	hive, key                string
	view                     int
	name, version, publisher string
	location, icon, web      string
	uninstall, quiet         string
	size, when               int64
	msi                      bool
}

var rePyBundle = regexp.MustCompile(`^Python (\d+\.\d+\.\d+)\S* \((\d+)-bit\)$`)

var lastEntries struct {
	sync.Mutex
	sys  *sys.System
	at   time.Time
	list []regEntry
}

// uninstallEntries reads what Settings > Installed apps shows, minus Store
// apps. Several sources need the list during one scan; they share a copy.
func uninstallEntries(s *sys.System) []regEntry {
	l := &lastEntries
	l.Lock()
	defer l.Unlock()
	if l.sys != s || time.Since(l.at) > time.Second {
		l.list, l.sys = readUninstall(s), s
		l.at = time.Now()
	}
	return l.list
}

// forgetEntries makes the next scan read the registry afresh.
func forgetEntries() {
	lastEntries.Lock()
	lastEntries.at = time.Time{}
	lastEntries.Unlock()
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
		if name == "" || un == "" && !msi || sys.Num(v, "SystemComponent") == 1 || sys.Str(v, "ParentKeyName") != "" {
			return
		}
		if l.hive == "HKCU" && l.key == "Yapp" {
			return // Yapp cannot remove itself while it runs
		}
		switch sys.Str(v, "ReleaseType") {
		case "Security Update", "Update Rollup", "Hotfix", "Update":
			return
		}
		e := &regEntry{
			hive: l.hive, view: l.view, key: l.key, name: name, msi: msi, uninstall: un,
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

var reTrailingVersion = regexp.MustCompile(`(?i)[ ,-]*(version )?v?\d+(\.\d+)+\S*$`)

var reArch = regexp.MustCompile(`(?i)\s*\([^()]*\b(x64|x86|amd64|arm64|64-bit|32-bit|64 bit|user)\b[^()]*\)$|\s+(x64|64-bit)$`)

func scanPrograms(_ context.Context, s *sys.System) ([]Item, error) {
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
		if strings.HasPrefix(e.name, "Yapp") && strings.EqualFold(e.key, "Yapp") {
			return nil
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
			// "Foo 1.2.3" next to a version column that says 1.2.3 is noise.
			if e.version != "" && strings.Contains(it.Name, e.version) {
				if n := strings.TrimSpace(reTrailingVersion.ReplaceAllString(it.Name, "")); len(n) > 2 {
					it.Name = n
				}
			}
		}
		if it.Name != e.name {
			it.Tags += " " + e.name
		}
		exe := exeFromIcon(e.icon)
		if exe != "" && sys.Exists(exe) {
			it.Icon = true
			it.x("icon", e.icon)
		}
		if it.Path == "" && exe != "" && strings.EqualFold(filepath.Ext(exe), ".exe") && !sys.Under(exe, filepath.Join(s.SystemRoot, "Installer")) {
			it.Path = filepath.Dir(exe)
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
		if it.X["exe"] == "" && strings.EqualFold(filepath.Ext(exe), ".exe") && !looksLikeUninstaller(exe) && sys.Exists(exe) {
			it.x("exe", exe)
		}
		it.x("regname", e.name)
		it.x("uninstall", e.uninstall)
		it.x("quiet", e.quiet)
		if e.msi {
			it.x("msi", e.key)
		}
		return []Item{it}
	}), nil
}

func looksLikeUninstaller(p string) bool {
	b := strings.ToLower(filepath.Base(p))
	return strings.HasPrefix(b, "unins") || strings.Contains(b, "uninstall") || strings.HasPrefix(b, "setup") ||
		strings.HasSuffix(b, "setup.exe") || strings.HasPrefix(b, "maintenancetool") || b == "msiexec.exe"
}

const msixKey = `Software\Classes\Local Settings\Software\Microsoft\Windows\CurrentVersion\AppModel\Repository\Packages`

var reMsixSkip = regexp.MustCompile(`(?i)^(Microsoft\.(NET|VCLibs|UI\.Xaml|WindowsAppRuntime|WinAppRuntime|Services\.Store|DirectX|Windows\.|LanguageExperiencePack|AAD|Accounts|AsyncText|BioEnrollment|CredDialog|ECApp|LockApp|Win32WebView|WidgetsPlatform|Winget\.Source|ApplicationCompat|HEIF|HEVC|AV1|VP9|WebMedia|WebpImage|RawImage|MPEG2|StorePurchase|SecHealthUI|XboxIdentity|Xbox\.TCUI|XboxSpeech|XboxGameCallable|Advertising|Edge\.GameAssist|StartExperiences|DesktopAppInstaller)|MicrosoftWindows\.|MicrosoftCorporationII\.WinAppRuntime|Windows\.|windows\.|NcsiUwpApp|Clipchamp$|\w{8}-\w{4}-)`)

type appxManifest struct {
	Properties struct {
		DisplayName string `xml:"DisplayName"`
		Publisher   string `xml:"PublisherDisplayName"`
		Logo        string `xml:"Logo"`
		Framework   string `xml:"Framework"`
	} `xml:"Properties"`
	Applications struct {
		Application []struct {
			ID     string `xml:"Id,attr"`
			Exe    string `xml:"Executable,attr"`
			Visual struct {
				Name string `xml:"DisplayName,attr"`
				Logo string `xml:"Square44x44Logo,attr"`
			} `xml:"VisualElements"`
		} `xml:"Application"`
	} `xml:"Applications"`
}

// scanStore finds Microsoft Store and other packaged apps.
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
		it := Item{ID: "msix:" + p[0], Kind: catalog.Program, Name: sys.Str(v, "DisplayName"), Version: p[1], Source: "store", Path: root}
		if strings.HasPrefix(it.Name, "@{") {
			if n := indirectString(it.Name); n != "" {
				it.Name = n
			}
		}
		var m appxManifest
		if b := readSmall(filepath.Join(root, "AppxManifest.xml"), 4<<20); b != nil && xml.Unmarshal(b, &m) == nil {
			if strings.EqualFold(m.Properties.Framework, "true") {
				return nil
			}
			if len(m.Applications.Application) == 0 {
				return nil
			}
			a := m.Applications.Application[0]
			it.x("aumid", p[0]+"_"+p[4]+"!"+a.ID)
			for _, n := range []string{it.Name, m.Properties.DisplayName, a.Visual.Name} {
				if n != "" && !strings.HasPrefix(n, "ms-resource:") && !strings.HasPrefix(n, "@{") {
					it.Name = n
					break
				}
			}
			if !strings.HasPrefix(m.Properties.Publisher, "ms-resource:") {
				it.Publisher = m.Properties.Publisher
			}
			if l := storeLogo(root, a.Visual.Logo, m.Properties.Logo); l != "" {
				it.Icon = true
				it.x("logo", l)
			}
		}
		if it.Name == "" || strings.HasPrefix(it.Name, "ms-resource:") || strings.HasPrefix(it.Name, "@{") {
			it.Name = prettyMsix(p[0])
		}
		if t := catalog.Msix(p[0]); t != nil {
			it.use(t)
		}
		it.x("fullname", full)
		it.x("family", p[0]+"_"+p[4])
		it.Tags += " " + p[0]
		return []Item{it}
	}), nil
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
			if rest != "" && !strings.HasPrefix(rest, ".scale") && !strings.HasPrefix(rest, ".targetsize") {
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
		if name != "" && e.name == name || name == "" && e.uninstall != "" && e.uninstall == it.X["uninstall"] {
			return true
		}
	}
	return false
}
