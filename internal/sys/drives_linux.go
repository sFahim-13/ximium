package sys

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// File systems of real drives. Everything else is made up by the kernel or
// lies on another computer.
var driveFS = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "btrfs": true, "xfs": true, "zfs": true, "f2fs": true, "jfs": true, "bcachefs": true, "nilfs2": true,
	"ntfs": true, "ntfs3": true, "fuseblk": true, "exfat": true, "vfat": true, "hfsplus": true, "apfs": true}

type mount struct{ dev, dir, fs, source string }

// parseMounts reads /proc/self/mountinfo.
func parseMounts(text string) []mount {
	var out []mount
	for _, l := range strings.Split(text, "\n") {
		left, right, ok := strings.Cut(l, " - ")
		a, b := strings.Fields(left), strings.Fields(right)
		if !ok || len(a) < 5 || len(b) < 2 {
			continue
		}
		out = append(out, mount{a[2], unescape(a[4]), b[0], b[1]})
	}
	return out
}

// unescape turns \040 back into a space.
func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// pickDrives separates the drives a person knows about from everything that is
// mounted besides. One that is mounted in several places counts once.
func pickDrives(all []mount) (drives []mount, apart []string) {
	sort.SliceStable(all, func(i, j int) bool { return len(all[i].dir) < len(all[j].dir) })
	seen := map[string]bool{}
	for _, m := range all {
		system := false
		for _, d := range []string{"/boot", "/efi", "/snap", "/var/snap", "/var/lib", "/usr", "/etc", "/dev", "/proc", "/sys", "/tmp", "/nix"} {
			system = system || Under(m.dir, d)
		}
		if Under(m.dir, "/run") && !Under(m.dir, "/run/media") {
			system = true
		}
		switch {
		case m.dir == "/":
			drives = append(drives, m)
			seen[m.source] = true
		case system || !driveFS[m.fs]:
			apart = append(apart, m.dir)
		case seen[m.source]: // another part of a drive that is in the list
		default:
			seen[m.source] = true
			drives = append(drives, m)
			apart = append(apart, m.dir) // it is searched on its own
		}
	}
	return drives, apart
}

// RefreshDrives reads what is mounted.
func (s *System) RefreshDrives() {
	if !s.shell.real {
		return
	}
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return
	}
	mounts, apart := pickDrives(parseMounts(string(b)))
	var out []Drive
	for _, m := range mounts {
		var st unix.Statfs_t
		if unix.Statfs(m.dir, &st) != nil {
			continue
		}
		total := st.Blocks * uint64(st.Bsize)
		if total == 0 || total < 2<<30 && m.dir != "/" { // not a disk that anybody keeps files on
			continue
		}
		out = append(out, Drive{Root: m.dir, FS: m.fs, Fixed: !removable(m.dev), Total: total, Free: st.Bavail * uint64(st.Bsize)})
	}
	s.mu.Lock()
	s.Drives, s.apart = out, apart
	s.mu.Unlock()
}

// removable reports whether a device such as 8:1 is a stick or a card.
func removable(dev string) bool {
	d, err := filepath.EvalSymlinks("/sys/dev/block/" + dev)
	if err != nil {
		return false
	}
	for _, p := range []string{d, filepath.Dir(d)} {
		if b, err := os.ReadFile(filepath.Join(p, "removable")); err == nil {
			return strings.TrimSpace(string(b)) == "1"
		}
	}
	return false
}

// Memory is how much memory the computer has.
func Memory() uint64 {
	b, _ := os.ReadFile("/proc/meminfo")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[0] == "MemTotal:" {
			n, _ := strconv.ParseUint(f[1], 10, 64)
			return n << 10
		}
	}
	return 0
}

// OnBattery reports whether a laptop is unplugged.
func OnBattery() bool {
	battery, plugged := false, false
	dirs, _ := filepath.Glob("/sys/class/power_supply/*")
	read := func(p ...string) string {
		b, _ := os.ReadFile(filepath.Join(p...))
		return strings.TrimSpace(string(b))
	}
	for _, d := range dirs {
		switch read(d, "type") {
		case "Battery":
			battery = battery || read(d, "status") == "Discharging"
		case "Mains", "USB":
			plugged = plugged || read(d, "online") == "1"
		}
	}
	return battery && !plugged
}
