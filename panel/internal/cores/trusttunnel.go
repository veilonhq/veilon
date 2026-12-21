package cores

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/veilonhq/veilon/panel/internal/certs"
	"github.com/veilonhq/veilon/panel/internal/inbounds"
	"github.com/veilonhq/veilon/panel/internal/tunnel"
	"github.com/veilonhq/veilon/panel/internal/userkey"
	"github.com/veilonhq/veilon/panel/internal/xray"
)

// TrustTunnelVersion is the TrustTunnel endpoint release Veilon pins.
var TrustTunnelVersion = tunnel.Tools["trusttunnel"].Version

// The TrustTunnel endpoint (AdGuard's reference server) runs one process
// per inbound. It checks the users' logins itself (credentials.toml) and
// forwards every tunneled TCP connection and UDP association to a SOCKS5
// server: Veilon's gate, using the endpoint's extended SOCKS5 login (the
// client's Proxy-Authorization and its public IP). The gate records the
// client IP for the user (IP log, IP limit), refuses IPs the admin blocked
// for the user, and hands the connection to Xray's loopback bridge with the
// user's own login, so Xray routes and counts it per user.

// ttFiles are the files of one TrustTunnel inbound.
type ttFiles struct {
	VPN, Hosts, Credentials []byte
}

// TrustTunnelFiles renders the endpoint config of one inbound (nil when the
// certificate is missing). gatePort is the gate's loopback port.
func TrustTunnelFiles(ib *inbounds.View, in *xray.Input, dir string, gatePort int) *ttFiles {
	if ib.TLS == nil || ib.TLS.CertID == nil {
		return nil
	}
	cf, kf := certs.Paths(in.DataDir, *ib.TLS.CertID)
	if _, err := os.Stat(cf); err != nil {
		return nil
	}
	listen := ib.Listen
	if listen == "" {
		listen = "0.0.0.0"
	}
	var vpn strings.Builder
	fmt.Fprintf(&vpn, "# Veilon: TrustTunnel inbound %d\n", ib.ID)
	fmt.Fprintf(&vpn, "listen_address = %q\n", net.JoinHostPort(listen, strconv.Itoa(ib.Port)))
	vpn.WriteString("ipv6_available = true\nallow_private_network_connections = false\n")
	fmt.Fprintf(&vpn, "credentials_file = %q\n", filepath.Join(dir, "credentials.toml"))
	vpn.WriteString("\n[listen_protocols]\n")
	if ib.Settings.Upstream != "http3" {
		vpn.WriteString("[listen_protocols.http1]\n[listen_protocols.http2]\n")
	}
	if ib.Settings.Upstream != "http2" {
		vpn.WriteString("[listen_protocols.quic]\n")
	}
	fmt.Fprintf(&vpn, "\n[forward_protocol.socks5]\naddress = %q\nextended_auth = true\n", "127.0.0.1:"+strconv.Itoa(gatePort))
	var hosts strings.Builder
	fmt.Fprintf(&hosts, "[[main_hosts]]\nhostname = %q\ncert_chain_path = %q\nprivate_key_path = %q\n", ttHostname(ib), cf, kf)
	var cred strings.Builder
	for _, u := range in.Users[ib.ID] {
		fmt.Fprintf(&cred, "[[client]]\nusername = %q\npassword = %q\n\n", xray.Email(&u), u.Password)
	}
	if cred.Len() == 0 {
		// The endpoint needs a credentials file; nobody can sign in.
		cred.WriteString("# no users\n")
	}
	return &ttFiles{VPN: []byte(vpn.String()), Hosts: []byte(hosts.String()), Credentials: []byte(cred.String())}
}

// ttHostname is the TLS name clients use (the endpoint only answers it).
func ttHostname(ib *inbounds.View) string {
	if ib.TLS != nil && ib.TLS.SNI != "" {
		return ib.TLS.SNI
	}
	return "localhost"
}

// TrustTunnel is the TrustTunnel endpoint engine.
type TrustTunnel struct {
	*Supervisor
	opt  Options
	gate *TTGate
}

// NewTrustTunnel creates the TrustTunnel engine; observe receives each
// connection's user id and client IP (the connection guard).
func NewTrustTunnel(opt Options, observe func(id int64, ip string)) *TrustTunnel {
	e := &TrustTunnel{opt: opt, gate: &TTGate{BridgePort: opt.BridgePort, Observe: observe}}
	root := filepath.Join(opt.DataDir, "trusttunnel")
	e.Supervisor = NewSupervisor(Spec{
		DB:         opt.DB,
		Name:       "trusttunnel",
		Protocols:  []string{inbounds.TrustTunnel},
		Bin:        func() string { return opt.BinPath },
		Ensure:     e.ensure,
		Version:    func() string { return binVersion(opt.BinPath, "--version", 0) },
		ConfigGlob: filepath.Join(root, "*", "vpn.toml"),
		Plan: func() ([]Instance, error) {
			in, err := xray.LoadInput(opt.DB, opt.DataDir, 0)
			if err != nil {
				return nil, err
			}
			e.gate.SetBlocked(in.Policy.BlockedIPs)
			var out []Instance
			keep := map[string]bool{}
			for i := range in.Inbounds {
				ib := &in.Inbounds[i]
				if ib.Protocol != inbounds.TrustTunnel {
					continue
				}
				port, err := e.gate.Start()
				if err != nil {
					return nil, err
				}
				dir := filepath.Join(root, ib.Tag())
				f := TrustTunnelFiles(ib, in, dir, port)
				if f == nil {
					slog.Warn("skipping TrustTunnel inbound: certificate missing", "inbound", ib.Remark)
					continue
				}
				if err := os.MkdirAll(dir, 0o700); err != nil {
					return nil, err
				}
				for name, b := range map[string][]byte{"hosts.toml": f.Hosts, "credentials.toml": f.Credentials} {
					if err := writeIfChanged(filepath.Join(dir, name), b); err != nil {
						return nil, err
					}
				}
				// The users and certificate files restart the process
				// through this hash (the endpoint reads them at start).
				h := sha256.Sum256(append(append([]byte{}, f.Hosts...), f.Credentials...))
				vpn := append(f.VPN, []byte("# files "+hex.EncodeToString(h[:8])+"\n")...)
				keep[ib.Tag()] = true
				out = append(out, Instance{Key: ib.Tag(), Config: vpn, ConfigFile: filepath.Join(dir, "vpn.toml"),
					Args: []string{filepath.Join(dir, "vpn.toml"), filepath.Join(dir, "hosts.toml")}})
			}
			// Leftovers of deleted inbounds (their vpn.toml goes through
			// ConfigGlob; the users file must not stay behind).
			if ents, err := os.ReadDir(root); err == nil {
				for _, d := range ents {
					if d.IsDir() && strings.HasPrefix(d.Name(), "inbound-") && !keep[d.Name()] {
						_ = os.RemoveAll(filepath.Join(root, d.Name()))
					}
				}
			}
			return out, nil
		},
	})
	return e
}

func (e *TrustTunnel) ensure(ctx context.Context) error {
	return ensurePinned(ctx, e.opt, "trusttunnel")
}

// Run runs the engine and stops the gate with it.
func (e *TrustTunnel) Run(ctx context.Context) {
	defer e.gate.Close()
	e.Supervisor.Run(ctx)
}

func writeIfChanged(path string, b []byte) error {
	if old, err := os.ReadFile(path); err == nil && string(old) == string(b) {
		return nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// TTGate is the loopback SOCKS5 server the TrustTunnel endpoint forwards to.
type TTGate struct {
	BridgePort int
	Observe    func(id int64, ip string)

	mu      sync.Mutex
	ln      net.Listener
	blocked map[string]map[string]bool // user email -> blocked client IPs
}

// SetBlocked sets the client IPs blocked per user (Xray emails).
func (g *TTGate) SetBlocked(m map[string][]string) {
	b := map[string]map[string]bool{}
	for e, ips := range m {
		for _, ip := range ips {
			if p := net.ParseIP(strings.TrimSpace(ip)); p != nil {
				if b[e] == nil {
					b[e] = map[string]bool{}
				}
				b[e][canonIP(p)] = true
			}
		}
	}
	g.mu.Lock()
	g.blocked = b
	g.mu.Unlock()
}

func canonIP(p net.IP) string {
	if v4 := p.To4(); v4 != nil {
		return v4.String()
	}
	return p.String()
}

// Start listens (once) and returns the gate's port.
func (g *TTGate) Start() (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ln == nil {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		g.ln = ln
		go g.serve(ln)
	}
	return g.ln.Addr().(*net.TCPAddr).Port, nil
}

// Close stops the gate.
func (g *TTGate) Close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ln != nil {
		g.ln.Close()
		g.ln = nil
	}
}

func (g *TTGate) serve(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer func() {
				if r := recover(); r != nil {
					slog.Error("trusttunnel gate panicked", "panic", r)
				}
			}()
			g.handle(c)
		}()
	}
}

// ttLogin is what the endpoint's extended SOCKS5 login carries.
type ttLogin struct {
	User, Pass string
	ClientIP   string
}

// readTTLogin reads the SOCKS5 greeting and the endpoint's extended login
// (method 0x80): version 1, then TLVs (type, 2-byte length, value) up to a
// zero type. It answers the greeting; the caller answers the login.
func readTTLogin(r *bufio.Reader, w io.Writer) (*ttLogin, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	if hdr[0] != 5 {
		return nil, errors.New("not socks5")
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(r, methods); err != nil {
		return nil, err
	}
	ext := false
	for _, m := range methods {
		if m == 0x80 {
			ext = true
		}
	}
	if !ext {
		_, _ = w.Write([]byte{5, 0xff})
		return nil, errors.New("extended login not offered")
	}
	if _, err := w.Write([]byte{5, 0x80}); err != nil {
		return nil, err
	}
	ver, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	if ver != 1 {
		return nil, errors.New("bad login version")
	}
	l := &ttLogin{}
	for n := 0; n < 32; n++ {
		var th [3]byte
		if _, err := io.ReadFull(r, th[:]); err != nil {
			return nil, err
		}
		typ, ln := th[0], binary.BigEndian.Uint16(th[1:])
		if typ == 0 {
			if l.User == "" {
				return nil, errors.New("no user login")
			}
			return l, nil
		}
		if ln > 4096 {
			return nil, errors.New("login value too long")
		}
		v := make([]byte, ln)
		if _, err := io.ReadFull(r, v); err != nil {
			return nil, err
		}
		switch typ {
		case 0x02:
			if ln == 4 || ln == 16 {
				l.ClientIP = canonIP(net.IP(v))
			}
		case 0x04:
			raw, err := base64.StdEncoding.DecodeString(string(v))
			if err != nil {
				return nil, errors.New("bad proxy login")
			}
			u, p, ok := strings.Cut(string(raw), ":")
			if !ok {
				return nil, errors.New("bad proxy login")
			}
			l.User, l.Pass = u, p
		}
	}
	return nil, errors.New("too many login values")
}

func (g *TTGate) handle(c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(15 * time.Second))
	r := bufio.NewReader(c)
	l, err := readTTLogin(r, c)
	if err != nil {
		return
	}
	g.mu.Lock()
	blocked := l.ClientIP != "" && g.blocked[l.User][l.ClientIP]
	g.mu.Unlock()
	if blocked || len(l.User) > 255 || len(l.Pass) > 255 {
		_, _ = c.Write([]byte{1, 1})
		return
	}
	up, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(g.BridgePort), 5*time.Second)
	if err != nil {
		_, _ = c.Write([]byte{1, 1})
		return
	}
	defer up.Close()
	_ = up.SetDeadline(time.Now().Add(15 * time.Second))
	// Standard username/password login on the bridge.
	msg := []byte{5, 1, 2, 1, byte(len(l.User))}
	msg = append(msg, l.User...)
	msg = append(msg, byte(len(l.Pass)))
	msg = append(msg, l.Pass...)
	// Greeting and login are sent together (the bridge always picks 2).
	if _, err := up.Write(msg); err != nil {
		_, _ = c.Write([]byte{1, 1})
		return
	}
	var resp [4]byte
	if _, err := io.ReadFull(up, resp[:]); err != nil || resp[0] != 5 || resp[1] != 2 || resp[3] != 0 {
		_, _ = c.Write([]byte{1, 1})
		return
	}
	if _, err := c.Write([]byte{1, 0}); err != nil {
		return
	}
	if l.ClientIP != "" && g.Observe != nil {
		if id, ok := userkey.ID(l.User); ok {
			g.Observe(id, l.ClientIP)
		}
	}
	_ = c.SetDeadline(time.Time{})
	_ = up.SetDeadline(time.Time{})
	// The rest (the CONNECT or UDP ASSOCIATE request, its reply and the
	// data) passes through untouched.
	done := make(chan struct{}, 2)
	go func() {
		if r.Buffered() > 0 {
			b, _ := r.Peek(r.Buffered())
			_, _ = up.Write(b)
			_, _ = r.Discard(len(b))
		}
		_, _ = io.Copy(up, c)
		if tc, ok := up.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(c, up)
		if tc, ok := c.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		done <- struct{}{}
	}()
	<-done
	<-done
}
