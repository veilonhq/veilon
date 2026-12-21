// Package portcheck opens short-lived listeners for the inbound port
// check: while an admin checks a free port, the panel listens on it for a
// few seconds so that a prober outside the server (a node agent, or the
// admin's own browser) can show that the port is reachable from the
// internet. A prober proves it reached this listener with a random token;
// the browser, which cannot always finish a TLS handshake with the
// panel's certificate on a bare IP, also counts when it connects from the
// admin's own address. The listener never forwards or serves anything
// else and is always closed after at most TTL.
package portcheck

import (
	"bufio"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Line is what a node agent sends (TCP) or puts in a datagram (UDP):
// "VEILON-PROBE <token>"; the listener answers "VEILON-OK <token>".
const (
	LinePrefix  = "VEILON-PROBE "
	ReplyPrefix = "VEILON-OK "
)

// TTL is the longest a probe listener stays open.
var TTL = 25 * time.Second

// Hit is one proof that a prober reached the listener.
type Hit struct {
	Proto string `json:"proto"` // tcp | udp
	// Via: "token" (the prober sent the probe's token) or "admin_ip" (a
	// TCP connection from the admin's own address).
	Via  string `json:"via"`
	From string `json:"from"`
}

// Probe is one open probe listener.
type Probe struct {
	ID      string
	Token   string
	Port    int
	AdminID int64
	adminIP net.IP
	tlsCfg  *tls.Config

	mu     sync.Mutex
	hits   []Hit
	tl     net.Listener
	uc     net.PacketConn
	closed bool
	done   chan struct{}
	conns  int
}

// BindError says the port could not be opened for one transport.
type BindError struct {
	Proto string
	Err   error
}

func (e *BindError) Error() string { return e.Proto + ": " + e.Err.Error() }

// InUse reports whether the bind failed because something holds the port.
func (e *BindError) InUse() bool { return errors.Is(e.Err, syscall.EADDRINUSE) }

// Denied reports whether the bind failed for lack of privilege (a port
// below 1024 without CAP_NET_BIND_SERVICE).
func (e *BindError) Denied() bool {
	return errors.Is(e.Err, syscall.EACCES) || errors.Is(e.Err, syscall.EPERM)
}

// Options for Open.
type Options struct {
	TCP, UDP bool
	// AdminID owns the probe; AdminIP is the address the admin's request
	// came from (a TCP connection from it counts as the browser's).
	AdminID int64
	AdminIP string
	// TLS answers TLS ClientHellos with the panel's certificate (nil:
	// plain HTTP only).
	TLS *tls.Config
	// Listen is the host to bind ("" = all addresses).
	Listen string
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Open listens on port for the transports in o and closes itself after
// TTL. A port that cannot be bound returns a *BindError (nothing is left
// open).
func Open(port int, o Options) (*Probe, error) {
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("port must be 1-65535")
	}
	if !o.TCP && !o.UDP {
		return nil, fmt.Errorf("no transport to check")
	}
	p := &Probe{ID: randHex(8), Token: randHex(16), Port: port, AdminID: o.AdminID, adminIP: net.ParseIP(o.AdminIP),
		tlsCfg: o.TLS, done: make(chan struct{})}
	addr := net.JoinHostPort(o.Listen, strconv.Itoa(port))
	if o.TCP {
		l, err := net.Listen("tcp", addr)
		if err != nil {
			return nil, &BindError{Proto: "tcp", Err: err}
		}
		p.tl = l
	}
	if o.UDP {
		c, err := net.ListenPacket("udp", addr)
		if err != nil {
			if p.tl != nil {
				p.tl.Close()
			}
			return nil, &BindError{Proto: "udp", Err: err}
		}
		p.uc = c
	}
	if p.tl != nil {
		go p.serveTCP()
	}
	if p.uc != nil {
		go p.serveUDP()
	}
	time.AfterFunc(TTL, p.Close)
	return p, nil
}

// Close stops the listeners (safe to call more than once).
func (p *Probe) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.closed = true
	// Release the port before Done fires, so whoever waits on Done can bind
	// it again at once.
	if p.tl != nil {
		p.tl.Close()
	}
	if p.uc != nil {
		p.uc.Close()
	}
	close(p.done)
}

// Closed reports whether the probe was closed.
func (p *Probe) Closed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}

// Done is closed when the probe closes.
func (p *Probe) Done() <-chan struct{} { return p.done }

// Hits returns the proofs so far.
func (p *Probe) Hits() []Hit {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Hit(nil), p.hits...)
}

// Reached reports whether a prober reached the listener over proto with
// the token (or, for TCP and when admin is true, from the admin's IP).
func (p *Probe) Reached(proto string, admin bool) bool {
	for _, h := range p.Hits() {
		if h.Proto == proto && (h.Via == "token" || admin && h.Via == "admin_ip") {
			return true
		}
	}
	return false
}

// WaitReached waits up to d for Reached(proto, false).
func (p *Probe) WaitReached(proto string, d time.Duration) bool {
	end := time.Now().Add(d)
	for {
		if p.Reached(proto, false) {
			return true
		}
		if time.Now().After(end) || p.Closed() {
			return p.Reached(proto, false)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (p *Probe) hit(h Hit) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, x := range p.hits {
		if x == h {
			return
		}
	}
	if len(p.hits) < 32 {
		p.hits = append(p.hits, h)
	}
}

func (p *Probe) tokenOK(s string) bool {
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(s)), []byte(p.Token)) == 1
}

const maxConns = 16

func (p *Probe) serveTCP() {
	for {
		c, err := p.tl.Accept()
		if err != nil {
			return
		}
		p.mu.Lock()
		if p.conns >= maxConns || p.closed {
			p.mu.Unlock()
			c.Close()
			continue
		}
		p.conns++
		p.mu.Unlock()
		go func() {
			defer func() {
				p.mu.Lock()
				p.conns--
				p.mu.Unlock()
			}()
			p.handleTCP(c)
		}()
	}
}

// peekConn reads through a bufio.Reader (bytes already peeked included).
type peekConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *peekConn) Read(b []byte) (int, error) { return c.r.Read(b) }

func (p *Probe) handleTCP(c net.Conn) {
	defer c.Close()
	// Never outlive the probe.
	go func() {
		<-p.done
		c.Close()
	}()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	from := ""
	if a, ok := c.RemoteAddr().(*net.TCPAddr); ok {
		from = a.IP.String()
		if p.adminIP != nil && a.IP.Equal(p.adminIP) {
			p.hit(Hit{Proto: "tcp", Via: "admin_ip", From: from})
		}
	}
	r := bufio.NewReaderSize(c, 2048)
	first, err := r.Peek(1)
	if err != nil {
		return
	}
	var conn net.Conn = &peekConn{Conn: c, r: r}
	if first[0] == 0x16 { // TLS handshake record
		if p.tlsCfg == nil {
			return
		}
		tc := tls.Server(conn, p.tlsCfg)
		if err := tc.Handshake(); err != nil {
			return
		}
		conn = tc
		r = bufio.NewReaderSize(tc, 2048)
	} else if b, err := r.Peek(len(LinePrefix)); err == nil && string(b) == LinePrefix {
		line, err := r.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return
		}
		tok := strings.TrimPrefix(strings.TrimSpace(line), strings.TrimSpace(LinePrefix))
		if p.tokenOK(tok) {
			p.hit(Hit{Proto: "tcp", Via: "token", From: from})
			_, _ = io.WriteString(c, ReplyPrefix+p.Token+"\n")
		}
		return
	}
	req, err := http.ReadRequest(r)
	if err != nil {
		return
	}
	ok := false
	if i := strings.LastIndex(req.URL.Path, "/"); i >= 0 && p.tokenOK(req.URL.Path[i+1:]) {
		ok = true
		p.hit(Hit{Proto: "tcp", Via: "token", From: from})
	}
	status := "200 OK"
	body := "ok\n"
	if !ok {
		status, body = "404 Not Found", "not found\n"
	}
	_, _ = io.WriteString(conn, "HTTP/1.1 "+status+"\r\nContent-Type: text/plain\r\nCache-Control: no-store\r\n"+
		"Access-Control-Allow-Origin: *\r\nConnection: close\r\nContent-Length: "+strconv.Itoa(len(body))+"\r\n\r\n"+body)
}

func (p *Probe) serveUDP() {
	buf := make([]byte, 512)
	for {
		n, src, err := p.uc.ReadFrom(buf)
		if err != nil {
			return
		}
		s := string(buf[:n])
		if !strings.HasPrefix(s, LinePrefix) {
			continue
		}
		if p.tokenOK(strings.TrimPrefix(s, LinePrefix)) {
			from := ""
			if a, ok := src.(*net.UDPAddr); ok {
				from = a.IP.String()
			}
			p.hit(Hit{Proto: "udp", Via: "token", From: from})
			_, _ = p.uc.WriteTo([]byte(ReplyPrefix+p.Token), src)
		}
	}
}

// Registry keeps the open probes, limits how many run at once and how
// often one admin may check.
type Registry struct {
	// MaxOpen probes at a time (default 4); PerMinute checks per admin
	// (default 10).
	MaxOpen   int
	PerMinute int
	Now       func() time.Time

	mu     sync.Mutex
	probes map[string]*Probe
	recent map[int64][]time.Time
}

// ErrBusy: too many probes are open right now.
var ErrBusy = errors.New("too many port checks are running; try again in a few seconds")

// ErrRate: the admin checked too often.
var ErrRate = errors.New("too many port checks; wait a minute")

func (g *Registry) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// Allow counts one check for the admin and refuses it above the limit.
func (g *Registry) Allow(admin int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.recent == nil {
		g.recent = map[int64][]time.Time{}
	}
	limit := g.PerMinute
	if limit <= 0 {
		limit = 10
	}
	now := g.now()
	keep := g.recent[admin][:0]
	for _, t := range g.recent[admin] {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	if len(keep) >= limit {
		g.recent[admin] = keep
		return ErrRate
	}
	g.recent[admin] = append(keep, now)
	return nil
}

// Open opens a probe (see Open) when fewer than MaxOpen are open; the
// admin's previous probe is closed first.
func (g *Registry) Open(port int, o Options) (*Probe, error) {
	g.mu.Lock()
	if g.probes == nil {
		g.probes = map[string]*Probe{}
	}
	for id, p := range g.probes {
		if p.Closed() {
			delete(g.probes, id)
		} else if p.AdminID == o.AdminID {
			p.Close()
			delete(g.probes, id)
		}
	}
	max := g.MaxOpen
	if max <= 0 {
		max = 4
	}
	if len(g.probes) >= max {
		g.mu.Unlock()
		return nil, ErrBusy
	}
	g.mu.Unlock()
	p, err := Open(port, o)
	if err != nil {
		return nil, err
	}
	g.mu.Lock()
	g.probes[p.ID] = p
	g.mu.Unlock()
	return p, nil
}

// Take removes and returns the admin's open probe with that id (nil when
// unknown, closed or another admin's).
func (g *Registry) Take(id string, admin int64) *Probe {
	g.mu.Lock()
	defer g.mu.Unlock()
	p := g.probes[id]
	if p == nil || p.AdminID != admin {
		return nil
	}
	delete(g.probes, id)
	return p
}

// Get returns the admin's probe with that id without removing it.
func (g *Registry) Get(id string, admin int64) *Probe {
	g.mu.Lock()
	defer g.mu.Unlock()
	p := g.probes[id]
	if p == nil || p.AdminID != admin {
		return nil
	}
	return p
}

// OpenCount returns how many probes are open.
func (g *Registry) OpenCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, p := range g.probes {
		if !p.Closed() {
			n++
		}
	}
	return n
}
