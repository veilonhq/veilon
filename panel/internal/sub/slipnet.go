package sub

import (
	"encoding/base64"
	"net"
	"strings"

	"github.com/veilonhq/veilon/panel/internal/inbounds"
)

// SlipNetLink renders a DNS tunnel as a slipnet:// profile, the format the
// SlipNet app (Android) and its command-line client import: "slipnet://"
// and the standard base64 of a "|"-separated field list (profile version
// 22, 60 fields; the field order is the app's ConfigImporter). The SOCKS5
// login inside the tunnel is the user's own.
func SlipNetLink(p *Proxy) string {
	f := make([]string, 60)
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	typ := map[string]string{inbounds.DNSTT: "dnstt", inbounds.NoizDNS: "sayedns", inbounds.Slipstream: "ss", inbounds.VayDNS: "vaydns"}[p.Protocol]
	var rs []string
	for _, r := range p.Resolvers {
		host, port, err := net.SplitHostPort(r)
		if err != nil {
			host, port = r, "53"
		}
		rs = append(rs, host+":"+port+":0")
	}
	if len(rs) == 0 {
		rs = []string{"8.8.8.8:53:0"}
	}
	name := strings.ReplaceAll(p.Name, "|", " ")
	copy(f, []string{
		"22",                            // 0 version
		typ,                             // 1 tunnel type
		name,                            // 2 profile name
		p.Domain,                        // 3 tunnel domain
		strings.Join(rs, ","),           // 4 resolvers host:port:auth
		"0",                             // 5 authoritative mode off (through resolvers)
		"5000",                          // 6 keep-alive ms
		"bbr",                           // 7 congestion control (Slipstream)
		"1080",                          // 8 local SOCKS port on the phone
		"127.0.0.1",                     // 9 local SOCKS host
		"0",                             // 10 GSO
		p.PublicKey,                     // 11 Noise public key (hex)
		p.Username,                      // 12 SOCKS5 username inside the tunnel
		p.Password,                      // 13 SOCKS5 password
		"0", "", "", "22", "0", "", "0", // 14-20 SSH chaining off
		"",                                    // 21 DoH URL
		"udp",                                 // 22 DNS transport
		"password", b64(""), b64(""), b64(""), // 23-26 SSH key fields, Tor bridges
		"0",                // 27 dnstt authoritative
		"443", "", b64(""), // 28-30 NaiveProxy (unused)
		"0", "", "0", "0", "", // 31-35 lock, expiry, sharing, device
		"0", "", // 36-37 hidden resolvers
		"0", "0", "1080", // 38 NoizDNS stealth, 39 payload size, 40 SOCKS5 server port
		"0", "txt", "101", "0", "0", "0", "0", "0", "0", // 41-49 VayDNS
		"0", "", "", "8080", "", "0", "/", "1", "", // 50-58 SSH over TLS / proxy / WebSocket
		b64(""), // 59 SSH payload
	})
	if p.Protocol == inbounds.VayDNS {
		rt := p.RecordType
		if rt == "" {
			rt = "txt"
		}
		// The server's defaults: 2-byte client IDs, 10 s idle, 2 s keep-alive.
		f[42], f[45], f[46], f[49] = rt, "10", "2", "2"
	}
	return "slipnet://" + b64(strings.Join(f, "|"))
}
