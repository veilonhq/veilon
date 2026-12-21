package inbounds

import "strings"

// Limits lists, by id, what an inbound of the protocol cannot do, so the
// web wizard, the inbound screens and the bot show the same notes (the
// web side and the golden file read the same ids). An id may be refined
// by the inbound's own settings on the screens (TrustTunnel over HTTP/2
// only has no HTTP/3 note; with an IPv6 listen address no IPv4 note).
func Limits(protocol string) []string {
	var out []string
	switch protocol {
	case TrustTunnel:
		out = []string{"no_speed_limit", "h3_counted_late", "ipv4_only"}
	case Mieru:
		out = []string{"tcp_only"}
	case ShadowQUIC:
		out = []string{"no_share_link"}
	case DNSTT, NoizDNS, VayDNS:
		out = []string{"no_client_ip", "no_speed_limit", "client_slipnet", "slow", "needs_ns", "needs_root"}
	case Slipstream:
		out = []string{"no_client_ip", "no_speed_limit", "client_slipnet_slipstream", "slow", "needs_ns", "needs_root"}
	}
	switch protocol {
	case Hysteria1, Mieru, ShadowQUIC, TrustTunnel, DNSTT, NoizDNS, Slipstream, VayDNS:
		out = append(out, "main_only")
	}
	if out == nil {
		out = []string{}
	}
	return out
}

// LimitsFor refines Limits by an inbound's own settings: TrustTunnel over
// HTTP/2 only counts traffic while connections are open, and with an IPv6
// listen address it serves IPv6 too.
func LimitsFor(protocol, listen, upstream string) []string {
	out := []string{}
	for _, id := range Limits(protocol) {
		if id == "h3_counted_late" && upstream == "http2" {
			continue
		}
		if id == "ipv4_only" && strings.Contains(listen, ":") {
			continue
		}
		out = append(out, id)
	}
	return out
}
