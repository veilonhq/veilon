package portcheck

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"math/big"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := l.Addr().(*net.TCPAddr).Port
	l.Close()
	return p
}

// bindable reports whether both TCP and UDP of port can be bound again
// (the probe released them).
func bindable(port int) bool {
	l, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	l.Close()
	c, err := net.ListenPacket("udp", ":"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func TestTCPLineAndUDPDatagram(t *testing.T) {
	port := freePort(t)
	p, err := Open(port, Options{TCP: true, UDP: true, AdminID: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// A wrong token proves nothing.
	c, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(c, LinePrefix+"nope\n")
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	b, _ := io.ReadAll(c)
	c.Close()
	if len(b) != 0 || p.Reached("tcp", true) {
		t.Fatalf("wrong token counted: %q %v", b, p.Hits())
	}
	c, _ = net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	_, _ = io.WriteString(c, LinePrefix+p.Token+"\n")
	line, _ := bufio.NewReader(c).ReadString('\n')
	c.Close()
	if strings.TrimSpace(line) != ReplyPrefix+p.Token || !p.Reached("tcp", false) {
		t.Fatalf("tcp probe: %q %v", line, p.Hits())
	}
	if p.Reached("udp", false) {
		t.Fatal("udp reached before any datagram")
	}
	u, _ := net.Dial("udp", "127.0.0.1:"+strconv.Itoa(port))
	_, _ = u.Write([]byte(LinePrefix + p.Token))
	_ = u.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 128)
	n, err := u.Read(buf)
	u.Close()
	if err != nil || string(buf[:n]) != ReplyPrefix+p.Token || !p.WaitReached("udp", time.Second) {
		t.Fatalf("udp probe: %v %q %v", err, buf[:n], p.Hits())
	}
	p.Close()
	if !bindable(port) {
		t.Fatal("port still held after Close")
	}
}

func TestHTTPAndAdminIP(t *testing.T) {
	port := freePort(t)
	p, err := Open(port, Options{TCP: true, AdminID: 1, AdminIP: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// Any connection from the admin's IP counts for the browser (a TLS
	// error may stop it before the path), never as a token.
	c, _ := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	c.Close()
	time.Sleep(100 * time.Millisecond)
	if !p.Reached("tcp", true) || p.Reached("tcp", false) {
		t.Fatalf("admin ip hit: %v", p.Hits())
	}
	c, _ = net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	_, _ = io.WriteString(c, "GET /veilon-port-check/"+p.Token+" HTTP/1.1\r\nHost: x\r\nOrigin: https://panel\r\n\r\n")
	b, _ := io.ReadAll(c)
	c.Close()
	if !strings.HasPrefix(string(b), "HTTP/1.1 200") || !strings.Contains(string(b), "Access-Control-Allow-Origin: *") || !p.Reached("tcp", false) {
		t.Fatalf("http probe: %q %v", b, p.Hits())
	}
}

func selfSigned(t *testing.T) *tls.Config {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "panel"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: k}}}
}

func TestTLSProbe(t *testing.T) {
	port := freePort(t)
	p, err := Open(port, Options{TCP: true, AdminID: 1, TLS: selfSigned(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	c, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(c, "GET /veilon-port-check/"+p.Token+" HTTP/1.1\r\nHost: x\r\n\r\n")
	b, _ := io.ReadAll(c)
	c.Close()
	if !strings.HasPrefix(string(b), "HTTP/1.1 200") || !p.Reached("tcp", false) {
		t.Fatalf("tls probe: %q %v", b, p.Hits())
	}
}

func TestBusyPortAndNothingLeftOpen(t *testing.T) {
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	_, err = Open(port, Options{TCP: true, UDP: true})
	var be *BindError
	if !errors.As(err, &be) || !be.InUse() || be.Proto != "tcp" {
		t.Fatalf("busy tcp: %v", err)
	}
	// UDP busy: the TCP listener opened first must be closed again.
	u, err := net.ListenPacket("udp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	up := u.LocalAddr().(*net.UDPAddr).Port
	_, err = Open(up, Options{TCP: true, UDP: true})
	if !errors.As(err, &be) || be.Proto != "udp" {
		t.Fatalf("busy udp: %v", err)
	}
	tl, err := net.Listen("tcp", ":"+strconv.Itoa(up))
	if err != nil {
		t.Fatalf("tcp side left open after udp bind failed: %v", err)
	}
	tl.Close()
}

func TestTTLClosesListener(t *testing.T) {
	old := TTL
	TTL = 200 * time.Millisecond
	defer func() { TTL = old }()
	port := freePort(t)
	p, err := Open(port, Options{TCP: true, UDP: true})
	if err != nil {
		t.Fatal(err)
	}
	// A connection that never sends anything must not keep it open.
	c, _ := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	defer c.Close()
	select {
	case <-p.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("probe not closed after TTL")
	}
	if !bindable(port) {
		t.Fatal("port still held after TTL")
	}
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil {
		t.Fatal("open connection survived the probe")
	}
}

func TestRegistryLimits(t *testing.T) {
	now := time.Unix(1000, 0)
	g := &Registry{PerMinute: 3, MaxOpen: 2, Now: func() time.Time { return now }}
	for i := 0; i < 3; i++ {
		if err := g.Allow(1); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.Allow(1); !errors.Is(err, ErrRate) {
		t.Fatalf("4th check allowed: %v", err)
	}
	if err := g.Allow(2); err != nil {
		t.Fatalf("other admin limited: %v", err)
	}
	now = now.Add(61 * time.Second)
	if err := g.Allow(1); err != nil {
		t.Fatalf("not allowed after a minute: %v", err)
	}
	a, err := g.Open(freePort(t), Options{TCP: true, AdminID: 1})
	if err != nil {
		t.Fatal(err)
	}
	b, err := g.Open(freePort(t), Options{TCP: true, AdminID: 2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Open(freePort(t), Options{TCP: true, AdminID: 3}); !errors.Is(err, ErrBusy) {
		t.Fatalf("third open probe allowed: %v", err)
	}
	// The same admin's new check replaces its old probe.
	a2, err := g.Open(freePort(t), Options{TCP: true, AdminID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !a.Closed() || a2.Closed() {
		t.Fatal("old probe of admin 1 not closed")
	}
	if g.Take(b.ID, 1) != nil {
		t.Fatal("admin 1 took admin 2's probe")
	}
	if g.Take(b.ID, 2) != b || g.OpenCount() != 1 {
		t.Fatal("take")
	}
	b.Close()
	a2.Close()
}
