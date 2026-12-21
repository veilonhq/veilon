package inbounds

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/veilonhq/veilon/panel/internal/db"
)

// DNS tunnels: the client puts its data in DNS queries for names under a
// tunnel domain (t.example.com) and sends them to an ordinary public
// resolver, which forwards them to the domain's name server: this server.
// The domain is delegated with an NS record to a name-server host
// (ns.example.com) whose A/AAAA record points at the server. Every DNS
// tunnel inbound of one server shares port 53; Veilon's DNS router there
// hands each query to the tunnel server of its domain (on loopback).
//
// Inside the tunnel the client speaks SOCKS5 with a username and password
// (the user's own login, as in the share link). Veilon's gate checks the
// user belongs to the inbound and hands the connection to Xray's loopback
// bridge, so traffic is routed and counted per user. The client's own IP
// is never seen (the resolver asks on its behalf), so IP limits and the IP
// log do not apply.

// DNSTunnelKeys reports whether the protocol uses a Noise (Curve25519) key
// pair (dnstt, NoizDNS and VayDNS; Slipstream uses a TLS certificate).
func DNSTunnelKeys(protocol string) bool {
	return protocol == DNSTT || protocol == NoizDNS || protocol == VayDNS
}

// IsDNSTunnel reports whether the protocol is a DNS tunnel.
func IsDNSTunnel(protocol string) bool {
	return protocol == DNSTT || protocol == NoizDNS || protocol == Slipstream || protocol == VayDNS
}

// DNSTunnelDefaultPort is where resolvers send their queries.
const DNSTunnelDefaultPort = 53

// VayDNSRecordTypes are the DNS record types VayDNS can carry data in.
var VayDNSRecordTypes = []string{"txt", "null", "cname", "a", "aaaa", "mx", "ns", "srv", "caa"}

// DNSResolverDefault is the resolver list share links start with (the
// client apps can scan for others that work on the user's network).
var DNSResolverDefault = []string{"8.8.8.8:53", "1.1.1.1:53"}

// GenerateNoiseKeys returns a new dnstt-style key pair: the 32-byte
// Curve25519 private and public keys as 64 hex digits.
func GenerateNoiseKeys() (priv, pub string, err error) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return hex.EncodeToString(k.Bytes()), hex.EncodeToString(k.PublicKey().Bytes()), nil
}

// NoisePublicKey derives the public key of a hex private key.
func NoisePublicKey(priv string) (string, error) {
	b, err := hex.DecodeString(strings.TrimSpace(priv))
	if err != nil || len(b) != 32 {
		return "", fmt.Errorf("private key must be 64 hex digits")
	}
	k, err := ecdh.X25519().NewPrivateKey(b)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(k.PublicKey().Bytes()), nil
}

// NormalizeDomain lower-cases a domain and drops a trailing dot.
func NormalizeDomain(d string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(d)), ".")
}

// ParentDomain returns the domain without its first label ("" when the
// domain has fewer than three labels).
func ParentDomain(d string) string {
	_, rest, ok := strings.Cut(d, ".")
	if !ok || !strings.Contains(rest, ".") {
		return ""
	}
	return rest
}

// SuggestNSHost returns the name-server host suggested for a tunnel
// domain: ns.<parent> (t.example.com -> ns.example.com).
func SuggestNSHost(domain string) string {
	p := ParentDomain(NormalizeDomain(domain))
	if p == "" {
		return ""
	}
	return "ns." + p
}

// DNSShortLabels are the short first labels suggested for a new tunnel
// domain, in order (a short name leaves more room for data in a query).
var DNSShortLabels = []string{"t", "n", "s", "v", "d", "x", "a", "b", "c", "e", "f", "g", "h", "k", "m", "p", "q", "r", "u", "w", "y", "z"}

// SuggestDNSDomain returns a short free subdomain of parent (t.<parent>,
// n.<parent>, ...) that overlaps none of the taken tunnel domains and is
// not the name-server host nsHost ("" when none is free).
func SuggestDNSDomain(parent string, taken []string, nsHost string) string {
	parent = NormalizeDomain(parent)
	if parent == "" {
		return ""
	}
next:
	for _, l := range DNSShortLabels {
		d := l + "." + parent
		if d == nsHost || InDomain(nsHost, d) {
			continue
		}
		for _, t := range taken {
			if t != "" && (InDomain(d, t) || InDomain(t, d)) {
				continue next
			}
		}
		return d
	}
	return ""
}

// InDomain reports whether name is domain or below it.
func InDomain(name, domain string) bool {
	return name == domain || strings.HasSuffix(name, "."+domain)
}

// normalizeDNSTunnel validates the settings of a DNS tunnel inbound.
func normalizeDNSTunnel(v *View, src Settings, s *Settings) error {
	s.Domain = NormalizeDomain(src.Domain)
	if s.Domain == "" {
		return verr("settings.domain is required: the tunnel domain you delegate to this server, e.g. t.example.com")
	}
	if !hostRe.MatchString(s.Domain) || ParentDomain(s.Domain) == "" {
		return verr("settings.domain must be a subdomain of a domain you own, e.g. t.example.com")
	}
	// Every byte of the name leaves less room for data in each query.
	if len(s.Domain) > 100 {
		return verr("settings.domain is too long (max 100 characters; a short one carries more data)")
	}
	s.NSHost = NormalizeDomain(src.NSHost)
	if s.NSHost == "" {
		s.NSHost = SuggestNSHost(s.Domain)
	}
	if !hostRe.MatchString(s.NSHost) {
		return verr("settings.ns_host must be a host name, e.g. ns.example.com")
	}
	if InDomain(s.NSHost, s.Domain) {
		return verr("settings.ns_host must be outside the tunnel domain (e.g. ns.example.com for t.example.com)")
	}
	if DNSTunnelKeys(v.Protocol) {
		s.PrivateKey = strings.ToLower(strings.TrimSpace(src.PrivateKey))
		if s.PrivateKey == "" {
			var err error
			if s.PrivateKey, _, err = GenerateNoiseKeys(); err != nil {
				return err
			}
		}
		pub, err := NoisePublicKey(s.PrivateKey)
		if err != nil {
			return verr("settings.private_key: %v", err)
		}
		s.PublicKey = pub
		s.MTU = src.MTU
		if s.MTU == 0 {
			s.MTU = 1232
		}
		if s.MTU < 256 || s.MTU > 4096 {
			return verr("settings.mtu must be 256-4096 (the largest DNS response; 1232 suits most resolvers)")
		}
	}
	if v.Protocol == VayDNS {
		s.RecordType = strings.ToLower(strings.TrimSpace(src.RecordType))
		if s.RecordType == "" {
			s.RecordType = "txt"
		}
		if !in(s.RecordType, VayDNSRecordTypes) {
			return verr("settings.record_type must be one of %s", strings.Join(VayDNSRecordTypes, ", "))
		}
	}
	for _, r := range src.Resolvers {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		host, port, err := net.SplitHostPort(r)
		if err != nil {
			host, port = r, "53"
		}
		p, err := strconv.Atoi(port)
		// IPv4 only: the SlipNet profile's resolver list has no room for
		// IPv6 addresses.
		if ip := net.ParseIP(host); ip == nil || ip.To4() == nil || err != nil || p < 1 || p > 65535 {
			return verr("settings.resolvers: %q must be an IPv4 address with an optional port, e.g. 8.8.8.8:53", r)
		}
		s.Resolvers = append(s.Resolvers, net.JoinHostPort(host, strconv.Itoa(p)))
	}
	if len(s.Resolvers) > 16 {
		return verr("settings.resolvers: at most 16")
	}
	if len(s.Resolvers) == 0 {
		s.Resolvers = append([]string(nil), DNSResolverDefault...)
	}
	return nil
}

// checkDNSDomain rejects a tunnel domain that another DNS tunnel inbound
// already serves, or that lies inside or above one (the DNS router could
// not tell their queries apart), and a name-server host inside one.
func (s *Service) checkDNSDomain(v *View) error {
	var rows []db.Inbound
	s.DB.Where("id <> ? AND protocol IN ?", v.ID, []string{DNSTT, NoizDNS, Slipstream, VayDNS}).Find(&rows)
	for i := range rows {
		o := FromModel(&rows[i])
		d := o.Settings.Domain
		if d == "" {
			continue
		}
		if InDomain(v.Settings.Domain, d) || InDomain(d, v.Settings.Domain) {
			return &ConflictError{Field: "domain", Other: o.Remark,
				Msg: fmt.Sprintf("tunnel domain %s overlaps %s of inbound %q; each DNS tunnel needs its own domain", v.Settings.Domain, d, o.Remark)}
		}
		if InDomain(v.Settings.NSHost, d) {
			return verr("settings.ns_host %s is inside the tunnel domain of inbound %q", v.Settings.NSHost, o.Remark)
		}
	}
	return nil
}

// sharesDNSPort reports whether two inbounds may share a port: DNS tunnels
// share port 53 through the DNS router.
func sharesDNSPort(a, b string) bool { return IsDNSTunnel(a) && IsDNSTunnel(b) }
