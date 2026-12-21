package cores

import (
	"encoding/binary"
	"io"
	"net"
	"strconv"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func txtOf(t *testing.T, b []byte) (dnsmessage.RCode, bool, []string) {
	t.Helper()
	var m dnsmessage.Message
	if err := m.Unpack(b); err != nil {
		t.Fatalf("unpack: %v", err)
	}
	var out []string
	for _, a := range m.Answers {
		if x, ok := a.Body.(*dnsmessage.TXTResource); ok {
			out = append(out, x.TXT...)
		}
	}
	return m.Header.RCode, m.Header.Authoritative, out
}

func udpAsk(t *testing.T, port int, name string) []byte {
	t.Helper()
	c, err := net.Dial("udp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Write(dnsQuery(t, name)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4096)
	n, err := c.Read(buf)
	if err != nil {
		t.Fatalf("no answer for %s: %v", name, err)
	}
	return buf[:n]
}

// A probe on a port no DNS tunnel uses: the router listens just for it,
// answers the probe name on UDP and TCP, refuses other names, counts the
// hits and stops listening at stop.
func TestDNSHubProbeAlone(t *testing.T) {
	h := NewDNSHub(0)
	defer h.Close()
	port := freeUDPPort(t)
	stop, hits, err := h.StartProbe(port, "vpABC.t.example.com", "veilon-probe=abc")
	if err != nil {
		t.Fatal(err)
	}
	rc, aa, txt := txtOf(t, udpAsk(t, port, "VPabc.T.example.com")) // resolvers randomize case
	if rc != dnsmessage.RCodeSuccess || !aa || len(txt) != 1 || txt[0] != "veilon-probe=abc" {
		t.Fatalf("probe answer %v %v %v", rc, aa, txt)
	}
	rc, _, _ = txtOf(t, udpAsk(t, port, "other.t.example.com"))
	if rc != dnsmessage.RCodeRefused {
		t.Fatalf("other name: %v", rc)
	}
	// TCP.
	tc, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	q := dnsQuery(t, "vpabc.t.example.com")
	_ = tc.SetDeadline(time.Now().Add(2 * time.Second))
	_, _ = tc.Write(append([]byte{byte(len(q) >> 8), byte(len(q))}, q...))
	var lb [2]byte
	if _, err := io.ReadFull(tc, lb[:]); err != nil {
		t.Fatal(err)
	}
	resp := make([]byte, binary.BigEndian.Uint16(lb[:]))
	_, _ = io.ReadFull(tc, resp)
	tc.Close()
	if _, _, txt := txtOf(t, resp); len(txt) != 1 {
		t.Fatalf("tcp probe answer %v", txt)
	}
	if u, tc := hits(); u != 1 || tc != 1 {
		t.Fatalf("hits udp %d tcp %d", u, tc)
	}
	stop()
	stop() // twice is fine
	if h.Listening(port) {
		t.Fatal("still listening after stop")
	}
	c, err := net.ListenPacket("udp", ":"+strconv.Itoa(port))
	if err != nil {
		t.Fatalf("port not released: %v", err)
	}
	c.Close()
}

// With DNS tunnels on the port, the probe name is answered before the
// routes and stop leaves the router listening; routes changing while a
// probe runs do not close the probe's listener.
func TestDNSHubProbeShared(t *testing.T) {
	h := NewDNSHub(0)
	defer h.Close()
	pa, ca := fakeTunnel(t, 0xA1)
	defer ca.Close()
	port := freeUDPPort(t)
	h.SetRoutes("dnstt", []DNSRoute{{Tag: "inbound-1", Port: port, Domain: "t.example.com", Backend: pa}})
	for i := 0; i < 50 && !h.Listening(port); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	stop, hits, err := h.StartProbe(port, "vpx.t.example.com", "veilon-probe=x")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, txt := txtOf(t, udpAsk(t, port, "vpx.t.example.com")); len(txt) != 1 {
		t.Fatalf("probe not answered first: %v", txt)
	}
	if u, tc := hits(); u != 1 || tc != 0 {
		t.Fatalf("hits udp %d tcp %d", u, tc)
	}
	if b := udpAsk(t, port, "data.t.example.com"); b[len(b)-1] != 0xA1 {
		t.Fatal("tunnel query not routed")
	}
	stop()
	if !h.Listening(port) {
		t.Fatal("router stopped with a tunnel on the port")
	}
	// Probe alone, then the last route goes away: the listener stays for
	// the probe until stop.
	port2 := freeUDPPort(t)
	h.SetRoutes("vaydns", []DNSRoute{{Tag: "inbound-2", Port: port2, Domain: "v.example.com", Backend: pa}})
	stop2, _, err := h.StartProbe(port2, "vpy.v.example.com", "veilon-probe=y")
	if err != nil {
		t.Fatal(err)
	}
	h.SetRoutes("vaydns", nil)
	if !h.Listening(port2) {
		t.Fatal("probe listener closed by SetRoutes")
	}
	stop2()
	if h.Listening(port2) {
		t.Fatal("listener left after the probe")
	}
}

// A port another program holds: StartProbe fails and leaves nothing.
func TestDNSHubProbeBusy(t *testing.T) {
	h := NewDNSHub(0)
	h.Addrs = func() []net.IP { return []net.IP{net.IPv4(127, 0, 0, 1)} }
	defer h.Close()
	c, err := net.ListenPacket("udp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	port := c.LocalAddr().(*net.UDPAddr).Port
	if _, _, err := h.StartProbe(port, "vpz.t.example.com", "x"); err == nil {
		t.Fatal("probe started on a busy port")
	}
	if h.Listening(port) || len(h.Status()) != 0 {
		t.Fatalf("listener left: %v", h.Status())
	}
}
