package veiloncore

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"
	"syscall"

	madapter "github.com/metacubex/mihomo/adapter"
	"github.com/metacubex/mihomo/component/dialer"
	C "github.com/metacubex/mihomo/constant"
	mlog "github.com/metacubex/mihomo/log"
)

// The mihomo core (1.0.15) carries Mieru, ShadowQUIC and TrustTunnel, and
// nothing else. Like Xray and AmneziaWG it runs as a sidecar in this
// process: one mihomo outbound adapter behind a local SOCKS5 server
// (socks5.go), chained into sing-box, so the VPN (tun), proxy mode, ping,
// traffic counters and connect / disconnect work exactly as for the other
// cores.

var mihomoInit sync.Once

func initMihomo() {
	mihomoInit.Do(func() {
		// Sockets the adapter opens towards the server are protected when
		// the app itself is inside the VPN (non-gVisor stack); a no-op in
		// the default mode (app excluded). See protect.go.
		dialer.DefaultSocketHook = func(_, _ string, c syscall.RawConn) error { return protectRaw(c) }
		mlog.SetLevel(mlog.SILENT)
	})
}

// mihomoProxyMap is the Clash/mihomo proxy entry for p.
func mihomoProxyMap(p *Profile) (map[string]any, error) {
	if p.Server == "" || p.Port < 1 || p.Port > 65535 {
		return nil, errors.New("missing server address or port")
	}
	if p.Username == "" || p.Password == "" {
		return nil, errors.New("missing username or password")
	}
	m := map[string]any{
		"name":     "proxy",
		"server":   strings.Trim(p.Server, "[]"),
		"port":     p.Port,
		"username": p.Username,
		"password": p.Password,
		"udp":      !p.NoUDP,
	}
	switch p.Type {
	case TypeMieru:
		m["type"] = "mieru"
		m["transport"] = "TCP"
		if p.Ports != "" {
			m["port-range"] = p.Ports
			delete(m, "port")
		}
		if p.Multiplexing != "" {
			m["multiplexing"] = p.Multiplexing
		}
	case TypeShadowQUIC:
		m["type"] = "shadowquic"
		if p.SNI != "" {
			m["sni"] = p.SNI
		}
		alpn := p.ALPN
		if len(alpn) == 0 {
			alpn = []string{"h3"}
		}
		m["alpn"] = alpn
		if p.Congestion != "" {
			m["congestion-controller"] = p.Congestion
		}
	case TypeTrustTunnel:
		m["type"] = "trusttunnel"
		if p.SNI != "" {
			m["sni"] = p.SNI
		}
		if len(p.ALPN) > 0 {
			m["alpn"] = p.ALPN
		}
		if p.Quic {
			m["quic"] = true
		}
		switch {
		case p.PinSHA256 != "":
			// Only the pinned certificate is trusted (no CA check, no
			// blanket skip).
			m["fingerprint"] = p.PinSHA256
		case p.Insecure:
			m["skip-cert-verify"] = true
		}
		if p.Fingerprint != "" {
			m["client-fingerprint"] = p.Fingerprint
		}
	default:
		return nil, fmt.Errorf("unsupported core mihomo for %s", p.Type)
	}
	return m, nil
}

// checkMihomo builds the adapter without connecting (dry run).
func checkMihomo(p *Profile) error {
	initMihomo()
	m, err := mihomoProxyMap(p)
	if err != nil {
		return err
	}
	px, err := madapter.ParseProxy(m)
	if err != nil {
		return err
	}
	return px.Close()
}

// mihomoSidecar is a running mihomo adapter behind a local SOCKS5 server.
type mihomoSidecar struct {
	proxy C.Proxy
	socks *socksServer
	udp   bool

	closeOnce sync.Once
}

func startMihomo(p *Profile) (_ *mihomoSidecar, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("mihomo: %v", r)
		}
	}()
	initMihomo()
	m, err := mihomoProxyMap(p)
	if err != nil {
		return nil, err
	}
	px, err := madapter.ParseProxy(m)
	if err != nil {
		return nil, fmt.Errorf("mihomo: %w", err)
	}
	s := &mihomoSidecar{proxy: px, udp: !p.NoUDP}
	ss, err := startSocksServer(s)
	if err != nil {
		px.Close()
		return nil, err
	}
	s.socks = ss
	return s, nil
}

func mihomoMetadata(network C.NetWork, addr string) (*C.Metadata, error) {
	md := &C.Metadata{NetWork: network}
	if err := md.SetRemoteAddress(addr); err != nil {
		return nil, err
	}
	return md, nil
}

// DialTCP implements socksBackend.
func (s *mihomoSidecar) DialTCP(ctx context.Context, addr string) (net.Conn, error) {
	md, err := mihomoMetadata(C.TCP, addr)
	if err != nil {
		return nil, err
	}
	return s.proxy.DialContext(ctx, md)
}

// ListenPacket implements socksBackend: one mihomo packet conn per UDP
// ASSOCIATE. Datagrams carry their own destination.
func (s *mihomoSidecar) ListenPacket(ctx context.Context) (net.PacketConn, error) {
	if !s.udp || !s.proxy.SupportUDP() {
		return nil, errors.New("UDP is off for this server")
	}
	// The adapter wants a first destination; any public address works,
	// every WriteTo names its own target.
	md, err := mihomoMetadata(C.UDP, "1.1.1.1:53")
	if err != nil {
		return nil, err
	}
	return s.proxy.ListenPacketContext(ctx, md)
}

// ResolveUDP implements socksBackend: hostnames are resolved on the
// direct network (as for AmneziaWG); adapters write to IP addresses.
func (s *mihomoSidecar) ResolveUDP(ctx context.Context, host string, port int) (net.Addr, error) {
	if ip := net.ParseIP(host); ip != nil {
		return &net.UDPAddr{IP: ip, Port: port}, nil
	}
	addrs, err := lookupDirect(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("no address for %s", host)
	}
	return net.UDPAddrFromAddrPort(netip.AddrPortFrom(addrs[0], uint16(port))), nil
}

func (s *mihomoSidecar) Close() error {
	var err error
	s.closeOnce.Do(func() {
		if s.socks != nil {
			err = s.socks.Close()
		}
		if e := safeClose("mihomo", s.proxy.Close); e != nil && err == nil {
			err = e
		}
	})
	return err
}
