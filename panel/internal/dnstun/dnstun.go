// Package dnstun helps an admin set up a DNS tunnel inbound: the DNS
// records to add, a live check of them through public resolvers, the state
// of the DNS port on this server, and (when systemd-resolved's stub
// listener is in the way) switching that stub off without breaking the
// server's own name resolution.
package dnstun

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// Record is one DNS record the admin adds at the domain's DNS host.
type Record struct {
	// ID names the record for the check ("ns_a", "ns_aaaa", "ns").
	ID    string `json:"id"`
	Type  string `json:"type"`
	Name  string `json:"name"`
	Value string `json:"value"`
	// ProxyOff: the record must not be proxied by the DNS host (on
	// Cloudflare: the grey cloud, "DNS only").
	ProxyOff bool `json:"proxy_off"`
	// Shared names another DNS tunnel inbound that uses the same
	// name-server host: this record is already needed (and added) for it,
	// so it is not added again.
	Shared string `json:"shared,omitempty"`
}

// Records returns the records for a tunnel domain: the name-server host's
// A (and AAAA when the server has IPv6) pointing at the server, and the NS
// record that delegates the tunnel domain to that host.
func Records(domain, nsHost, ipv4, ipv6 string) []Record {
	var out []Record
	if ipv4 != "" {
		out = append(out, Record{ID: "ns_a", Type: "A", Name: nsHost, Value: ipv4, ProxyOff: true})
	}
	if ipv6 != "" {
		out = append(out, Record{ID: "ns_aaaa", Type: "AAAA", Name: nsHost, Value: ipv6, ProxyOff: true})
	}
	out = append(out, Record{ID: "ns", Type: "NS", Name: domain, Value: nsHost})
	return out
}

// Resolvers are the public resolvers the check asks.
var Resolvers = []string{"1.1.1.1:53", "8.8.8.8:53"}

// CheckItem is the result of one check.
type CheckItem struct {
	ID string `json:"id"`
	OK bool   `json:"ok"`
	// Found lists what the resolvers returned (addresses, name servers).
	Found []string `json:"found"`
	// Note explains a failure in a word the UI translates: "missing",
	// "wrong_value", "proxied", "no_parent", "not_listening", "no_answer",
	// "error".
	Note   string `json:"note,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// CheckInput is what the check needs.
type CheckInput struct {
	Domain, NSHost, IPv4, IPv6 string
	// Seen returns when the server's DNS router last received a query for
	// the domain (nil: the reach check is skipped).
	Seen func(domain string) time.Time
	// Listening reports whether the router listens (nil = unknown).
	Listening bool
}

// Exchanger sends one DNS query to a server (tests replace it).
var Exchanger = exchange

// Check verifies the records through public resolvers and, when the
// router listens, that a query for the tunnel domain reaches this server.
func Check(ctx context.Context, in CheckInput) []CheckItem {
	var out []CheckItem
	addr := func(id string, t dnsmessage.Type, want string) {
		it := CheckItem{ID: id, Found: []string{}}
		found := map[string]bool{}
		var lastErr error
		for _, r := range Resolvers {
			ans, _, err := query(ctx, r, in.NSHost, t, true)
			if err != nil {
				lastErr = err
				continue
			}
			for _, a := range ans {
				found[a] = true
			}
		}
		it.Found = sortedKeys(found)
		switch {
		case found[want]:
			it.OK = true
		case len(found) == 0 && lastErr != nil:
			it.Note, it.Detail = "error", lastErr.Error()
		case len(found) == 0:
			it.Note = "missing"
		case anyProxied(it.Found):
			it.Note = "proxied"
		default:
			it.Note = "wrong_value"
		}
		out = append(out, it)
	}
	if in.IPv4 != "" {
		addr("ns_a", dnsmessage.TypeA, in.IPv4)
	}
	if in.IPv6 != "" {
		addr("ns_aaaa", dnsmessage.TypeAAAA, canonIP(in.IPv6))
	}
	out = append(out, checkDelegation(ctx, in.Domain, in.NSHost))
	if in.Seen != nil {
		it := CheckItem{ID: "reach", Found: []string{}}
		if !in.Listening {
			it.Note = "not_listening"
		} else {
			start := time.Now()
			b := make([]byte, 6)
			_, _ = rand.Read(b)
			name := "chk" + hex.EncodeToString(b) + "." + in.Domain
			for _, r := range Resolvers {
				_, _, _ = query(ctx, r, name, dnsmessage.TypeTXT, true)
				if in.Seen(in.Domain).After(start) {
					it.Found = append(it.Found, r)
				}
			}
			it.OK = in.Seen(in.Domain).After(start)
			if !it.OK {
				it.Note = "no_answer"
			}
		}
		out = append(out, it)
	}
	return out
}

// checkDelegation asks the parent zone's own name servers (not a cache)
// which name servers the tunnel domain is delegated to.
func checkDelegation(ctx context.Context, domain, nsHost string) CheckItem {
	it := CheckItem{ID: "ns", Found: []string{}}
	zone, servers := parentZone(ctx, domain)
	if len(servers) == 0 {
		it.Note = "no_parent"
		return it
	}
	found := map[string]bool{}
	var lastErr error
	for _, s := range servers {
		ips, _, err := query(ctx, Resolvers[0], s, dnsmessage.TypeA, true)
		if err != nil || len(ips) == 0 {
			lastErr = err
			continue
		}
		ans, auth, err := query(ctx, net.JoinHostPort(ips[0], "53"), domain, dnsmessage.TypeNS, false)
		if err != nil {
			lastErr = err
			continue
		}
		for _, n := range append(ans, auth...) {
			found[n] = true
		}
		if len(found) > 0 {
			break
		}
	}
	it.Found = sortedKeys(found)
	switch {
	case found[nsHost]:
		it.OK = true
	case len(found) == 0 && lastErr != nil:
		it.Note, it.Detail = "error", lastErr.Error()
	case len(found) == 0:
		it.Note = "missing"
	default:
		it.Note = "wrong_value"
	}
	if zone != "" && !it.OK && it.Detail == "" {
		it.Detail = zone
	}
	return it
}

// parentZone finds the closest enclosing zone of domain that has name
// servers, and their names.
func parentZone(ctx context.Context, domain string) (string, []string) {
	d := domain
	for {
		_, rest, ok := strings.Cut(d, ".")
		if !ok || !strings.Contains(rest, ".") {
			return "", nil // reached a top-level domain: nothing to ask
		}
		d = rest
		for _, r := range Resolvers {
			ans, _, err := query(ctx, r, d, dnsmessage.TypeNS, true)
			if err == nil && len(ans) > 0 {
				return d, ans
			}
		}
	}
}

// query asks server for name/type and returns the answer section's values
// (addresses or names) and the authority section's NS names.
func query(ctx context.Context, server, name string, t dnsmessage.Type, rd bool) ([]string, []string, error) {
	return queryWith(ctx, Exchanger, server, name, t, rd)
}

func queryWith(ctx context.Context, ex func(context.Context, string, []byte) ([]byte, error), server, name string, t dnsmessage.Type, rd bool) ([]string, []string, error) {
	n, err := dnsmessage.NewName(strings.TrimSuffix(name, ".") + ".")
	if err != nil {
		return nil, nil, err
	}
	var idb [2]byte
	_, _ = rand.Read(idb[:])
	msg := dnsmessage.Message{Header: dnsmessage.Header{ID: uint16(idb[0])<<8 | uint16(idb[1]), RecursionDesired: rd},
		Questions: []dnsmessage.Question{{Name: n, Type: t, Class: dnsmessage.ClassINET}}}
	b, err := msg.Pack()
	if err != nil {
		return nil, nil, err
	}
	resp, err := ex(ctx, server, b)
	if err != nil {
		return nil, nil, err
	}
	var m dnsmessage.Message
	if err := m.Unpack(resp); err != nil {
		return nil, nil, err
	}
	if m.Header.ID != msg.Header.ID {
		return nil, nil, errors.New("answer does not match the query")
	}
	if m.Header.RCode != dnsmessage.RCodeSuccess && m.Header.RCode != dnsmessage.RCodeNameError {
		return nil, nil, fmt.Errorf("%s", strings.TrimPrefix(m.Header.RCode.String(), "RCode"))
	}
	var ans, auth []string
	owner := strings.ToLower(n.String())
	for _, a := range m.Answers {
		if v := rrValue(a); v != "" && a.Header.Type == t && (t != dnsmessage.TypeNS || strings.ToLower(a.Header.Name.String()) == owner) {
			ans = append(ans, v)
		}
	}
	for _, a := range m.Authorities {
		// A referral: NS records owned by the name asked for.
		if a.Header.Type == dnsmessage.TypeNS && strings.ToLower(a.Header.Name.String()) == owner {
			auth = append(auth, rrValue(a))
		}
	}
	return ans, auth, nil
}

func rrValue(r dnsmessage.Resource) string {
	switch b := r.Body.(type) {
	case *dnsmessage.AResource:
		return net.IP(b.A[:]).String()
	case *dnsmessage.AAAAResource:
		return net.IP(b.AAAA[:]).String()
	case *dnsmessage.NSResource:
		return strings.TrimSuffix(strings.ToLower(b.NS.String()), ".")
	case *dnsmessage.CNAMEResource:
		return strings.TrimSuffix(strings.ToLower(b.CNAME.String()), ".")
	case *dnsmessage.TXTResource:
		return strings.Join(b.TXT, "")
	}
	return ""
}

// exchange sends a query over UDP (TCP when the answer is truncated).
func exchange(ctx context.Context, server string, q []byte) ([]byte, error) {
	return exchangeT(ctx, server, q, 4*time.Second)
}

func exchangeT(ctx context.Context, server string, q []byte, wait time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	var d net.Dialer
	c, err := d.DialContext(ctx, "udp", server)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	dl, _ := ctx.Deadline()
	_ = c.SetDeadline(dl)
	if _, err := c.Write(q); err != nil {
		return nil, err
	}
	buf := make([]byte, 4096)
	n, err := c.Read(buf)
	if err != nil {
		return nil, err
	}
	var p dnsmessage.Parser
	if h, err := p.Start(buf[:n]); err == nil && h.Truncated {
		tc, err := d.DialContext(ctx, "tcp", server)
		if err != nil {
			return buf[:n], nil
		}
		defer tc.Close()
		_ = tc.SetDeadline(dl)
		if _, err := tc.Write(append([]byte{byte(len(q) >> 8), byte(len(q))}, q...)); err != nil {
			return buf[:n], nil
		}
		var lb [2]byte
		if _, err := ioReadFull(tc, lb[:]); err != nil {
			return buf[:n], nil
		}
		out := make([]byte, int(lb[0])<<8|int(lb[1]))
		if _, err := ioReadFull(tc, out); err != nil {
			return buf[:n], nil
		}
		return out, nil
	}
	return buf[:n], nil
}

func ioReadFull(c net.Conn, b []byte) (int, error) {
	n := 0
	for n < len(b) {
		m, err := c.Read(b[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func canonIP(s string) string {
	if p := net.ParseIP(s); p != nil {
		return p.String()
	}
	return s
}

// cloudflareNets are Cloudflare's proxy ranges: an A record that answers
// with one of them has the proxy switched on (orange cloud).
var cloudflareNets = func() []*net.IPNet {
	var out []*net.IPNet
	for _, c := range []string{"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18",
		"108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17", "162.158.0.0/15",
		"104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22", "2400:cb00::/32", "2606:4700::/32",
		"2803:f800::/32", "2405:b500::/32", "2405:8100::/32", "2a06:98c0::/29", "2c0f:f248::/32"} {
		_, n, _ := net.ParseCIDR(c)
		out = append(out, n)
	}
	return out
}()

func anyProxied(ips []string) bool {
	for _, s := range ips {
		ip := net.ParseIP(s)
		for _, n := range cloudflareNets {
			if ip != nil && n.Contains(ip) {
				return true
			}
		}
	}
	return false
}
