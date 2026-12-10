package guard

import (
	"net"
	"strings"
)

// Addresses the IP guard never counts or bans: loopback and unspecified
// addresses, and the panel's own servers (the main server, the nodes and
// the ends of tunnels). An inbound served through a tunnel that cannot pass
// the clients' real IP sees the tunnel's address for every client; counting
// it would put all of them under one IP, and banning it would cut the
// tunnel. Those inbounds are left out of IP limits and the IP log.

// alwaysProtected reports loopback and unspecified addresses.
func alwaysProtected(ip string) bool {
	p := net.ParseIP(strings.Trim(ip, "[]"))
	if p == nil {
		return false
	}
	return p.IsLoopback() || p.IsUnspecified()
}

// normIP returns the canonical text form of ip ("" when it is not one).
func normIP(ip string) string {
	p := net.ParseIP(strings.Trim(ip, "[]"))
	if p == nil {
		return ""
	}
	if v4 := p.To4(); v4 != nil {
		p = v4
	}
	return p.String()
}

// SetProtected replaces the server addresses that are never counted or
// banned (loopback is always protected).
func (g *Guard) SetProtected(ips []string) {
	m := make(map[string]bool, len(ips))
	for _, ip := range ips {
		if n := normIP(ip); n != "" {
			m[n] = true
		}
	}
	g.mu.Lock()
	g.protected = m
	g.mu.Unlock()
}

// Protected reports whether ip is never counted or banned.
func (g *Guard) Protected(ip string) bool {
	if alwaysProtected(ip) {
		return true
	}
	n := normIP(ip)
	g.mu.Lock()
	defer g.mu.Unlock()
	return n != "" && g.protected[n]
}

// LocalIPs lists this host's interface addresses.
func LocalIPs() []string {
	var out []string
	as, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	for _, a := range as {
		if n, ok := a.(*net.IPNet); ok {
			out = append(out, n.IP.String())
		}
	}
	return out
}
