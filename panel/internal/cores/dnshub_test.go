package cores

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"strconv"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func dnsQuery(t *testing.T, name string) []byte {
	t.Helper()
	n := dnsmessage.MustNewName(name + ".")
	m := dnsmessage.Message{Header: dnsmessage.Header{ID: 0x1234, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: n, Type: dnsmessage.TypeTXT, Class: dnsmessage.ClassINET}}}
	b, err := m.Pack()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fakeTunnel answers every query with its own byte 0xAA appended (so the
// test can tell which backend answered).
func fakeTunnel(t *testing.T, mark byte) (int, *net.UDPConn) {
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, a, err := c.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = c.WriteToUDP(append(append([]byte{}, buf[:n]...), mark), a)
		}
	}()
	return c.LocalAddr().(*net.UDPAddr).Port, c
}

func freeUDPPort(t *testing.T) int {
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := c.LocalAddr().(*net.UDPAddr).Port
	c.Close()
	return p
}

func TestDNSHubRoutes(t *testing.T) {
	h := NewDNSHub(0)
	defer h.Close()
	pa, ca := fakeTunnel(t, 0xA1)
	defer ca.Close()
	pb, cb := fakeTunnel(t, 0xB2)
	defer cb.Close()
	port := freeUDPPort(t)
	h.SetRoutes("dnstt", []DNSRoute{{Tag: "inbound-1", Port: port, Domain: "t.example.com", Backend: pa}})
	h.SetRoutes("vaydns", []DNSRoute{{Tag: "inbound-2", Port: port, Domain: "v.t2.example.com", Backend: pb}})
	for i := 0; i < 50 && !h.Listening(port); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if !h.Listening(port) {
		t.Fatal("not listening")
	}
	c, err := net.Dial("udp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ask := func(name string) []byte {
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := c.Write(dnsQuery(t, name)); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 4096)
		n, err := c.Read(buf)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return buf[:n]
	}
	if r := ask("abc.T.Example.com"); r[len(r)-1] != 0xA1 {
		t.Fatal("dnstt route")
	}
	if r := ask("x.y.v.t2.example.com"); r[len(r)-1] != 0xB2 {
		t.Fatal("vaydns route")
	}
	r := ask("www.example.org")
	var p dnsmessage.Parser
	hd, err := p.Start(r)
	if err != nil || !hd.Response || hd.RCode != dnsmessage.RCodeRefused {
		t.Fatalf("other names: %+v %v", hd, err)
	}
	if h.Seen("t.example.com").IsZero() || !h.Seen("example.org").IsZero() {
		t.Fatal("seen")
	}
	// TCP, pipelined.
	tc, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer tc.Close()
	for _, n := range []string{"a.t.example.com", "b.v.t2.example.com"} {
		q := dnsQuery(t, n)
		_, _ = tc.Write(append([]byte{byte(len(q) >> 8), byte(len(q))}, q...))
	}
	_ = tc.SetDeadline(time.Now().Add(2 * time.Second))
	got := map[byte]bool{}
	br := bufio.NewReader(tc)
	for i := 0; i < 2; i++ {
		var lb [2]byte
		if _, err := io.ReadFull(br, lb[:]); err != nil {
			t.Fatal(err)
		}
		m := make([]byte, binary.BigEndian.Uint16(lb[:]))
		if _, err := io.ReadFull(br, m); err != nil {
			t.Fatal(err)
		}
		got[m[len(m)-1]] = true
	}
	if !got[0xA1] || !got[0xB2] {
		t.Fatalf("tcp answers %v", got)
	}
	// Dropping the routes closes the port.
	h.SetRoutes("dnstt", nil)
	h.SetRoutes("vaydns", nil)
	if h.Listening(port) {
		t.Fatal("still listening")
	}
}

// The gate accepts only the inbound's users and logs them in to the bridge.
func TestDNSGate(t *testing.T) {
	bridge, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	logins := make(chan string, 4)
	go func() {
		for {
			c, err := bridge.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				u, p, err := readSOCKSLogin(r, c)
				if err != nil {
					return
				}
				logins <- u + ":" + p
				_, _ = c.Write([]byte{1, 0})
				b := make([]byte, 5)
				n, _ := io.ReadFull(r, b)
				_, _ = c.Write(b[:n])
			}(c)
		}
	}()
	h := NewDNSHub(bridge.Addr().(*net.TCPAddr).Port)
	defer h.Close()
	gp, err := h.Gate("inbound-1", map[string]string{"1.alice": "pw"})
	if err != nil {
		t.Fatal(err)
	}
	try := func(u, p string) bool {
		c, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(gp))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		msg := []byte{5, 1, 2, 1, byte(len(u))}
		msg = append(append(append(msg, u...), byte(len(p))), p...)
		_, _ = c.Write(msg)
		var resp [4]byte
		if _, err := io.ReadFull(c, resp[:]); err != nil || resp[3] != 0 {
			return false
		}
		_, _ = c.Write([]byte("hello"))
		b := make([]byte, 5)
		_, err = io.ReadFull(c, b)
		return err == nil && string(b) == "hello"
	}
	if !try("1.alice", "pw") {
		t.Fatal("alice refused")
	}
	if got := <-logins; got != "1.alice:pw" {
		t.Fatalf("bridge login %q", got)
	}
	if try("1.alice", "nope") || try("2.bob", "pw") {
		t.Fatal("bad login accepted")
	}
	// No-auth greeting is refused.
	c, _ := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(gp))
	_, _ = c.Write([]byte{5, 1, 0})
	var r [2]byte
	_, _ = io.ReadFull(c, r[:])
	c.Close()
	if r[1] != 0xff {
		t.Fatalf("no-auth answer %v", r)
	}
	h.Gate("inbound-1", map[string]string{})
	if try("1.alice", "pw") {
		t.Fatal("removed user accepted")
	}
}
