package cores

import (
	"bufio"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// DNSHub is shared by the DNS tunnel engines (dnstt/NoizDNS, Slipstream,
// VayDNS). It owns:
//
//   - the DNS router: the public listener on port 53 (UDP and TCP) of every
//     DNS tunnel inbound. It reads the name in each query and hands the
//     query to the tunnel server whose domain the name is under (each
//     server listens on a loopback UDP port). Queries for other names are
//     refused. Several tunnels share the port this way.
//   - one SOCKS5 gate per inbound: the tunnel server forwards every client
//     stream to it. The client signs in with the user's login; the gate
//     accepts only users of that inbound and hands the stream to Xray's
//     loopback bridge with the same login, so Xray routes and counts it per
//     user.
//
// When the wildcard address of the port cannot be bound (on most systemd
// servers systemd-resolved's stub listener holds 127.0.0.53:53), the router
// binds each of the server's own addresses instead and checks for new
// addresses every minute, so the server's own name resolution keeps working.
type DNSHub struct {
	BridgePort int
	// Addrs lists the server's addresses for the per-address fallback
	// (nil = the interfaces' addresses).
	Addrs func() []net.IP

	mu        sync.Mutex
	routes    map[string][]DNSRoute // by engine
	listeners map[int]*dnsListener  // by public port
	backends  map[string]int        // inbound tag -> loopback UDP port
	gates     map[string]*dnsGate   // inbound tag -> gate
	seen      map[string]time.Time  // tunnel domain -> last query
	probes    map[string]*dnsProbe  // probe name -> probe (port check)
	probePort map[int]int           // public port -> running probes
	closed    bool
}

// dnsProbe is a name the router answers itself for a few seconds: the
// port check asks public resolvers for it (see StartProbe).
type dnsProbe struct {
	txt     string
	udpHits int
	tcpHits int
}

// DNSRoute sends the queries for Domain (and below) arriving on Port to the
// tunnel server on loopback port Backend.
type DNSRoute struct {
	Tag     string
	Port    int
	Domain  string
	Backend int
}

// DNSListenStatus describes the router on one port.
type DNSListenStatus struct {
	Port int `json:"port"`
	// Mode is "any" (the wildcard address), "addresses" (each of the
	// server's addresses, see DNSHub) or "" (not listening).
	Mode      string   `json:"mode"`
	Addresses []string `json:"addresses"`
	Error     string   `json:"error,omitempty"`
}

// NewDNSHub creates the hub.
func NewDNSHub(bridgePort int) *DNSHub {
	return &DNSHub{BridgePort: bridgePort, routes: map[string][]DNSRoute{}, listeners: map[int]*dnsListener{},
		backends: map[string]int{}, gates: map[string]*dnsGate{}, seen: map[string]time.Time{},
		probes: map[string]*dnsProbe{}, probePort: map[int]int{}}
}

// StartProbe makes the router answer the TXT query for name (a random
// name under a tunnel domain) on port with txt, until stop is called.
// When no DNS tunnel uses the port yet, the router listens there just for
// the probe (with the same fallback to the server's own addresses) and
// stops listening again at stop. hits reports how many queries for the
// name arrived over UDP and over TCP (a resolver that gets no UDP answer
// may retry over TCP). A port the router cannot listen on returns an
// error.
func (h *DNSHub) StartProbe(port int, name, txt string) (stop func(), hits func() (udp, tcp int), err error) {
	name = strings.TrimSuffix(strings.ToLower(name), ".")
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, nil, errors.New("dns router stopped")
	}
	p := &dnsProbe{txt: txt}
	h.probes[name] = p
	h.probePort[port]++
	ln := h.listeners[port]
	created := ln == nil
	if created {
		ln = newDNSListener(h, port)
		h.listeners[port] = ln
	}
	h.mu.Unlock()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			delete(h.probes, name)
			h.probePort[port]--
			if h.probePort[port] > 0 {
				return
			}
			delete(h.probePort, port)
			for _, rs := range h.routes {
				for _, r := range rs {
					if r.Port == port {
						return // a DNS tunnel uses the port
					}
				}
			}
			if l := h.listeners[port]; l != nil {
				l.close()
				delete(h.listeners, port)
			}
		})
	}
	hits = func() (int, int) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return p.udpHits, p.tcpHits
	}
	if created {
		ln.bind()
		go ln.run()
	} else {
		// A router just started by SetRoutes may still be binding.
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if st := ln.status(); st.Mode != "" || st.Error != "" {
				break
			}
		}
	}
	if st := ln.status(); st.Mode == "" {
		stop()
		msg := st.Error
		if msg == "" {
			msg = fmt.Sprintf("port %d: cannot listen", port)
		}
		return nil, nil, errors.New(msg)
	}
	return stop, hits, nil
}

// probeAnswer answers a query for a probe name (nil: not a probe name).
func (h *DNSHub) probeAnswer(name string, msg []byte, tcp bool) []byte {
	h.mu.Lock()
	p := h.probes[name]
	if p != nil && tcp {
		p.tcpHits++
	} else if p != nil {
		p.udpHits++
	}
	h.mu.Unlock()
	if p == nil {
		return nil
	}
	var pr dnsmessage.Parser
	hd, err := pr.Start(msg)
	if err != nil {
		return nil
	}
	q, err := pr.Question()
	if err != nil {
		return nil
	}
	hd.Response, hd.Authoritative, hd.RecursionAvailable, hd.RCode, hd.Truncated = true, true, false, dnsmessage.RCodeSuccess, false
	b := dnsmessage.NewBuilder(nil, hd)
	b.EnableCompression()
	if b.StartQuestions() != nil || b.Question(q) != nil {
		return nil
	}
	if q.Type == dnsmessage.TypeTXT {
		if b.StartAnswers() != nil || b.TXTResource(dnsmessage.ResourceHeader{Name: q.Name, Class: dnsmessage.ClassINET, TTL: 0},
			dnsmessage.TXTResource{TXT: []string{p.txt}}) != nil {
			return nil
		}
	}
	out, err := b.Finish()
	if err != nil {
		return nil
	}
	return out
}

func newDNSListener(h *DNSHub, port int) *dnsListener {
	return &dnsListener{hub: h, port: port, conns: map[string]net.PacketConn{}, tcp: map[string]net.Listener{},
		sessions: map[string]*dnsSession{}, stop: make(chan struct{})}
}

// Backend returns the loopback UDP port of an inbound's tunnel server (the
// same port for as long as the inbound exists).
func (h *DNSHub) Backend(tag string) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if p, ok := h.backends[tag]; ok {
		return p, nil
	}
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	p := c.LocalAddr().(*net.UDPAddr).Port
	c.Close()
	h.backends[tag] = p
	return p, nil
}

// Gate starts (once) the inbound's SOCKS5 gate, sets who may sign in
// (login -> password) and returns its port.
func (h *DNSHub) Gate(tag string, users map[string]string) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	g := h.gates[tag]
	if g == nil {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		g = &dnsGate{ln: ln, bridge: h.BridgePort}
		h.gates[tag] = g
		go g.serve()
	}
	g.setUsers(users)
	return g.ln.Addr().(*net.TCPAddr).Port, nil
}

// SetRoutes replaces one engine's routes and opens or closes the public
// listeners to match. Gates and backends of inbounds no engine routes any
// more are dropped.
func (h *DNSHub) SetRoutes(engine string, rs []DNSRoute) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.routes[engine] = rs
	ports := map[int][]DNSRoute{}
	tags := map[string]bool{}
	for _, l := range h.routes {
		for _, r := range l {
			ports[r.Port] = append(ports[r.Port], r)
			tags[r.Tag] = true
		}
	}
	for port, l := range h.listeners {
		if _, ok := ports[port]; !ok && h.probePort[port] == 0 {
			l.close()
			delete(h.listeners, port)
		}
	}
	for port, l := range ports {
		// Longest domain first: the most specific route wins.
		sort.Slice(l, func(i, j int) bool { return len(l[i].Domain) > len(l[j].Domain) })
		ln := h.listeners[port]
		if ln == nil {
			ln = newDNSListener(h, port)
			h.listeners[port] = ln
			go ln.run()
		}
		ln.setRoutes(l)
	}
	for tag, g := range h.gates {
		if !tags[tag] {
			g.close()
			delete(h.gates, tag)
		}
	}
	for tag := range h.backends {
		if !tags[tag] {
			delete(h.backends, tag)
		}
	}
}

// Close stops every listener and gate.
func (h *DNSHub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for p, l := range h.listeners {
		l.close()
		delete(h.listeners, p)
	}
	for t, g := range h.gates {
		g.close()
		delete(h.gates, t)
	}
}

// Seen returns when a query for the tunnel domain last reached the router.
func (h *DNSHub) Seen(domain string) time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.seen[domain]
}

func (h *DNSHub) markSeen(domain string) {
	h.mu.Lock()
	h.seen[domain] = time.Now()
	h.mu.Unlock()
}

// Status reports the router's listeners.
func (h *DNSHub) Status() []DNSListenStatus {
	h.mu.Lock()
	ls := make([]*dnsListener, 0, len(h.listeners))
	for _, l := range h.listeners {
		ls = append(ls, l)
	}
	h.mu.Unlock()
	out := make([]DNSListenStatus, 0, len(ls))
	for _, l := range ls {
		out = append(out, l.status())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Port < out[j].Port })
	return out
}

// Listening reports whether the router serves port (true while it holds
// any socket there).
func (h *DNSHub) Listening(port int) bool {
	h.mu.Lock()
	l := h.listeners[port]
	h.mu.Unlock()
	return l != nil && l.status().Mode != ""
}

func (h *DNSHub) addrs() []net.IP {
	if h.Addrs != nil {
		return h.Addrs()
	}
	return LocalAddrs()
}

// LocalAddrs returns the server's own unicast addresses (no loopback, no
// link-local).
func LocalAddrs() []net.IP {
	var out []net.IP
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.IsLoopback() || n.IP.IsLinkLocalUnicast() || n.IP.IsMulticast() || n.IP.IsUnspecified() {
			continue
		}
		out = append(out, n.IP)
	}
	return out
}

// dnsListener is the router on one public port.
type dnsListener struct {
	hub  *DNSHub
	port int

	mu       sync.Mutex
	routes   []DNSRoute
	mode     string
	conns    map[string]net.PacketConn // by bound address
	tcp      map[string]net.Listener
	err      string
	sessions map[string]*dnsSession
	stop     chan struct{}
	stopped  bool
}

func (l *dnsListener) setRoutes(rs []DNSRoute) {
	l.mu.Lock()
	l.routes = rs
	l.mu.Unlock()
}

func (l *dnsListener) route(name string) *DNSRoute {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.routes {
		d := l.routes[i].Domain
		if name == d || strings.HasSuffix(name, "."+d) {
			r := l.routes[i]
			return &r
		}
	}
	return nil
}

func (l *dnsListener) status() DNSListenStatus {
	l.mu.Lock()
	defer l.mu.Unlock()
	st := DNSListenStatus{Port: l.port, Mode: l.mode, Addresses: []string{}, Error: l.err}
	for a := range l.conns {
		st.Addresses = append(st.Addresses, a)
	}
	sort.Strings(st.Addresses)
	return st
}

func (l *dnsListener) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped {
		return
	}
	l.stopped = true
	close(l.stop)
	for k, c := range l.conns {
		c.Close()
		delete(l.conns, k)
	}
	for k, t := range l.tcp {
		t.Close()
		delete(l.tcp, k)
	}
	for k, s := range l.sessions {
		s.up.Close()
		delete(l.sessions, k)
	}
}

// run binds the port (the wildcard address, or else each own address) and
// keeps the per-address binding current.
func (l *dnsListener) run() {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		l.bind()
		select {
		case <-l.stop:
			return
		case <-t.C:
		}
	}
}

func (l *dnsListener) bind() {
	l.mu.Lock()
	if l.stopped || l.mode == "any" {
		l.mu.Unlock()
		return
	}
	first := l.mode == ""
	l.mu.Unlock()
	port := strconv.Itoa(l.port)
	if first {
		pc, perr := net.ListenPacket("udp", ":"+port)
		if perr == nil {
			tl, terr := net.Listen("tcp", ":"+port)
			if terr == nil {
				l.mu.Lock()
				if l.stopped {
					l.mu.Unlock()
					pc.Close()
					tl.Close()
					return
				}
				l.mode, l.err = "any", ""
				l.conns["*"], l.tcp["*"] = pc, tl
				l.mu.Unlock()
				go l.serveUDP(pc)
				go l.serveTCP(tl)
				slog.Info("dns router listening", "port", l.port, "mode", "any")
				return
			}
			pc.Close()
			perr = terr
		}
		slog.Info("dns router: wildcard address busy, binding the server's own addresses", "port", l.port, "err", perr)
	}
	var errs []string
	for _, ip := range l.hub.addrs() {
		a := net.JoinHostPort(ip.String(), port)
		l.mu.Lock()
		_, have := l.conns[a]
		l.mu.Unlock()
		if have {
			continue
		}
		pc, err := net.ListenPacket("udp", a)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		tl, err := net.Listen("tcp", a)
		if err != nil {
			pc.Close()
			errs = append(errs, err.Error())
			continue
		}
		l.mu.Lock()
		if l.stopped {
			l.mu.Unlock()
			pc.Close()
			tl.Close()
			return
		}
		l.conns[a], l.tcp[a] = pc, tl
		l.mu.Unlock()
		go l.serveUDP(pc)
		go l.serveTCP(tl)
	}
	l.mu.Lock()
	if len(l.conns) > 0 {
		l.mode = "addresses"
	}
	l.err = strings.Join(errs, "; ")
	if len(l.conns) == 0 && l.err == "" {
		l.err = fmt.Sprintf("port %d: no address to listen on", l.port)
	}
	if len(l.conns) == 0 {
		slog.Warn("dns router cannot listen", "port", l.port, "err", l.err)
	}
	l.mu.Unlock()
}

// queryName returns the lower-case first question name without the
// trailing dot.
func queryName(b []byte) (string, dnsmessage.Header, bool) {
	var p dnsmessage.Parser
	h, err := p.Start(b)
	if err != nil || h.Response {
		return "", h, false
	}
	q, err := p.Question()
	if err != nil {
		return "", h, false
	}
	return strings.TrimSuffix(strings.ToLower(q.Name.String()), "."), h, true
}

// refused builds a REFUSED answer to a query (nil when it cannot).
func refused(b []byte) []byte {
	var p dnsmessage.Parser
	h, err := p.Start(b)
	if err != nil {
		return nil
	}
	q, err := p.Question()
	if err != nil {
		return nil
	}
	h.Response, h.RCode, h.Authoritative, h.RecursionAvailable = true, dnsmessage.RCodeRefused, false, false
	bl := dnsmessage.NewBuilder(nil, h)
	if bl.StartQuestions() != nil || bl.Question(q) != nil {
		return nil
	}
	out, err := bl.Finish()
	if err != nil {
		return nil
	}
	return out
}

// dnsSession relays one client address's queries to one tunnel server.
type dnsSession struct {
	up   *net.UDPConn
	last time.Time
}

const dnsMaxSessions = 20000

func (l *dnsListener) serveUDP(pc net.PacketConn) {
	buf := make([]byte, 65535)
	go l.reap()
	for {
		n, src, err := pc.ReadFrom(buf)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return
		}
		msg := buf[:n]
		name, _, ok := queryName(msg)
		if !ok {
			continue
		}
		if out := l.hub.probeAnswer(name, msg, false); out != nil {
			_, _ = pc.WriteTo(out, src)
			continue
		}
		r := l.route(name)
		if r == nil {
			if out := refused(msg); out != nil {
				_, _ = pc.WriteTo(out, src)
			}
			continue
		}
		l.hub.markSeen(r.Domain)
		key := pc.LocalAddr().String() + "|" + src.String() + "|" + strconv.Itoa(r.Backend)
		l.mu.Lock()
		s := l.sessions[key]
		if s == nil && !l.stopped && len(l.sessions) < dnsMaxSessions {
			up, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: r.Backend})
			if err == nil {
				s = &dnsSession{up: up}
				l.sessions[key] = s
				go l.replies(key, s, pc, src)
			}
		}
		if s != nil {
			s.last = time.Now()
		}
		l.mu.Unlock()
		if s != nil {
			_, _ = s.up.Write(msg)
		}
	}
}

// replies sends the tunnel server's answers back to the client address.
func (l *dnsListener) replies(key string, s *dnsSession, pc net.PacketConn, src net.Addr) {
	buf := make([]byte, 65535)
	defer func() {
		l.mu.Lock()
		if l.sessions[key] == s {
			delete(l.sessions, key)
		}
		l.mu.Unlock()
		s.up.Close()
	}()
	for {
		n, err := s.up.Read(buf)
		if err != nil {
			return
		}
		if _, err := pc.WriteTo(buf[:n], src); err != nil && errors.Is(err, net.ErrClosed) {
			return
		}
	}
}

// reap closes sessions idle for two minutes.
func (l *dnsListener) reap() {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-l.stop:
			return
		case <-t.C:
		}
		cut := time.Now().Add(-2 * time.Minute)
		l.mu.Lock()
		for k, s := range l.sessions {
			if s.last.Before(cut) {
				s.up.Close()
				delete(l.sessions, k)
			}
		}
		l.mu.Unlock()
	}
}

// serveTCP answers DNS over TCP (RFC 7766: length-prefixed, pipelined):
// each query goes to the tunnel server over UDP and the answers come back
// on the same connection.
func (l *dnsListener) serveTCP(tl net.Listener) {
	for {
		c, err := tl.Accept()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return
		}
		go l.handleTCP(c)
	}
}

func (l *dnsListener) handleTCP(c net.Conn) {
	defer c.Close()
	var wmu sync.Mutex
	ups := map[int]*net.UDPConn{}
	defer func() {
		for _, u := range ups {
			u.Close()
		}
	}()
	r := bufio.NewReader(c)
	for {
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Minute))
		var lb [2]byte
		if _, err := io.ReadFull(r, lb[:]); err != nil {
			return
		}
		msg := make([]byte, binary.BigEndian.Uint16(lb[:]))
		if _, err := io.ReadFull(r, msg); err != nil {
			return
		}
		name, _, ok := queryName(msg)
		if !ok {
			return
		}
		if out := l.hub.probeAnswer(name, msg, true); out != nil {
			wmu.Lock()
			_, _ = c.Write(append([]byte{byte(len(out) >> 8), byte(len(out))}, out...))
			wmu.Unlock()
			continue
		}
		rt := l.route(name)
		if rt == nil {
			if out := refused(msg); out != nil {
				wmu.Lock()
				_, _ = c.Write(append([]byte{byte(len(out) >> 8), byte(len(out))}, out...))
				wmu.Unlock()
			}
			continue
		}
		l.hub.markSeen(rt.Domain)
		up := ups[rt.Backend]
		if up == nil {
			u, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: rt.Backend})
			if err != nil {
				return
			}
			up, ups[rt.Backend] = u, u
			go func() {
				buf := make([]byte, 65535)
				for {
					n, err := u.Read(buf)
					if err != nil {
						return
					}
					wmu.Lock()
					_ = c.SetWriteDeadline(time.Now().Add(10 * time.Second))
					_, err = c.Write(append([]byte{byte(n >> 8), byte(n)}, buf[:n]...))
					wmu.Unlock()
					if err != nil {
						c.Close()
						return
					}
				}
			}()
		}
		_, _ = up.Write(msg)
	}
}

// dnsGate is the SOCKS5 server an inbound's tunnel server forwards to.
type dnsGate struct {
	ln     net.Listener
	bridge int
	mu     sync.Mutex
	users  map[string]string
}

func (g *dnsGate) setUsers(u map[string]string) {
	g.mu.Lock()
	g.users = u
	g.mu.Unlock()
}

func (g *dnsGate) close() { g.ln.Close() }

func (g *dnsGate) serve() {
	for {
		c, err := g.ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer func() {
				if r := recover(); r != nil {
					slog.Error("dns tunnel gate panicked", "panic", r)
				}
			}()
			g.handle(c)
		}()
	}
}

// allowed checks a login in constant time per user.
func (g *dnsGate) allowed(user, pass string) bool {
	g.mu.Lock()
	want, ok := g.users[user]
	g.mu.Unlock()
	return ok && subtle.ConstantTimeCompare([]byte(want), []byte(pass)) == 1
}

// readSOCKSLogin reads a SOCKS5 greeting that offers username/password
// (RFC 1929) and the login itself; it answers the greeting.
func readSOCKSLogin(r *bufio.Reader, w io.Writer) (user, pass string, err error) {
	var hdr [2]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return "", "", err
	}
	if hdr[0] != 5 {
		return "", "", errors.New("not socks5")
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(r, methods); err != nil {
		return "", "", err
	}
	ok := false
	for _, m := range methods {
		if m == 2 {
			ok = true
		}
	}
	if !ok {
		_, _ = w.Write([]byte{5, 0xff})
		return "", "", errors.New("no username/password login offered")
	}
	if _, err := w.Write([]byte{5, 2}); err != nil {
		return "", "", err
	}
	var vh [2]byte
	if _, err := io.ReadFull(r, vh[:]); err != nil {
		return "", "", err
	}
	if vh[0] != 1 {
		return "", "", errors.New("bad login version")
	}
	u := make([]byte, vh[1])
	if _, err := io.ReadFull(r, u); err != nil {
		return "", "", err
	}
	pl, err := r.ReadByte()
	if err != nil {
		return "", "", err
	}
	p := make([]byte, pl)
	if _, err := io.ReadFull(r, p); err != nil {
		return "", "", err
	}
	return string(u), string(p), nil
}

func (g *dnsGate) handle(c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	r := bufio.NewReader(c)
	user, pass, err := readSOCKSLogin(r, c)
	if err != nil {
		return
	}
	if !g.allowed(user, pass) {
		_, _ = c.Write([]byte{1, 1})
		return
	}
	up, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(g.bridge), 5*time.Second)
	if err != nil {
		_, _ = c.Write([]byte{1, 1})
		return
	}
	defer up.Close()
	_ = up.SetDeadline(time.Now().Add(15 * time.Second))
	msg := []byte{5, 1, 2, 1, byte(len(user))}
	msg = append(msg, user...)
	msg = append(msg, byte(len(pass)))
	msg = append(msg, pass...)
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
	_ = c.SetDeadline(time.Time{})
	_ = up.SetDeadline(time.Time{})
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
