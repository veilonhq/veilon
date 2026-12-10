package tunnel

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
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

// Hot forwards: TCP forwards that change without restarting the tool.
//
// Adding, changing or removing an inbound served through a tunnel changes
// the tunnel's forwards. For most tools that means a new config and a
// restart of both ends. For Hysteria 2 a restart is costly: the two ends
// restart a moment apart (each server gets its push on its own), so the
// entry's client often connects to the exit's old process just before it
// is replaced and keeps that dead QUIC connection until its idle timeout
// (no stateless reset), and the first connections after the change fail.
//
// So for Hysteria 2 the TCP forwards are Veilon's own work and the tool's
// config does not depend on them:
//
//   - entry: the client opens a SOCKS5 listener on 127.0.0.1 (user and
//     password); Veilon takes each forward's public port, dials its target
//     through that SOCKS5 and writes the PROXY header for real-IP forwards.
//   - exit: the server sends every TCP stream (except the probe) to a
//     SOCKS5 "gate" in Veilon on 127.0.0.1, which lets through only the
//     tunnel's current targets (same lock as the ACL before).
//
// The runner then keeps the processes running when only TCP forwards
// changed (hotKey equal) and hands the new forwards to the live side.
// UDP forwards stay in the tool's config (changing them restarts it).

// HotPlan is the Veilon side of hot forwards.
type HotPlan struct {
	// Socks is the tool's SOCKS5 listener on the entry, or the gate's
	// listen address on the exit.
	Socks string
	User  string
	Pass  string
	// Gate is true on the exit.
	Gate bool
}

// hotCapable reports whether a protocol carries its TCP forwards hot.
func hotCapable(protocol string) bool { return protocol == Hy2 }

// hotKey is the side without its TCP forwards: two sides with the same
// key differ only in what hot forwards carry.
func hotKey(s Side) string {
	fw := make([]Forward, 0, len(s.Forwards))
	for _, f := range s.Forwards {
		if f.Proto != "tcp" {
			fw = append(fw, f)
		}
	}
	s.Forwards = fw
	b, _ := json.Marshal(s)
	return Hash(b)
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// hotSet is the live side's current forwards; the runner updates it, the
// forwarder and the gate read it.
type hotSet struct {
	mu   sync.Mutex
	side Side
	ch   chan struct{}
}

func newHotSet(s Side) *hotSet { return &hotSet{side: s, ch: make(chan struct{}, 1)} }

func (h *hotSet) update(s Side) {
	h.mu.Lock()
	h.side = s
	h.mu.Unlock()
	select {
	case h.ch <- struct{}{}:
	default:
	}
}

func (h *hotSet) tcpForwards() []Forward {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []Forward
	for _, f := range h.side.Forwards {
		if f.Proto == "tcp" {
			out = append(out, f)
		}
	}
	return out
}

// allowed reports whether host:port is one of the tunnel's TCP targets.
func (h *hotSet) allowed(host string, port int) bool {
	host = strings.ToLower(strings.Trim(host, "[]"))
	ip := net.ParseIP(host)
	for _, f := range h.tcpForwards() {
		if f.TargetPort != port {
			continue
		}
		th := strings.ToLower(fwdHost(f))
		if th == host {
			return true
		}
		if tip := net.ParseIP(th); tip != nil && ip != nil && tip.Equal(ip) {
			return true
		}
	}
	return false
}

// runHot serves the hot forwards (entry) or the gate (exit) until ctx ends.
func (r *Runner) runHot(ctx context.Context, l *live, hp *HotPlan) {
	fail := func(msg string) {
		if msg != "" {
			r.set(l, func(st *Status) { st.Error = msg })
			r.addLog(l, "[veilon] "+msg)
		}
	}
	if hp.Gate {
		runListener(ctx, hp.Socks, "tunnel gate", fail, func(c net.Conn) { serveGateConn(ctx, c, hp, l.hot) })
		return
	}
	type fwdRun struct {
		f      Forward
		cancel context.CancelFunc
		done   chan struct{}
	}
	running := map[int]*fwdRun{}
	defer func() {
		for _, fr := range running {
			fr.cancel()
			<-fr.done
		}
	}()
	for {
		want := map[int]Forward{}
		for _, f := range l.hot.tcpForwards() {
			want[f.Listen] = f
		}
		for p, fr := range running {
			if f, ok := want[p]; !ok || f != fr.f {
				fr.cancel()
				<-fr.done
				delete(running, p)
			}
		}
		for p, f := range want {
			if _, ok := running[p]; ok {
				continue
			}
			fctx, cancel := context.WithCancel(ctx)
			fr := &fwdRun{f: f, cancel: cancel, done: make(chan struct{})}
			running[p] = fr
			go func(f Forward) {
				defer close(fr.done)
				runListener(fctx, fmt.Sprintf(":%d", f.Listen), "tunnel forward", fail, func(c net.Conn) { hotForward(fctx, c, f, hp) })
			}(f)
		}
		select {
		case <-ctx.Done():
			return
		case <-l.hot.ch:
		}
	}
}

// runListener listens on addr (retrying while the port is busy) and hands
// each connection to serve; when ctx ends the listener and every
// connection it accepted are closed.
func runListener(ctx context.Context, addr, what string, fail func(string), serve func(net.Conn)) {
	for {
		var lc net.ListenConfig
		ln, err := lc.Listen(ctx, "tcp", addr)
		if err == nil {
			fail("")
			acceptLoop(ctx, ln, what, serve)
			return
		}
		fail(fmt.Sprintf("%s on %s: %v", what, addr, err))
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func acceptLoop(ctx context.Context, ln net.Listener, what string, serve func(net.Conn)) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	conns := map[net.Conn]bool{}
	stop := context.AfterFunc(ctx, func() {
		ln.Close()
		mu.Lock()
		for c := range conns {
			c.Close()
		}
		mu.Unlock()
	})
	defer stop()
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
			slog.Warn(what+": accept failed", "err", err)
			time.Sleep(200 * time.Millisecond)
			continue
		}
		mu.Lock()
		if ctx.Err() != nil {
			mu.Unlock()
			c.Close()
			break
		}
		conns[c] = true
		mu.Unlock()
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				mu.Lock()
				delete(conns, c)
				mu.Unlock()
			}()
			defer c.Close()
			serve(c)
		}()
	}
	ln.Close()
	wg.Wait()
}

// hotForward carries one client stream of forward f through the tool's
// SOCKS5 on the entry.
func hotForward(ctx context.Context, c net.Conn, f Forward, hp *HotPlan) {
	u, err := socksDial(ctx, hp.Socks, hp.User, hp.Pass, fwdHost(f), f.TargetPort)
	if err != nil {
		return
	}
	defer u.Close()
	stopU := context.AfterFunc(ctx, func() { u.Close() })
	defer stopU()
	if f.RealIP {
		src, _ := c.RemoteAddr().(*net.TCPAddr)
		dst, _ := c.LocalAddr().(*net.TCPAddr)
		if src == nil || dst == nil {
			return
		}
		if _, err := u.Write(ProxyHeaderV2(src, dst)); err != nil {
			return
		}
	}
	pipeBoth(c, u)
}

func pipeBoth(a, b net.Conn) {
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
	go pipe(a, b)
	go pipe(b, a)
	<-done
	<-done
}

// ------------------------------------------------------------- SOCKS5 ---

// socksDial connects to host:port through a SOCKS5 server with
// username/password auth (RFC 1928, RFC 1929; CONNECT only).
func socksDial(ctx context.Context, proxy, user, pass, host string, port int) (net.Conn, error) {
	d := net.Dialer{Timeout: 10 * time.Second}
	c, err := d.DialContext(ctx, "tcp", proxy)
	if err != nil {
		return nil, err
	}
	_ = c.SetDeadline(time.Now().Add(15 * time.Second))
	fail := func(err error) (net.Conn, error) { c.Close(); return nil, err }
	if _, err := c.Write([]byte{5, 1, 2}); err != nil {
		return fail(err)
	}
	b := make([]byte, 2)
	if _, err := io.ReadFull(c, b); err != nil {
		return fail(err)
	}
	if b[0] != 5 || b[1] != 2 {
		return fail(errors.New("socks5: auth method refused"))
	}
	if len(user) > 255 || len(pass) > 255 || len(host) > 255 {
		return fail(errors.New("socks5: field too long"))
	}
	a := append([]byte{1, byte(len(user))}, user...)
	a = append(append(a, byte(len(pass))), pass...)
	if _, err := c.Write(a); err != nil {
		return fail(err)
	}
	if _, err := io.ReadFull(c, b); err != nil {
		return fail(err)
	}
	if b[1] != 0 {
		return fail(errors.New("socks5: auth failed"))
	}
	req := []byte{5, 1, 0}
	h := strings.Trim(host, "[]")
	if ip := net.ParseIP(h); ip != nil && ip.To4() != nil {
		req = append(append(req, 1), ip.To4()...)
	} else if ip != nil {
		req = append(append(req, 4), ip.To16()...)
	} else {
		req = append(append(req, 3, byte(len(h))), h...)
	}
	req = binary.BigEndian.AppendUint16(req, uint16(port))
	if _, err := c.Write(req); err != nil {
		return fail(err)
	}
	rep := make([]byte, 4)
	if _, err := io.ReadFull(c, rep); err != nil {
		return fail(err)
	}
	if rep[1] != 0 {
		return fail(fmt.Errorf("socks5: connect refused (%d)", rep[1]))
	}
	var skip int
	switch rep[3] {
	case 1:
		skip = 4
	case 4:
		skip = 16
	case 3:
		l := make([]byte, 1)
		if _, err := io.ReadFull(c, l); err != nil {
			return fail(err)
		}
		skip = int(l[0])
	default:
		return fail(errors.New("socks5: bad reply"))
	}
	if _, err := io.ReadFull(c, make([]byte, skip+2)); err != nil {
		return fail(err)
	}
	_ = c.SetDeadline(time.Time{})
	return c, nil
}

// serveGateConn is the exit's SOCKS5 gate: username/password auth, CONNECT
// to one of the tunnel's current targets only.
func serveGateConn(ctx context.Context, c net.Conn, hp *HotPlan, hot *hotSet) {
	_ = c.SetDeadline(time.Now().Add(15 * time.Second))
	h := make([]byte, 2)
	if _, err := io.ReadFull(c, h); err != nil || h[0] != 5 {
		return
	}
	methods := make([]byte, h[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return
	}
	has := false
	for _, m := range methods {
		has = has || m == 2
	}
	if !has {
		_, _ = c.Write([]byte{5, 0xff})
		return
	}
	_, _ = c.Write([]byte{5, 2})
	readStr := func() (string, error) {
		l := make([]byte, 1)
		if _, err := io.ReadFull(c, l); err != nil {
			return "", err
		}
		s := make([]byte, l[0])
		_, err := io.ReadFull(c, s)
		return string(s), err
	}
	if _, err := io.ReadFull(c, h[:1]); err != nil || h[0] != 1 {
		return
	}
	user, err := readStr()
	if err != nil {
		return
	}
	pass, err := readStr()
	if err != nil {
		return
	}
	if !constEq(user, hp.User) || !constEq(pass, hp.Pass) {
		_, _ = c.Write([]byte{1, 1})
		return
	}
	_, _ = c.Write([]byte{1, 0})
	req := make([]byte, 4)
	if _, err := io.ReadFull(c, req); err != nil || req[0] != 5 {
		return
	}
	reply := func(code byte) { _, _ = c.Write([]byte{5, code, 0, 1, 0, 0, 0, 0, 0, 0}) }
	if req[1] != 1 {
		reply(7)
		return
	}
	var host string
	switch req[3] {
	case 1, 4:
		n := 4
		if req[3] == 4 {
			n = 16
		}
		ip := make([]byte, n)
		if _, err := io.ReadFull(c, ip); err != nil {
			return
		}
		host = net.IP(ip).String()
	case 3:
		if host, err = readStr(); err != nil {
			return
		}
	default:
		reply(8)
		return
	}
	pb := make([]byte, 2)
	if _, err := io.ReadFull(c, pb); err != nil {
		return
	}
	port := int(binary.BigEndian.Uint16(pb))
	if !hot.allowed(host, port) {
		reply(2) // not allowed by ruleset
		return
	}
	d := net.Dialer{Timeout: 10 * time.Second}
	u, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		reply(5)
		return
	}
	defer u.Close()
	stopU := context.AfterFunc(ctx, func() { u.Close() })
	defer stopU()
	reply(0)
	_ = c.SetDeadline(time.Time{})
	pipeBoth(c, u)
}

func constEq(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
