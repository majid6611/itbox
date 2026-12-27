package modules

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"gopkg.in/yaml.v3"
)

// Before a module is installed the platform checks the server can carry it.
// A module's memory need is the sum of the memory ceilings (mem_limit) its
// compose file already sets for every long-running service — nothing extra to
// keep up to date. Containers rarely use their whole ceiling, so a module is
// only refused when the free memory is under half of it; between half and the
// whole ceiling it is allowed with a warning. Images need disk too, so a
// module's own disk figure (plus some headroom) must be free.
const (
	defaultDiskMB = 1024     // what a module's images and data take, unless it says otherwise
	diskHeadroom  = 512 * mb // kept free on top, so the disk isn't left full
	mb            = 1 << 20
)

// Fit levels.
const (
	FitOK    = "ok"
	FitWarn  = "warn"
	FitBlock = "block"
)

// Fit is whether a module fits on this server right now.
type Fit struct {
	NeedsMB int    `json:"needs_mb"`
	Level   string `json:"level"`
	Message string `json:"message,omitempty"`
}

// parseMemory reads a compose memory value: 256m, 1g, 512mb, 1.5g, or bytes.
func parseMemory(v any) int64 {
	s := strings.ToLower(strings.TrimSpace(fmt.Sprint(v)))
	if s == "" || s == "<nil>" {
		return 0
	}
	mult := int64(1)
	for _, u := range []struct {
		suffix string
		mult   int64
	}{{"gb", 1 << 30}, {"g", 1 << 30}, {"mb", 1 << 20}, {"m", 1 << 20}, {"kb", 1 << 10}, {"k", 1 << 10}, {"b", 1}} {
		if strings.HasSuffix(s, u.suffix) {
			mult = u.mult
			s = strings.TrimSuffix(s, u.suffix)
			break
		}
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || n < 0 {
		return 0
	}
	return int64(n * float64(mult))
}

// moduleMemory is the total memory ceiling of a module's long-running
// services, in bytes.
func moduleMemory(m *Manifest) int64 {
	if m.ComposeFile == "" {
		return 0
	}
	raw, err := os.ReadFile(filepath.Join(m.Dir, m.ComposeFile))
	if err != nil {
		return 0
	}
	var doc struct {
		Services map[string]struct {
			Restart  string `yaml:"restart"`
			MemLimit any    `yaml:"mem_limit"`
		} `yaml:"services"`
	}
	if yaml.Unmarshal(raw, &doc) != nil {
		return 0
	}
	var total int64
	for _, s := range doc.Services {
		if s.Restart == "no" || s.Restart == "" {
			continue // one-off setup containers don't stay running
		}
		total += parseMemory(s.MemLimit)
	}
	return total
}

// availableMemory is how much memory could be given to new programs now —
// the kernel's own estimate, which counts cache it can give back.
func availableMemory() (int64, bool) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(sc.Text(), "MemAvailable:"); ok {
			fields := strings.Fields(rest)
			if len(fields) >= 1 {
				if kb, err := strconv.ParseInt(fields[0], 10, 64); err == nil {
					return kb * 1024, true
				}
			}
		}
	}
	return 0, false
}

func freeDisk() (int64, bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err != nil {
		return 0, false
	}
	return int64(st.Bavail) * int64(st.Bsize), true
}

func humanMB(b int64) string {
	if b >= 1<<30 {
		return fmt.Sprintf("%.1f GB", float64(b)/(1<<30))
	}
	return fmt.Sprintf("%d MB", b/mb)
}

// judge decides from the numbers; separate from the readers so it can be tested.
func judge(name string, needs, needsDisk, availMem, freeDsk int64, haveMem, haveDisk bool) Fit {
	f := Fit{NeedsMB: int(needs / mb), Level: FitOK}
	if haveDisk && freeDsk < needsDisk+diskHeadroom {
		f.Level = FitBlock
		f.Message = fmt.Sprintf("%s needs about %s of free disk space to install; this server has %s free.", name, humanMB(needsDisk+diskHeadroom), humanMB(freeDsk))
		return f
	}
	if !haveMem || needs == 0 {
		return f
	}
	switch {
	case availMem < needs/2:
		f.Level = FitBlock
		f.Message = fmt.Sprintf("%s needs about %s of memory; this server has only %s free. Free some up or use a bigger server.", name, humanMB(needs), humanMB(availMem))
	case availMem < needs:
		f.Level = FitWarn
		f.Message = fmt.Sprintf("%s can use up to %s of memory; this server has %s free. It should run, but the server may get slow.", name, humanMB(needs), humanMB(availMem))
	}
	return f
}

// CheckFit says whether the module fits on this server right now.
func CheckFit(m *Manifest) Fit {
	mem, haveMem := availableMemory()
	disk, haveDisk := freeDisk()
	needsDisk := int64(m.NeedsDiskMB) * mb
	if needsDisk == 0 {
		needsDisk = defaultDiskMB * mb
	}
	needs := int64(m.NeedsMemoryMB) * mb
	if needs == 0 {
		needs = moduleMemory(m)
	}
	return judge(m.Name, needs, needsDisk, mem, disk, haveMem, haveDisk)
}
