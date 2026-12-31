package sys

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type winReg struct{}

type shellEnv struct{} // the registry says it all

func hive(h string) registry.Key {
	if h == "HKLM" {
		return registry.LOCAL_MACHINE
	}
	return registry.CURRENT_USER
}

func view(v int) uint32 {
	if v == View32 {
		return registry.WOW64_32KEY
	}
	return registry.WOW64_64KEY
}

func (winReg) Keys(h, path string, v int) []string {
	k, err := registry.OpenKey(hive(h), path, registry.ENUMERATE_SUB_KEYS|view(v))
	if err != nil {
		return nil
	}
	defer k.Close()
	names, _ := k.ReadSubKeyNames(-1)
	return names
}

func (winReg) Values(h, path string, v int) map[string]any {
	k, err := registry.OpenKey(hive(h), path, registry.QUERY_VALUE|view(v))
	if err != nil {
		return nil
	}
	defer k.Close()
	names, err := k.ReadValueNames(-1)
	if err != nil {
		return nil
	}
	out := make(map[string]any, len(names))
	for _, n := range names {
		_, typ, err := k.GetValue(n, nil)
		if err != nil && typ == 0 {
			continue
		}
		key := strings.ToLower(n)
		switch typ {
		case registry.SZ, registry.EXPAND_SZ:
			s, _, err := k.GetStringValue(n)
			if err != nil {
				continue
			}
			if typ == registry.EXPAND_SZ {
				if e, err := registry.ExpandString(s); err == nil {
					s = e
				}
			}
			out[key] = s
		case registry.DWORD, registry.QWORD:
			if n, _, err := k.GetIntegerValue(n); err == nil {
				out[key] = n
			}
		case registry.MULTI_SZ:
			if ss, _, err := k.GetStringsValue(n); err == nil {
				out[key] = strings.Join(ss, ";")
			}
		case registry.BINARY:
			if b, _, err := k.GetBinaryValue(n); err == nil {
				out[key] = b
			}
		}
	}
	return out
}

// Current describes the PC Ximium is running on.
func Current() *System {
	s := &System{OS: "windows", Windows: true, Reg: winReg{}}
	folder := func(id *windows.KNOWNFOLDERID, fallback string) string {
		if p, err := windows.KnownFolderPath(id, windows.KF_FLAG_DEFAULT); err == nil && p != "" {
			return p
		}
		return os.Getenv(fallback)
	}
	s.Home = folder(windows.FOLDERID_Profile, "USERPROFILE")
	s.Roaming = folder(windows.FOLDERID_RoamingAppData, "APPDATA")
	s.Local = folder(windows.FOLDERID_LocalAppData, "LOCALAPPDATA")
	s.ProgramData = folder(windows.FOLDERID_ProgramData, "ProgramData")
	s.ProgramFiles = folder(windows.FOLDERID_ProgramFiles, "ProgramFiles")
	s.ProgramFiles86 = folder(windows.FOLDERID_ProgramFilesX86, "ProgramFiles(x86)")
	s.SystemRoot = folder(windows.FOLDERID_Windows, "SystemRoot")
	s.DataDir = filepath.Join(s.Local, "Ximium")
	s.RefreshEnv()
	s.RefreshDrives()
	return s
}

// RefreshEnv re-reads the environment from the registry. Programs installed
// while Ximium is open change PATH there, and a running process never sees that
// on its own.
func (s *System) RefreshEnv() {
	m := map[string]string{}
	for _, kv := range os.Environ() {
		// The window's browser part leaves empty WEBVIEW2_ settings behind, which
		// would confuse other programs that use the same part.
		if i := strings.IndexByte(kv, '='); i > 0 && !strings.HasPrefix(strings.ToUpper(kv), "WEBVIEW2_") {
			m[strings.ToUpper(kv[:i])] = kv[i+1:]
		}
	}
	machine := winReg{}.Values("HKLM", `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`, View64)
	user := winReg{}.Values("HKCU", `Environment`, View64)
	apply := func(vals map[string]any) {
		for k, v := range vals {
			sv, ok := v.(string)
			K := strings.ToUpper(k)
			if !ok || K == "" || K == "PATH" || K == "USERNAME" || K == "TEMP" || K == "TMP" {
				continue
			}
			m[K] = sv
		}
	}
	apply(machine)
	apply(user)

	// PATH is the machine part, then the user part, then whatever this process
	// was started with that is in neither.
	var path []string
	seen := map[string]bool{}
	add := func(list string) {
		for _, d := range strings.Split(list, ";") {
			d = strings.TrimSpace(d)
			k := strings.ToLower(strings.TrimRight(d, `\`))
			if d == "" || seen[k] {
				continue
			}
			seen[k] = true
			path = append(path, d)
		}
	}
	look := func(k string) (string, bool) { v, ok := m[k]; return v, ok }
	add(ExpandVars(Str(machine, "path"), look))
	add(ExpandVars(Str(user, "path"), look))
	add(m["PATH"])
	m["PATH"] = strings.Join(path, ";")
	s.SetEnv(m)
}

// RefreshDrives re-reads the list of volumes.
func (s *System) RefreshDrives() {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return
	}
	var out []Drive
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		p, _ := windows.UTF16PtrFromString(root)
		t := windows.GetDriveType(p)
		if t != windows.DRIVE_FIXED && t != windows.DRIVE_REMOVABLE {
			continue
		}
		var label, fs [261]uint16
		if err := windows.GetVolumeInformation(p, &label[0], 261, nil, nil, nil, &fs[0], 261); err != nil {
			continue
		}
		d := Drive{Root: root, Label: windows.UTF16ToString(label[:]), FS: windows.UTF16ToString(fs[:]), Fixed: t == windows.DRIVE_FIXED}
		var total, free uint64
		if windows.GetDiskFreeSpaceEx(p, nil, &total, &free) == nil {
			d.Total, d.Free = total, free
		}
		out = append(out, d)
	}
	s.mu.Lock()
	s.Drives = out
	s.mu.Unlock()
}

// Real returns where a file or folder is once every link on the way to it is
// followed. EvalSymlinks stops at junctions, which is what most people use.
func Real(p string) string {
	u, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return p
	}
	h, err := windows.CreateFile(u, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return p
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 32<<10)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	if err != nil || n == 0 || int(n) >= len(buf) {
		return p
	}
	real := windows.UTF16ToString(buf[:n])
	if share, ok := strings.CutPrefix(real, `\\?\UNC\`); ok {
		return `\\` + share
	}
	return strings.TrimPrefix(real, `\\?\`)
}

func writable(string) bool { return true }

// TerminalFinds is only needed on Linux and Mac.
func (s *System) TerminalFinds(cmd string) bool { return s.Which(cmd) != "" }
