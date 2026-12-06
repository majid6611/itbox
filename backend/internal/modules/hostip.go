package modules

import (
	"context"
	"net"
	"net/netip"
	"time"
)

// advertiseAddresses is what a media server tells callers to send audio and
// video to: the server's own address, plus its public address when the domain
// points at one that isn't the server's own (a cloud box or an office behind
// a router). Callers on the LAN use the first, callers on the internet the
// second; without the public one, internet callers join and then see and hear
// nothing.
func advertiseAddresses(ctx context.Context, own, domain string) string {
	if domain == "" || domain == "localhost" {
		return own
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", domain)
	if err != nil {
		return own
	}
	return joinAdvertise(own, ips)
}

func joinAdvertise(own string, ips []netip.Addr) string {
	for _, ip := range ips {
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.String() == own {
			continue
		}
		if own == "" {
			return ip.String()
		}
		return own + "," + ip.String()
	}
	return own
}
