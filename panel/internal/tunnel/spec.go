// Package tunnel runs one end of a server-to-server tunnel. The panel keeps
// the tunnels (package tunnels); every server taking part (the main server
// or a node) gets the Side it plays and this package renders it into the
// upstream tool's config (Backhaul, Rathole, GOST, Xray reverse, frp,
// Chisel, Hysteria 2, TUIC through sing-box, KCP through GOST, udp2raw)
// or runs Veilon's own SSH tunnel, runs the tool as a child process, answers the health probe on the exit side and
// measures it on the entry side.
//
// The entry server is where clients connect (usually the server in Iran);
// the exit server is where their traffic goes on (usually abroad). Every
// forward listens on the entry server and reaches Target:TargetPort as seen
// from the exit server.
package tunnel

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"strings"
)

// Protocols.
const (
	Backhaul = "backhaul"
	Rathole  = "rathole"
	GOST     = "gost"
	XrayRev  = "xray_reverse"
	FRP      = "frp"
	Chisel   = "chisel"
	Hy2      = "hysteria2"
	TUIC     = "tuic"
	KCP      = "kcptun"
	UDP2Raw  = "udp2raw"
	SSH      = "ssh"
)

// Protocols lists the supported protocols in display order.
var Protocols = []string{Backhaul, Rathole, GOST, XrayRev, FRP, Chisel, Hy2, TUIC, KCP, UDP2Raw, SSH}

// MoreProtocols came after the first four (v0.3.18): a node runs them only
// when its agent announces CapTunnelMore.
var MoreProtocols = []string{FRP, Chisel, Hy2, TUIC, KCP, UDP2Raw, SSH}

// CapTunnelMore is the node agent capability for MoreProtocols.
const CapTunnelMore = "tunnel_more"

// IsMore reports whether a protocol is one of MoreProtocols.
func IsMore(protocol string) bool {
	for _, p := range MoreProtocols {
		if p == protocol {
			return true
		}
	}
	return false
}

// Roles.
const (
	RoleEntry = "entry"
	RoleExit  = "exit"
)

// Forward is one forwarded port: Listen on the entry server goes to
// Target:TargetPort as reached from the exit server.
type Forward struct {
	Listen     int    `json:"listen"`
	Target     string `json:"target"`
	TargetPort int    `json:"target_port"`
	Proto      string `json:"proto"` // tcp | udp
	// InboundID is set on forwards the panel adds for an inbound served
	// through the tunnel (read-only for admins).
	InboundID int64 `json:"inbound_id,omitempty"`
	// RealIP: the client's address is passed to the target as a PROXY
	// protocol v2 header (tcp forwards of inbounds that accept it; set by
	// the panel, see proxyproto.go).
	RealIP bool `json:"real_ip,omitempty"`

	// innerPort is where the tool takes this forward on 127.0.0.1 when a
	// shim holds Listen (set while rendering).
	innerPort int
}

// Options are a tunnel's protocol settings, secrets included. Only the
// fields of its protocol are used.
type Options struct {
	// Backhaul: tcp | tcpmux | ws | wsmux | wss | wssmux | udp.
	// Rathole: noise | tcp. GOST: tls | mtls | wss | tcp (relay).
	// Xray reverse: reality | tls | none.
	Transport string `json:"transport,omitempty"`
	// Mode is GOST's: relay (encrypted relay, default) or forward (plain
	// port forward from the entry to the exit's public address).
	Mode string `json:"mode,omitempty"`
	// Token: Backhaul and Rathole token, GOST relay password, Xray UUID.
	Token string `json:"token,omitempty"`
	// User is GOST's relay username.
	User string `json:"user,omitempty"`
	// Rathole noise keys (base64 X25519).
	NoisePrivate string `json:"noise_private,omitempty"`
	NoisePublic  string `json:"noise_public,omitempty"`
	// TLS certificate (PEM) for GOST, Backhaul wss and Xray tls; the
	// dialing side pins it.
	CertPEM string `json:"cert_pem,omitempty"`
	KeyPEM  string `json:"key_pem,omitempty"`
	// CertSHA256 is the hex SHA-256 of the certificate (DER).
	CertSHA256 string `json:"cert_sha256,omitempty"`
	// Xray Reality.
	RealityPrivate string `json:"reality_private,omitempty"`
	RealityPublic  string `json:"reality_public,omitempty"`
	ShortID        string `json:"short_id,omitempty"`
	SNI            string `json:"sni,omitempty"`
	// Pool is the number of connections kept open in advance (Backhaul
	// connection_pool, default 8).
	Pool int `json:"pool,omitempty"`
	// MuxCon is Backhaul's mux concurrency (mux transports, default 8).
	MuxCon int `json:"mux_con,omitempty"`
	// NoDelay sets TCP_NODELAY (Backhaul, Rathole).
	NoDelay *bool `json:"nodelay,omitempty"`
	// ProbeSecret keys the health probe (HMAC).
	ProbeSecret string `json:"probe_secret,omitempty"`
	// Obfs is the Hysteria 2 salamander password (transport salamander).
	Obfs string `json:"obfs,omitempty"`
	// SSH tunnel keys (ed25519, base64 seed; public in authorized_keys
	// form): the exit's host key and the entry's client key.
	SSHHostKey   string `json:"ssh_host_key,omitempty"`
	SSHHostPub   string `json:"ssh_host_pub,omitempty"`
	SSHClientKey string `json:"ssh_client_key,omitempty"`
	SSHClientPub string `json:"ssh_client_pub,omitempty"`
	// ChiselKey is the Chisel server's key seed; ChiselFP its fingerprint.
	ChiselKey string `json:"chisel_key,omitempty"`
	ChiselFP  string `json:"chisel_fp,omitempty"`
	// Restarts counts the admin's restarts of the tunnel: a new value
	// changes both sides, so both ends start again (POST
	// /tunnels/{id}/restart). Agents older than this field ignore it.
	Restarts int64 `json:"restarts,omitempty"`
}

// Side is what one server runs for one tunnel.
type Side struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Role     string `json:"role"`
	// Peer is the other server's address (host name or IP), dialed by the
	// side that connects.
	Peer string `json:"peer"`
	// Self is this server's own address as the peer dials it. A UDP
	// (KCP) listener binds to it when it is one of this host's IPs, so the
	// replies leave from the address the peer dialed (kcp-go answers from
	// whatever address the route picks, which a host with more than one IP
	// gets wrong).
	Self string `json:"self,omitempty"`
	// ControlPort is the tunnel's own port, listened on by the server
	// side of the protocol.
	ControlPort int `json:"control_port"`
	// ProbePort carries the health probe: the exit answers it on
	// 127.0.0.1 (the public address for GOST forward), the entry forwards
	// 127.0.0.1:ProbePort to it through the tunnel.
	ProbePort int       `json:"probe_port"`
	Forwards  []Forward `json:"forwards"`
	Options   Options   `json:"options"`
}

// Push is the body of PUT /v1/tunnels.
type Push struct {
	Hash  string          `json:"hash"`
	Sides json.RawMessage `json:"sides"`
}

// Status is the live state of one side.
type Status struct {
	ID      int64  `json:"id"`
	Role    string `json:"role"`
	Running bool   `json:"running"`
	Error   string `json:"error,omitempty"`
	// Up, LatencyMS and Probe* come from the entry side's probe through the
	// tunnel (the exit side leaves them empty).
	Up        bool   `json:"up"`
	LatencyMS int64  `json:"latency_ms"`
	ProbeErr  string `json:"probe_error,omitempty"`
	CheckedAt string `json:"checked_at,omitempty"`
	// Version is the tool's version string, when known.
	Version string `json:"version,omitempty"`
	// Counted: the entry side counts its forwards' traffic; CountErr says
	// why not (nft missing or not permitted).
	Counted  bool   `json:"counted,omitempty"`
	CountErr string `json:"count_error,omitempty"`
}

// ListensOn reports the ports a side listens on (control, forwards and
// probe) for its server's port checks: on the entry, the forwards and
// probe; plus the control port on whichever side is the protocol's server.
func ListensOn(protocol, role, mode string, control, probe int, fwds []Forward) []int {
	var out []int
	if ControlOn(protocol, mode) == role && control > 0 {
		out = append(out, control)
	}
	if probe > 0 {
		out = append(out, probe)
	}
	if role == RoleEntry {
		for _, f := range fwds {
			out = append(out, f.Listen)
		}
	}
	return out
}

// ControlOn says which side listens on the control port ("" = none).
func ControlOn(protocol, mode string) string {
	switch protocol {
	case Backhaul, Rathole, XrayRev, FRP:
		return RoleEntry // the exit dials in (reverse tunnel)
	case GOST:
		if mode == "forward" {
			return ""
		}
		return RoleExit
	case Chisel, Hy2, TUIC, KCP, UDP2Raw, SSH:
		return RoleExit
	}
	return ""
}

// Transports lists the allowed transports per protocol (first = default).
func Transports(protocol string) []string {
	switch protocol {
	case Backhaul:
		return []string{"tcp", "tcpmux", "ws", "wsmux", "wss", "wssmux", "udp"}
	case Rathole:
		return []string{"noise", "tcp"}
	case GOST:
		return []string{"tls", "mtls", "wss", "tcp"}
	case XrayRev:
		return []string{"reality", "tls", "none"}
	case FRP:
		return []string{"tcp", "kcp", "websocket"}
	case Chisel:
		return []string{"tls", "ws"}
	case Hy2:
		return []string{"quic", "salamander"}
	case TUIC:
		return []string{"quic"}
	case KCP:
		return []string{"fast3", "fast2", "fast", "normal"}
	case UDP2Raw:
		return []string{"faketcp", "udp", "icmp"}
	case SSH:
		return []string{"ssh"}
	}
	return nil
}

// Supports reports whether the protocol (with its transport and mode)
// carries tcp or udp forwards.
func Supports(protocol, transport, l4 string) bool {
	switch protocol {
	case Backhaul:
		if transport == "udp" {
			return l4 == "udp"
		}
		return l4 == "tcp"
	case Rathole, GOST, FRP, Chisel, Hy2, TUIC, KCP, UDP2Raw:
		return l4 == "tcp" || l4 == "udp"
	case XrayRev, SSH:
		return l4 == "tcp"
	}
	return false
}

// ProbeL4 is the probe's protocol: udp for UDP-only transports.
func ProbeL4(protocol, transport string) string {
	if Supports(protocol, transport, "tcp") {
		return "tcp"
	}
	return "udp"
}

// NewKey returns n random bytes as hex.
func NewKey(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// NewX25519 returns a key pair: private and public, both base64 (std for
// Rathole, raw URL for Xray Reality when url is true).
func NewX25519(url bool) (priv, pub string) {
	k, _ := ecdh.X25519().GenerateKey(rand.Reader)
	enc := base64.StdEncoding
	if url {
		enc = base64.RawURLEncoding
	}
	return enc.EncodeToString(k.Bytes()), enc.EncodeToString(k.PublicKey().Bytes())
}

// NewUUID returns a random UUID (v4).
func NewUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// hostPort joins a host and a port (IPv6 in brackets).
func hostPort(h string, p int) string { return net.JoinHostPort(strings.Trim(h, "[]"), fmt.Sprint(p)) }

// localIPs lists this host's interface addresses (a var for tests).
var localIPs = func() []net.IP {
	as, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []net.IP
	for _, a := range as {
		if n, ok := a.(*net.IPNet); ok {
			out = append(out, n.IP)
		}
	}
	return out
}

// udpBind is the address a KCP listener binds: Self when it is an IP of
// this host, else every address (a host name, or a public IP behind NAT,
// as on most cloud servers, where one address is all there is).
func udpBind(s Side) string {
	ip := net.ParseIP(strings.Trim(s.Self, "[]"))
	if ip == nil || ip.IsUnspecified() {
		return "0.0.0.0"
	}
	for _, l := range localIPs() {
		if l.Equal(ip) {
			return ip.String()
		}
	}
	return "0.0.0.0"
}

// Validate checks a side before it is rendered.
func (s *Side) Validate() error {
	if s.ID <= 0 {
		return fmt.Errorf("tunnel id missing")
	}
	if s.Role != RoleEntry && s.Role != RoleExit {
		return fmt.Errorf("tunnel %d: bad role %q", s.ID, s.Role)
	}
	ok := false
	for _, p := range Protocols {
		ok = ok || p == s.Protocol
	}
	if !ok {
		return fmt.Errorf("tunnel %d: unknown protocol %q", s.ID, s.Protocol)
	}
	if s.ProbePort < 1 || s.ProbePort > 65535 {
		return fmt.Errorf("tunnel %d: bad probe port", s.ID)
	}
	if ControlOn(s.Protocol, s.Options.Mode) != "" && (s.ControlPort < 1 || s.ControlPort > 65535) {
		return fmt.Errorf("tunnel %d: bad control port", s.ID)
	}
	for _, f := range s.Forwards {
		if f.Listen < 1 || f.Listen > 65535 || f.TargetPort < 1 || f.TargetPort > 65535 {
			return fmt.Errorf("tunnel %d: bad forward port", s.ID)
		}
		if f.Proto != "tcp" && f.Proto != "udp" {
			return fmt.Errorf("tunnel %d: bad forward protocol %q", s.ID, f.Proto)
		}
		if strings.ContainsAny(f.Target, " \t\r\n\"'\\=,") {
			return fmt.Errorf("tunnel %d: bad target %q", s.ID, f.Target)
		}
	}
	if strings.ContainsAny(s.Peer, " \t\r\n\"'\\") {
		return fmt.Errorf("tunnel %d: bad peer address", s.ID)
	}
	return nil
}
