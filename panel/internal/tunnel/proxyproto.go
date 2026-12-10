package tunnel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Real client IP through a tunnel (PROXY protocol).
//
// A forward of an inbound served through a tunnel (Forward.RealIP) passes
// the client's address to the inbound on the exit server as a PROXY
// protocol v2 header in front of the stream; the inbound (Xray,
// acceptProxyProtocol) reads it and logs and limits the real IP. Who writes
// the header depends on the tool:
//
//   - GOST relay: the entry's tcp forward service (handler metadata
//     proxyProtocol: 2), per forward.
//   - Xray reverse: the exit's bridge, through a freedom outbound with
//     proxyProtocol: 2 that only the real-IP forwards are routed to (the
//     portal carries the source address across).
//   - Backhaul over tcp, tcpmux, wsmux or wssmux: the entry server's own
//     proxy_protocol option when every tcp forward of the tunnel is a
//     real-IP forward (the option covers the whole tunnel, the probe
//     included: the probe answer skips the header).
//   - Rathole, Backhaul over ws or wss, or Backhaul with other tcp forwards:
//     a small relay in Veilon on the entry (shim) takes the public port,
//     writes the header and hands the stream to the tool on 127.0.0.1.
//   - frp: frpc's own transport.proxyProtocolVersion "v2" per proxy.
//   - KCP and udp2raw (GOST relay over KCP): GOST's handler metadata, as
//     for the GOST relay.
//   - SSH (Veilon's own): the entry writes the header into the channel.
//   - Chisel and TUIC: the shim, as for Rathole.
//   - Hysteria 2: Veilon's own hot forwards on the entry write it (hot.go).
//   - GOST forward mode is not covered: the exit's inbound port has to be
//     public there, so a header could be forged by anyone reaching it.

// v2sig is the PROXY protocol v2 signature.
var v2sig = []byte("\r\n\r\n\x00\r\nQUIT\n")

// RealIPCapable reports whether a tunnel of this protocol and GOST mode can
// carry the client's address to its tcp forwards.
func RealIPCapable(protocol, mode string) bool {
	switch protocol {
	case Backhaul, Rathole, XrayRev, FRP, Chisel, Hy2, TUIC, KCP, UDP2Raw, SSH:
		return true
	case GOST:
		return mode != "forward"
	}
	return false
}

// backhaulNative reports whether Backhaul's own proxy_protocol option can
// be used: a transport that supports it, and every tcp forward wants it.
func backhaulNative(transport string, fwds []Forward) bool {
	switch transport {
	case "tcp", "tcpmux", "wsmux", "wssmux":
	default:
		return false
	}
	any := false
	for _, f := range fwds {
		if f.Proto != "tcp" {
			continue
		}
		if !f.RealIP {
			return false
		}
		any = true
	}
	return any
}

// needsShim reports whether the entry runs shims for the real-IP forwards.
func needsShim(protocol, transport string, fwds []Forward) bool {
	want := false
	for _, f := range fwds {
		want = want || (f.RealIP && f.Proto == "tcp")
	}
	if !want {
		return false
	}
	switch protocol {
	case Rathole, Chisel, TUIC:
		return true
	case Backhaul:
		return !backhaulNative(transport, fwds)
	}
	return false
}

// ProxyHeaderV2 builds a PROXY protocol v2 header (TCP) for src -> dst.
// A mix of IPv4 and IPv6 is sent as IPv6 (v4-mapped).
func ProxyHeaderV2(src, dst *net.TCPAddr) []byte {
	var b bytes.Buffer
	b.Write(v2sig)
	b.WriteByte(0x21) // v2, PROXY
	s4, d4 := src.IP.To4(), dst.IP.To4()
	if s4 != nil && d4 != nil {
		b.WriteByte(0x11) // AF_INET, STREAM
		_ = binary.Write(&b, binary.BigEndian, uint16(12))
		b.Write(s4)
		b.Write(d4)
	} else {
		b.WriteByte(0x21) // AF_INET6, STREAM
		_ = binary.Write(&b, binary.BigEndian, uint16(36))
		b.Write(src.IP.To16())
		b.Write(dst.IP.To16())
	}
	_ = binary.Write(&b, binary.BigEndian, uint16(src.Port))
	_ = binary.Write(&b, binary.BigEndian, uint16(dst.Port))
	return b.Bytes()
}

// ReadProxyHeader reads an optional PROXY protocol header (v1 or v2) at
// the start of br and returns the source address it carries (nil when
// there is none, or for LOCAL / UNKNOWN).
func ReadProxyHeader(br *bufio.Reader) (*net.TCPAddr, error) {
	p, err := br.Peek(len(v2sig))
	if err != nil {
		if len(p) > 0 && bytes.HasPrefix(v2sig, p) || len(p) >= 6 && string(p[:6]) == "PROXY " {
			return nil, err
		}
		return nil, nil // shorter than a header: nothing to strip
	}
	switch {
	case bytes.Equal(p, v2sig):
		h := make([]byte, 16)
		if _, err := io.ReadFull(br, h); err != nil {
			return nil, err
		}
		n := int(binary.BigEndian.Uint16(h[14:16]))
		body := make([]byte, n)
		if _, err := io.ReadFull(br, body); err != nil {
			return nil, err
		}
		if h[12]&0x0f != 0x01 { // LOCAL
			return nil, nil
		}
		switch h[13] >> 4 {
		case 1:
			if n < 12 {
				return nil, errors.New("short PROXY v2 address block")
			}
			return &net.TCPAddr{IP: net.IP(append([]byte(nil), body[0:4]...)), Port: int(binary.BigEndian.Uint16(body[8:10]))}, nil
		case 2:
			if n < 36 {
				return nil, errors.New("short PROXY v2 address block")
			}
			return &net.TCPAddr{IP: net.IP(append([]byte(nil), body[0:16]...)), Port: int(binary.BigEndian.Uint16(body[32:34]))}, nil
		}
		return nil, nil
	case string(p[:6]) == "PROXY ":
		line, err := br.ReadString('\n')
		if err != nil {
			return nil, err
		}
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) >= 6 && (f[1] == "TCP4" || f[1] == "TCP6") {
			ip := net.ParseIP(f[2])
			port, _ := strconv.Atoi(f[4])
			if ip == nil {
				return nil, errors.New("bad PROXY v1 source")
			}
			return &net.TCPAddr{IP: ip, Port: port}, nil
		}
		return nil, nil
	}
	return nil, nil
}

// Shim is a relay on the entry that adds the PROXY header: it listens on
// Listen and hands each stream to Upstream (the tool, on 127.0.0.1).
type Shim struct {
	Listen   string
	Upstream string
}

// runShim serves one shim until ctx ends, retrying while its port is busy.
// fail reports a listen error ("" = listening).
func runShim(ctx context.Context, sh Shim, fail func(string)) {
	for {
		var lc net.ListenConfig
		ln, err := lc.Listen(ctx, "tcp", sh.Listen)
		if err == nil {
			fail("")
			serveShim(ctx, ln, sh.Upstream)
			return
		}
		fail(fmt.Sprintf("real IP relay on %s: %v", sh.Listen, err))
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func serveShim(ctx context.Context, ln net.Listener, upstream string) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	conns := map[net.Conn]bool{}
	go func() {
		<-ctx.Done()
		ln.Close()
		mu.Lock()
		for c := range conns {
			c.Close()
		}
		mu.Unlock()
	}()
	track := func(c net.Conn, on bool) {
		mu.Lock()
		if on {
			conns[c] = true
		} else {
			delete(conns, c)
		}
		mu.Unlock()
	}
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			slog.Warn("tunnel real IP relay: accept failed", "err", err)
			time.Sleep(200 * time.Millisecond)
			continue
		}
		wg.Add(1)
		track(c, true)
		go func() {
			defer wg.Done()
			defer track(c, false)
			relayWithHeader(ctx, c, upstream, track)
		}()
	}
	wg.Wait()
}

func relayWithHeader(ctx context.Context, c net.Conn, upstream string, track func(net.Conn, bool)) {
	defer c.Close()
	d := net.Dialer{Timeout: 10 * time.Second}
	u, err := d.DialContext(ctx, "tcp", upstream)
	if err != nil {
		return
	}
	track(u, true)
	defer track(u, false)
	defer u.Close()
	src, _ := c.RemoteAddr().(*net.TCPAddr)
	dst, _ := c.LocalAddr().(*net.TCPAddr)
	if src == nil || dst == nil {
		return
	}
	if _, err := u.Write(ProxyHeaderV2(src, dst)); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	pipe := func(to, from net.Conn) {
		_, _ = io.Copy(to, from)
		if cw, ok := to.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		} else {
			to.Close()
		}
		done <- struct{}{}
	}
	go pipe(u, c)
	go pipe(c, u)
	<-done
	<-done
}

// shimPort picks a free tcp port on 127.0.0.1 for the tool behind a shim.
func shimPort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// RealIPEntryPorts lists the entry ports of the real-IP forwards in sides
// (where the clients of those inbounds connect).
func RealIPEntryPorts(sides []Side) []int {
	var out []int
	for _, s := range sides {
		if s.Role != RoleEntry {
			continue
		}
		for _, f := range s.Forwards {
			if f.RealIP {
				out = append(out, f.Listen)
			}
		}
	}
	return out
}
