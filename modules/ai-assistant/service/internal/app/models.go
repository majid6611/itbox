package app

import (
	"bufio"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// The models an admin can choose from. A short tested list, not a box to type
// any name in. All are Apache 2.0, so they may be shipped with a product.
type Model struct {
	ID         string  `json:"id"`
	Tag        string  `json:"tag"`
	DownloadGB float64 `json:"download_gb"`
	NeedsGB    int     `json:"needs_gb"` // memory in use while answering
	minTotal   float64 // smallest server it may be chosen on, in GiB
	bestTotal  float64 // recommended from this much memory
	bestCPUs   int     // and this many processor threads
}

// Only the light model's figures are measured; the others are estimates.
var Models = []Model{
	{ID: "light", Tag: "qwen3.5:2b", DownloadGB: 2.7, NeedsGB: 4, minTotal: 6.5},
	{ID: "standard", Tag: "qwen3.5:4b", DownloadGB: 3.4, NeedsGB: 6, minTotal: 11, bestTotal: 14, bestCPUs: 8},
	{ID: "better", Tag: "qwen3.5:9b", DownloadGB: 6.6, NeedsGB: 11, minTotal: 22, bestTotal: 28, bestCPUs: 16},
}

func modelByID(id string) (Model, bool) {
	i := slices.IndexFunc(Models, func(m Model) bool { return m.ID == id })
	if i < 0 {
		return Model{}, false
	}
	return Models[i], true
}

// Hardware is what this server has. A zero figure means it couldn't be read.
type Hardware struct {
	MemoryGB   float64 `json:"memory_gb"`
	Threads    int     `json:"threads"`
	FreeDiskGB float64 `json:"free_disk_gb"`
	AVX2       bool    `json:"avx2"` // without it a model is many times slower
}

// Why a model can't be chosen.
const (
	noMemory = "memory"
	noDisk   = "disk"
)

func unfit(m Model, h Hardware, downloaded bool) string {
	if h.MemoryGB > 0 && h.MemoryGB < m.minTotal {
		return noMemory
	}
	if !downloaded && h.FreeDiskGB > 0 && h.FreeDiskGB < m.DownloadGB+2 {
		return noDisk
	}
	return ""
}

// recommend is the biggest model this server can run comfortably, or "".
func recommend(h Hardware, downloaded func(Model) bool) string {
	best := ""
	for _, m := range Models {
		if unfit(m, h, downloaded(m)) == "" && h.MemoryGB >= m.bestTotal && h.Threads >= m.bestCPUs {
			best = m.ID
		}
	}
	return best
}

// ReadHardware reads the server's figures. In a container /proc shows the
// host's, and the root filesystem sits on Docker's disk.
func ReadHardware() Hardware {
	h := Hardware{Threads: runtime.NumCPU()}
	if f, err := os.Open("/proc/meminfo"); err == nil {
		defer f.Close()
		for sc := bufio.NewScanner(f); sc.Scan(); {
			if fields := strings.Fields(sc.Text()); len(fields) > 1 && fields[0] == "MemTotal:" {
				kb, _ := strconv.ParseFloat(fields[1], 64)
				h.MemoryGB = float64(int(kb/(1<<20)*10)) / 10
			}
		}
	}
	if raw, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		// Only x86 lists it; other processors aren't warned about.
		h.AVX2 = runtime.GOARCH != "amd64" || strings.Contains(string(raw), " avx2")
	}
	var st syscall.Statfs_t
	if syscall.Statfs("/", &st) == nil {
		h.FreeDiskGB = float64(uint64(st.Bavail)*uint64(st.Bsize)/(1<<27)) / 8
	}
	return h
}
