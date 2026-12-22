package veiloncore

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// 1.0.15: share links of the protocols carried by the mihomo core.
//
//   - Mieru:       mierus://USER:PASS@HOST?profile=NAME&port=PORT&protocol=TCP&multiplexing=LEVEL
//   - TrustTunnel: tt://?BASE64URL(TLV…)  (tag and length are QUIC varints)
//   - ShadowQUIC has no share link; it only comes in Clash YAML.

// ErrMieruUDP is returned for Mieru links whose only transport is UDP.
var ErrMieruUDP = errors.New("mieru: only the TCP transport is supported")

func parseMieruLink(link string) (*Profile, error) {
	u, err := url.Parse(link)
	if err != nil {
		return nil, err
	}
	if u.User == nil {
		return nil, errors.New("mieru: missing username and password")
	}
	user := u.User.Username()
	pass, _ := u.User.Password()
	if user == "" || pass == "" {
		return nil, errors.New("mieru: missing username or password")
	}
	host := u.Hostname()
	if host == "" {
		return nil, errors.New("mieru: missing host")
	}
	q := u.Query()
	// Mieru links may list several port / protocol pairs (in order);
	// take the first TCP one. A port may be a range "a-b".
	ports, protos := q["port"], q["protocol"]
	port, portRange := 0, ""
	sawUDP := false
	for i, ps := range ports {
		proto := "TCP"
		if i < len(protos) && strings.TrimSpace(protos[i]) != "" {
			proto = strings.ToUpper(strings.TrimSpace(protos[i]))
		}
		if proto != "TCP" {
			sawUDP = true
			continue
		}
		ps = strings.TrimSpace(ps)
		if a, b, ok := strings.Cut(ps, "-"); ok {
			lo, e1 := strconv.Atoi(strings.TrimSpace(a))
			hi, e2 := strconv.Atoi(strings.TrimSpace(b))
			if e1 != nil || e2 != nil || lo < 1 || hi > 65535 || lo > hi {
				return nil, fmt.Errorf("mieru: bad port range %q", ps)
			}
			port, portRange = lo, fmt.Sprintf("%d-%d", lo, hi)
		} else {
			n, err := strconv.Atoi(ps)
			if err != nil || n < 1 || n > 65535 {
				return nil, fmt.Errorf("mieru: bad port %q", ps)
			}
			port = n
		}
		break
	}
	if port == 0 && u.Port() != "" {
		port, _ = strconv.Atoi(u.Port())
	}
	if port == 0 {
		if sawUDP {
			return nil, ErrMieruUDP
		}
		return nil, errors.New("mieru: missing port")
	}
	name := q.Get("profile")
	if name == "" {
		name = fragmentName(u)
	}
	p := &Profile{
		Type: TypeMieru, Name: name, Server: host, Port: port, Ports: portRange,
		Username: user, Password: pass, Multiplexing: strings.TrimSpace(q.Get("multiplexing")),
	}
	return p, nil
}

// TrustTunnel TLV tags (tt:// deep link).
const (
	ttTagVersion  = 0x00
	ttTagHostname = 0x01
	ttTagAddress  = 0x02
	ttTagUsername = 0x05
	ttTagPassword = 0x06
	ttTagCert     = 0x08
	ttTagUpstream = 0x09
	ttTagName     = 0x0C
)

// readVarint reads a QUIC variable-length integer (RFC 9000 §16).
func readVarint(b []byte) (uint64, int, error) {
	if len(b) == 0 {
		return 0, 0, errors.New("truncated varint")
	}
	n := 1 << (b[0] >> 6)
	if len(b) < n {
		return 0, 0, errors.New("truncated varint")
	}
	v := uint64(b[0] & 0x3f)
	for i := 1; i < n; i++ {
		v = v<<8 | uint64(b[i])
	}
	return v, n, nil
}

// appendVarint appends a QUIC variable-length integer (shortest form).
func appendVarint(b []byte, v uint64) []byte {
	switch {
	case v < 1<<6:
		return append(b, byte(v))
	case v < 1<<14:
		return append(b, byte(v>>8)|0x40, byte(v))
	case v < 1<<30:
		return append(b, byte(v>>24)|0x80, byte(v>>16), byte(v>>8), byte(v))
	}
	return append(b, byte(v>>56)|0xc0, byte(v>>48), byte(v>>40), byte(v>>32), byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
}

type ttField struct {
	tag uint64
	val []byte
}

func parseTTLV(b []byte) ([]ttField, error) {
	var out []ttField
	for len(b) > 0 {
		tag, n, err := readVarint(b)
		if err != nil {
			return nil, fmt.Errorf("trusttunnel: %w", err)
		}
		b = b[n:]
		l, n, err := readVarint(b)
		if err != nil {
			return nil, fmt.Errorf("trusttunnel: %w", err)
		}
		b = b[n:]
		if l > uint64(len(b)) {
			return nil, errors.New("trusttunnel: field longer than the link")
		}
		out = append(out, ttField{tag: tag, val: b[:l]})
		b = b[l:]
	}
	return out, nil
}

func decodeB64URLLoose(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimRight(s, "=")
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	// Some generators use the standard alphabet.
	return base64.RawStdEncoding.DecodeString(s)
}

func parseTTLink(link string) (*Profile, error) {
	rest := strings.TrimSpace(link[len("tt://"):])
	rest = strings.TrimPrefix(rest, "?")
	if i := strings.IndexByte(rest, '#'); i >= 0 {
		rest = rest[:i]
	}
	if rest == "" {
		return nil, errors.New("trusttunnel: empty link")
	}
	raw, err := decodeB64URLLoose(rest)
	if err != nil {
		return nil, fmt.Errorf("trusttunnel: bad base64: %w", err)
	}
	fields, err := parseTTLV(raw)
	if err != nil {
		return nil, err
	}
	p := &Profile{Type: TypeTrustTunnel}
	for _, f := range fields {
		switch f.tag {
		case ttTagVersion:
			// Format version; nothing in version 1 changes parsing.
		case ttTagHostname:
			p.SNI = string(f.val)
		case ttTagAddress:
			if p.Server != "" {
				continue // first address wins
			}
			h, ps, err := net.SplitHostPort(string(f.val))
			if err != nil {
				return nil, fmt.Errorf("trusttunnel: bad address %q", string(f.val))
			}
			n, err := strconv.Atoi(ps)
			if err != nil || n < 1 || n > 65535 {
				return nil, fmt.Errorf("trusttunnel: bad port %q", ps)
			}
			p.Server, p.Port = h, n
		case ttTagUsername:
			p.Username = string(f.val)
		case ttTagPassword:
			p.Password = string(f.val)
		case ttTagCert:
			if len(f.val) > 0 {
				p.CertDER = base64.StdEncoding.EncodeToString(f.val)
			}
		case ttTagUpstream:
			p.Quic = len(f.val) > 0 && f.val[0] == 0x02
		case ttTagName:
			p.Name = string(f.val)
		default:
			// Unknown tags are ignored (forward compatible).
		}
	}
	if p.Server == "" || p.Port == 0 {
		if p.SNI == "" {
			return nil, errors.New("trusttunnel: missing address")
		}
		return nil, errors.New("trusttunnel: missing address")
	}
	if p.Username == "" || p.Password == "" {
		return nil, errors.New("trusttunnel: missing username or password")
	}
	return p, nil
}

func mieruLink(p *Profile) string {
	q := url.Values{}
	if p.Name != "" {
		q.Set("profile", p.Name)
	}
	port := strconv.Itoa(p.Port)
	if p.Ports != "" {
		port = p.Ports
	}
	q.Set("port", port)
	q.Set("protocol", "TCP")
	if p.Multiplexing != "" {
		q.Set("multiplexing", p.Multiplexing)
	}
	return "mierus://" + url.UserPassword(p.Username, p.Password).String() + "@" + hostOnly(p.Server) + "?" + q.Encode()
}

func hostOnly(h string) string {
	h = strings.Trim(h, "[]")
	if strings.Contains(h, ":") {
		return "[" + h + "]"
	}
	return h
}

func ttLink(p *Profile) string {
	var b []byte
	put := func(tag int, v []byte) {
		b = appendVarint(b, uint64(tag))
		b = appendVarint(b, uint64(len(v)))
		b = append(b, v...)
	}
	host := p.SNI
	if host == "" {
		host = strings.Trim(p.Server, "[]")
	}
	put(ttTagVersion, appendVarint(nil, 1))
	put(ttTagHostname, []byte(host))
	put(ttTagAddress, []byte(hostPort(strings.Trim(p.Server, "[]"), p.Port)))
	put(ttTagUsername, []byte(p.Username))
	put(ttTagPassword, []byte(p.Password))
	if der, err := base64.StdEncoding.DecodeString(p.CertDER); err == nil && len(der) > 0 {
		put(ttTagCert, der)
	}
	if p.Quic {
		put(ttTagUpstream, []byte{0x02})
	} else {
		put(ttTagUpstream, []byte{0x01})
	}
	if p.Name != "" {
		put(ttTagName, []byte(p.Name))
	}
	return "tt://?" + base64.RawURLEncoding.EncodeToString(b)
}

// profileFromClashMihomo maps the Clash entries of the mihomo-only types.
// nil = not one of them (or incomplete).
func profileFromClashMihomo(c jm) *Profile {
	p := &Profile{Name: ys(c, "name"), Server: ys(c, "server"), Port: yi(c, "port"),
		Username: ys(c, "username"), Password: ys(c, "password")}
	if v, ok := c["udp"].(bool); ok && !v {
		p.NoUDP = true
	}
	switch ys(c, "type") {
	case "mieru":
		if t := strings.ToUpper(ys(c, "transport")); t != "" && t != "TCP" {
			return nil // UDP transport not supported
		}
		p.Type, p.Multiplexing = TypeMieru, ys(c, "multiplexing")
		p.Ports = ys(c, "port-range")
		if p.Port == 0 && p.Ports != "" {
			if a, _, ok := strings.Cut(p.Ports, "-"); ok {
				p.Port, _ = strconv.Atoi(strings.TrimSpace(a))
			}
		}
	case "shadowquic":
		p.Type, p.SNI, p.Congestion = TypeShadowQUIC, ys(c, "sni"), ys(c, "congestion-controller")
		if p.Congestion == "" {
			p.Congestion = ys(c, "congestion-control")
		}
		p.Insecure = yb(c, "skip-cert-verify")
	case "trusttunnel":
		p.Type, p.SNI, p.Quic = TypeTrustTunnel, ys(c, "sni"), yb(c, "quic")
		p.Insecure = yb(c, "skip-cert-verify")
		if fp := strings.ReplaceAll(strings.TrimSpace(ys(c, "fingerprint")), ":", ""); len(fp) == 64 {
			p.PinSHA256 = strings.ToLower(fp)
		}
	default:
		return nil
	}
	if al, ok := c["alpn"].([]any); ok {
		for _, x := range al {
			p.ALPN = append(p.ALPN, fmt.Sprint(x))
		}
	}
	if p.Server == "" || p.Port == 0 || p.Username == "" || p.Password == "" {
		return nil
	}
	return p
}

// mihomoKey identifies a mihomo-type server across formats (share link vs
// Clash), whose other fields differ (certificate vs fingerprint, name…).
func mihomoKey(p *Profile) string {
	switch p.Type {
	case TypeMieru, TypeShadowQUIC, TypeTrustTunnel:
		return p.Type + "|" + strings.ToLower(strings.Trim(p.Server, "[]")) + "|" + strconv.Itoa(p.Port) + "|" + p.Username
	}
	return ""
}
