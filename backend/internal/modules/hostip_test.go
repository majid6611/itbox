package modules

import (
	"net/netip"
	"testing"
)

func TestJoinAdvertise(t *testing.T) {
	a := func(s string) []netip.Addr { return []netip.Addr{netip.MustParseAddr(s)} }
	cases := []struct {
		own  string
		ips  []netip.Addr
		want string
	}{
		{"172.31.29.152", a("34.227.45.238"), "172.31.29.152,34.227.45.238"},
		{"192.168.1.10", a("192.168.1.10"), "192.168.1.10"},
		{"192.168.1.10", a("10.0.0.5"), "192.168.1.10"},
		{"203.0.113.9", a("203.0.113.9"), "203.0.113.9"},
		{"192.168.1.10", nil, "192.168.1.10"},
		{"", a("34.227.45.238"), "34.227.45.238"},
	}
	for _, c := range cases {
		if got := joinAdvertise(c.own, c.ips); got != c.want {
			t.Errorf("joinAdvertise(%q,%v)=%q want %q", c.own, c.ips, got, c.want)
		}
	}
}
