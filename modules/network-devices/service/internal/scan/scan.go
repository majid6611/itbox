// Package scan is the half of the module that looks at the office network.
// It runs in its own container on the host's network (a normal container
// can't see the office LAN's ARP traffic), asks every address on the LAN
// "who has this?" with arp-scan, and writes the answers to a small JSON file
// on a volume the web half reads. It touches no database and listens on no
// port, so nothing about the LAN is exposed by it.
package scan

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Device is one thing that answered.
type Device struct {
	MAC    string `json:"mac"` // lower case, aa:bb:cc:dd:ee:ff
	IP     string `json:"ip"`
	Vendor string `json:"vendor"`
}

// Result is what one pass writes.
type Result struct {
	At        time.Time `json:"at"`
	Interface string    `json:"interface"`
	Subnet    string    `json:"subnet"`
	Devices   []Device  `json:"devices"`
}

// ParseARPScan reads `arp-scan --plain` output: tab separated IP, MAC, vendor.
// Anything that isn't such a line (warnings, a summary) is skipped, and a
// device that answered twice is kept once.
func ParseARPScan(out string) []Device {
	var devs []Device
	seen := map[string]bool{}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) < 2 {
			continue
		}
		ip := net.ParseIP(strings.TrimSpace(f[0]))
		mac, err := net.ParseMAC(strings.TrimSpace(f[1]))
		if ip == nil || err != nil || len(mac) != 6 {
			continue
		}
		key := mac.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		vendor := ""
		if len(f) > 2 {
			vendor = strings.TrimSpace(f[2])
		}
		if strings.HasPrefix(vendor, "(Unknown") {
			vendor = ""
		}
		devs = append(devs, Device{MAC: key, IP: ip.String(), Vendor: vendor})
	}
	return devs
}

// DefaultInterface finds the interface the machine reaches the outside
// world through — in practice the office LAN — from the contents of
// /proc/net/route.
func DefaultInterface(route string) string {
	best, bestMetric := "", -1
	for i, line := range strings.Split(route, "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 8 || f[1] != "00000000" {
			continue
		}
		flags, _ := strconv.ParseInt(f[3], 16, 32)
		if flags&0x1 == 0 { // route not up
			continue
		}
		metric, _ := strconv.Atoi(f[6])
		if bestMetric < 0 || metric < bestMetric {
			best, bestMetric = f[0], metric
		}
	}
	return best
}

func subnetOf(iface string) string {
	ifc, err := net.InterfaceByName(iface)
	if err != nil {
		return ""
	}
	addrs, _ := ifc.Addrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
			return (&net.IPNet{IP: n.IP.Mask(n.Mask), Mask: n.Mask}).String()
		}
	}
	return ""
}

// Once scans the LAN one time.
func Once() (*Result, error) {
	route, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return nil, err
	}
	iface := DefaultInterface(string(route))
	if iface == "" {
		return nil, fmt.Errorf("no network connection found")
	}
	out, err := exec.Command("arp-scan", "--interface="+iface, "--localnet", "--plain", "--retry=3", "--timeout=250").Output()
	if err != nil {
		return nil, fmt.Errorf("arp-scan on %s: %w", iface, err)
	}
	return &Result{At: time.Now().UTC(), Interface: iface, Subnet: subnetOf(iface), Devices: ParseARPScan(string(out))}, nil
}

// Write replaces the file in one step so a reader never sees half of it.
func Write(path string, r *Result) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(path), ".scan.tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Read loads what the scanner last wrote; nil if it hasn't written yet.
func Read(path string) *Result {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var r Result
	if json.Unmarshal(b, &r) != nil {
		return nil
	}
	return &r
}

// Run scans forever, every interval.
func Run(path string, every time.Duration) {
	for {
		if r, err := Once(); err != nil {
			fmt.Fprintln(os.Stderr, "scan failed:", err)
		} else if err := Write(path, r); err != nil {
			fmt.Fprintln(os.Stderr, "writing scan:", err)
		}
		time.Sleep(every)
	}
}
