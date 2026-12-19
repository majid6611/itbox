package scan

import "testing"

func TestParseARPScan(t *testing.T) {
	out := "Interface: eth0, type: EN10MB\n192.168.1.1\t00:11:22:33:44:55\tTP-Link\n192.168.1.20\tAA:BB:CC:DD:EE:01\t(Unknown: locally administered)\n192.168.1.1\t00:11:22:33:44:55\tTP-Link\nnot a line\n\n2 responded\n"
	d := ParseARPScan(out)
	if len(d) != 2 {
		t.Fatalf("got %d devices: %+v", len(d), d)
	}
	if d[0].MAC != "00:11:22:33:44:55" || d[0].IP != "192.168.1.1" || d[0].Vendor != "TP-Link" {
		t.Errorf("first: %+v", d[0])
	}
	if d[1].MAC != "aa:bb:cc:dd:ee:01" || d[1].Vendor != "" {
		t.Errorf("second: %+v", d[1])
	}
}

func TestDefaultInterface(t *testing.T) {
	route := "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n" +
		"wlan0\t00000000\t0101A8C0\t0003\t0\t0\t600\t00000000\t0\t0\t0\n" +
		"eth0\t00000000\t0101A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
		"docker0\t000011AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n"
	if got := DefaultInterface(route); got != "eth0" {
		t.Errorf("got %q, want eth0", got)
	}
	if got := DefaultInterface("Iface\tDestination\n"); got != "" {
		t.Errorf("got %q for no route", got)
	}
}
