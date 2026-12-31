//go:build !windows

package app

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"ximium/internal/scan"
	"ximium/internal/sys"
)

var (
	reNvModel = regexp.MustCompile(`(?m)^Model:\s*(.+?)\s*$`)
	rePciName = regexp.MustCompile(`\[([^\[\]]+)\]\s*$`)
)

// unixGPUs reads what the drivers say about the graphics cards.
func unixGPUs(s *sys.System) []GPU {
	if s.On("darwin") {
		return macGPUs(s)
	}
	out := []GPU{}
	nv, _ := filepath.Glob(s.At("/proc/driver/nvidia/gpus/*/information"))
	for _, f := range nv {
		b, _ := os.ReadFile(f)
		if m := reNvModel.FindSubmatch(b); m != nil {
			out = append(out, GPU{Name: string(m[1])})
		}
	}
	if len(out) > 0 {
		nvidiaMemory(s, out)
	}
	cards, _ := filepath.Glob(s.At("/sys/class/drm/card[0-9]/device"))
	more, _ := filepath.Glob(s.At("/sys/class/drm/card[0-9][0-9]/device"))
	for _, d := range append(cards, more...) {
		word := func(n string) string {
			b, _ := os.ReadFile(filepath.Join(d, n))
			return strings.TrimSpace(string(b))
		}
		vendor := word("vendor")
		if vendor == "0x10de" && len(nv) > 0 {
			continue // NVIDIA's own driver has said more
		}
		maker := map[string]string{"0x1002": "AMD", "0x8086": "Intel", "0x10de": "NVIDIA"}[vendor]
		if maker == "" {
			continue // the picture of a virtual machine
		}
		g := GPU{Name: maker + " graphics"}
		if n := pciName(s, vendor, word("device")); n != "" {
			if m := rePciName.FindStringSubmatch(n); m != nil {
				n = m[1]
			}
			g.Name = maker + " " + strings.TrimPrefix(n, maker+" ")
		}
		if v, _ := strconv.ParseUint(word("mem_info_vram_total"), 10, 64); v > 0 {
			g.VRAM = v
		} else {
			g.Shared = maker == "Intel"
		}
		out = append(out, g)
	}
	slices.SortStableFunc(out, func(a, b GPU) int { return b2i(b.VRAM > a.VRAM) - b2i(a.VRAM > b.VRAM) })
	return out
}

// pciName looks a card up in the list that comes with every distribution.
func pciName(s *sys.System, vendor, device string) string {
	vendor, device = strings.TrimPrefix(vendor, "0x"), strings.TrimPrefix(device, "0x")
	for _, f := range []string{"/usr/share/hwdata/pci.ids", "/usr/share/misc/pci.ids"} {
		b, err := os.ReadFile(s.At(f))
		if err != nil {
			continue
		}
		in := false
		for _, l := range strings.Split(string(b), "\n") {
			switch {
			case l == "" || l[0] == '#' || strings.HasPrefix(l, "\t\t"):
			case l[0] != '\t':
				if in {
					return ""
				}
				in = strings.HasPrefix(l, vendor+"  ")
			case in && strings.HasPrefix(l[1:], device+"  "):
				return l[1+len(device)+2:]
			}
		}
	}
	return ""
}

// nvidiaMemory fills in how much memory NVIDIA cards have. Only their own
// program knows, and it wakes a sleeping card, so it is asked once.
func nvidiaMemory(s *sys.System, cards []GPU) {
	file := filepath.Join(s.DataDir, "gpus.json")
	known := map[string]uint64{}
	if b, err := os.ReadFile(file); err == nil {
		_ = json.Unmarshal(b, &known)
	}
	missing := slices.ContainsFunc(cards, func(g GPU) bool { return known[g.Name] == 0 })
	if missing && s.Here() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		b, _ := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=name,memory.total", "--format=csv,noheader,nounits").Output()
		for n, v := range readSMI(string(b)) {
			known[n] = v
		}
		if b, err := json.Marshal(known); err == nil && len(known) > 0 {
			_ = scan.WriteFile(file, b)
		}
	}
	for i := range cards {
		cards[i].VRAM = known[cards[i].Name]
	}
}

func readSMI(text string) map[string]uint64 {
	out := map[string]uint64{}
	for _, l := range strings.Split(text, "\n") {
		i := strings.LastIndexByte(l, ',')
		if i < 0 {
			continue
		}
		if mb, err := strconv.ParseUint(strings.TrimSpace(l[i+1:]), 10, 64); err == nil {
			out[strings.TrimSpace(l[:i])] = mb << 20
		}
	}
	return out
}

func macGPUs(s *sys.System) []GPU {
	if !s.Here() {
		return []GPU{}
	}
	b, _ := exec.Command("/usr/sbin/sysctl", "-n", "machdep.cpu.brand_string").Output()
	if n := strings.TrimSpace(string(b)); strings.HasPrefix(n, "Apple") {
		return []GPU{{Name: n, Shared: true}}
	}
	return []GPU{}
}
