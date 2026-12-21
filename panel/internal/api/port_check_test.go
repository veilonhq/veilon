package api

import (
	"context"
	"io"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/veilonhq/veilon/panel/internal/auth"
	"github.com/veilonhq/veilon/panel/internal/cores"
	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/dnstun"
	"github.com/veilonhq/veilon/panel/internal/nodes"
)

const pcAPI = "/secret/api/v1"

// fakeProber stands in for a node agent: it runs the agent's real probe
// against 127.0.0.1 (or reports a closed port) and records the host the
// panel asked it to reach.
type fakeProber struct {
	closed bool
	mu     sync.Mutex
	hosts  []string
}

func (f *fakeProber) PortProbers() []db.Node { return []db.Node{{ID: 1, Name: "probe-node"}} }
func (f *fakeProber) PortProbe(ctx context.Context, n *db.Node, req nodes.PortProbeRequest) (nodes.PortProbeReply, error) {
	f.mu.Lock()
	f.hosts = append(f.hosts, req.Host)
	f.mu.Unlock()
	if f.closed {
		return nodes.PortProbeReply{Error: "timed out"}, nil
	}
	req.Host = "127.0.0.1"
	return nodes.RunPortProbe(ctx, req), nil
}

func pcSetup(t *testing.T) (*client, *Server) {
	c, srv := setup(t)
	st := srv.Settings()
	st.ServerAddress = "127.0.0.1"
	if err := db.SaveSettings(srv.DB, st); err != nil {
		t.Fatal(err)
	}
	srv.ReloadSettings()
	_, r, _ := c.do("POST", pcAPI+"/auth/login", map[string]string{"username": "root", "password": "password123"})
	c.tok = r["token"].(string)
	return c, srv
}

func freeTCPUDP(t *testing.T) int {
	t.Helper()
	for i := 0; i < 20; i++ {
		l, err := net.Listen("tcp", ":0")
		if err != nil {
			t.Fatal(err)
		}
		p := l.Addr().(*net.TCPAddr).Port
		l.Close()
		if u, err := net.ListenPacket("udp", ":"+strconv.Itoa(p)); err == nil {
			u.Close()
			return p
		}
	}
	t.Fatal("no free port")
	return 0
}

func portFree(port int) bool {
	l, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	l.Close()
	u, err := net.ListenPacket("udp", ":"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	u.Close()
	return true
}

func local(m map[string]any) map[string]any    { return m["local"].(map[string]any) }
func external(m map[string]any) map[string]any { return m["external"].(map[string]any) }

func hasHint(m map[string]any, h string) bool {
	for _, x := range m["hints"].([]any) {
		if x == h {
			return true
		}
	}
	return false
}

func TestPortCheckAuthAndValidation(t *testing.T) {
	c, srv := pcSetup(t)
	tok := c.tok
	c.tok = ""
	if code, _, _ := c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "vless", "port": 443}); code != 401 {
		t.Fatalf("unauthenticated: %d", code)
	}
	// A sub-admin without the inbounds permission.
	a, err := auth.CreateAdmin(srv.DB, "sub", "password123", false)
	if err != nil {
		t.Fatal(err)
	}
	srv.DB.Model(a).Update("permissions", `{"users.view":true}`)
	_, r, _ := c.do("POST", pcAPI+"/auth/login", map[string]string{"username": "sub", "password": "password123"})
	c.tok = r["token"].(string)
	if code, _, _ := c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "vless", "port": 443}); code != 403 {
		t.Fatalf("sub-admin without inbounds: %d", code)
	}
	c.tok = tok
	for _, b := range []map[string]any{{"protocol": "vless", "port": 0}, {"protocol": "vless", "port": 70000}, {"protocol": "tun", "port": 1}} {
		if code, _, _ := c.do("POST", pcAPI+"/inbounds/port-check", b); code != 400 {
			t.Fatalf("%v accepted: %d", b, code)
		}
	}
	if code, _, _ := c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "vless", "port": 443, "inbound_id": 99}); code != 404 {
		t.Fatalf("unknown inbound: %d", code)
	}
	if code, _, _ := c.do("GET", pcAPI+"/inbounds/port-check?id=nope", nil); code != 404 {
		t.Fatalf("unknown check id: %d", code)
	}
}

func TestPortCheckBusyAndOwn(t *testing.T) {
	c, srv := pcSetup(t)
	srv.PortProber = &fakeProber{}
	// The panel's own port.
	_, r, _ := c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "vless", "port": 9000})
	if r["status"] != "busy" || local(r)["state"] != "reserved" || !hasHint(r, "free_port") {
		t.Fatalf("reserved: %v", r)
	}
	port := freeTCPUDP(t)
	code, ib, _ := c.do("POST", pcAPI+"/inbounds", map[string]any{"remark": "Main VLESS", "protocol": "vless", "port": port})
	if code != 201 {
		t.Fatalf("create: %d %v", code, ib)
	}
	_, r, _ = c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "trojan", "port": port})
	if r["status"] != "busy" || local(r)["state"] != "inbound" || local(r)["other"] != "Main VLESS" {
		t.Fatalf("other inbound: %v", r)
	}
	// Editing that inbound: its own port is fine. Nothing runs it in the
	// test, so the node finds the port closed: blocked.
	_, r, _ = c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "vless", "port": port, "inbound_id": ib["id"]})
	if local(r)["state"] != "own" || !hasHint(r, "own_port") || r["status"] != "blocked" {
		t.Fatalf("own port: %v", r)
	}
	// Now something listens there (as the inbound's engine would).
	l, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	_, r, _ = c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "vless", "port": port, "inbound_id": ib["id"]})
	if local(r)["state"] != "own" || r["status"] != "open" || external(r)["tcp"] != "open" {
		t.Fatalf("own port reachable: %v", r)
	}
	// Another program on a port no inbound uses.
	_, r, _ = c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "vless", "port": port + 0, "remark": "x"})
	if r["status"] != "busy" {
		t.Fatalf("draft on a used port: %v", r)
	}
	l.Close()
	l2, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	p2 := l2.Addr().(*net.TCPAddr).Port
	_, r, _ = c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "vless", "port": p2})
	if r["status"] != "busy" || local(r)["state"] != "process" || local(r)["proto"] != "tcp" {
		t.Fatalf("process: %v", r)
	}
	if len(local(r)["holders"].([]any)) == 0 || local(r)["process"] == "" {
		t.Fatalf("holder of the test's own socket not named: %v", local(r))
	}
}

func TestPortCheckOpenAndBlocked(t *testing.T) {
	c, srv := pcSetup(t)
	fp := &fakeProber{}
	srv.PortProber = fp
	port := freeTCPUDP(t)
	// address_override and listen never choose what the node dials.
	_, r, _ := c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "vless", "port": port, "address_override": "10.9.9.9"})
	if r["status"] != "open" || local(r)["state"] != "free" || external(r)["tcp"] != "open" || external(r)["udp"] != "" {
		t.Fatalf("tcp open: %v", r)
	}
	if !portFree(port) {
		t.Fatal("probe listener left open")
	}
	// Hysteria 2 is UDP only.
	_, r, _ = c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "hysteria", "port": port})
	if r["status"] != "open" || external(r)["udp"] != "open" || external(r)["tcp"] != "" || r["udp"] != true || r["tcp"] != false {
		t.Fatalf("udp open: %v", r)
	}
	if !portFree(port) {
		t.Fatal("udp probe listener left open")
	}
	for _, h := range fp.hosts {
		if h != "127.0.0.1" {
			t.Fatalf("node dialed %q", h)
		}
	}
	fp.closed = true
	_, r, _ = c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "vless", "port": port})
	if r["status"] != "blocked" || external(r)["tcp"] != "closed" || !hasHint(r, "firewall") || !hasHint(r, "ufw") {
		t.Fatalf("blocked: %v", r)
	}
	if !portFree(port) {
		t.Fatal("listener left open after a failed probe")
	}
	// No prober at all: a local check only.
	srv.PortProber = noProber{}
	_, r, _ = c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "vless", "port": port})
	if r["status"] != "local_only" || !hasHint(r, "no_prober") || external(r)["tcp"] != "untested" {
		t.Fatalf("local only: %v", r)
	}
	_, r, _ = c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "hysteria", "port": port})
	if r["status"] != "local_only" || !hasHint(r, "udp_unverified") {
		t.Fatalf("udp local only: %v", r)
	}
}

type noProber struct{}

func (noProber) PortProbers() []db.Node { return nil }
func (noProber) PortProbe(context.Context, *db.Node, nodes.PortProbeRequest) (nodes.PortProbeReply, error) {
	return nodes.PortProbeReply{}, nil
}

func TestPortCheckBrowser(t *testing.T) {
	c, srv := pcSetup(t)
	srv.PortProber = noProber{}
	port := freeTCPUDP(t)
	_, r, _ := c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "vless", "port": port, "browser": true})
	pr, _ := r["probe"].(map[string]any)
	if r["status"] != "pending" || pr == nil || external(r)["browser"] != "pending" {
		t.Fatalf("pending: %v", r)
	}
	// The browser's fetch (plain HTTP: the test panel has no certificate).
	conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(conn, "GET "+pr["path"].(string)+" HTTP/1.1\r\nHost: x\r\n\r\n")
	_, _ = io.ReadAll(conn)
	conn.Close()
	_, r, _ = c.do("GET", pcAPI+"/inbounds/port-check?id="+pr["id"].(string), nil)
	if r["status"] != "open" || external(r)["browser"] != "reached" || r["probe"] != nil {
		t.Fatalf("browser reached: %v", r)
	}
	if !portFree(port) {
		t.Fatal("listener left open after the browser check")
	}
	// The result is read once.
	if code, _, _ := c.do("GET", pcAPI+"/inbounds/port-check?id="+pr["id"].(string), nil); code != 404 {
		t.Fatalf("second read: %d", code)
	}
	// The browser never arrives (the test client's own IP is the admin's,
	// so it must not connect at all).
	_, r, _ = c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "vless", "port": port, "browser": true})
	pr = r["probe"].(map[string]any)
	_, r, _ = c.do("GET", pcAPI+"/inbounds/port-check?id="+pr["id"].(string), nil)
	if r["status"] != "blocked" || external(r)["browser"] != "not_reached" || !hasHint(r, "browser_network") {
		t.Fatalf("browser not reached: %v", r)
	}
	if !portFree(port) {
		t.Fatal("listener left open")
	}
	// Never collected: closed after the TTL anyway.
	old := PortCheckTTL
	PortCheckTTL = 300 * time.Millisecond
	defer func() { PortCheckTTL = old }()
	_, r, _ = c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "vless", "port": port, "browser": true})
	if r["status"] != "pending" {
		t.Fatalf("pending: %v", r)
	}
	time.Sleep(800 * time.Millisecond)
	if !portFree(port) {
		t.Fatal("listener left open after the TTL")
	}
}

func TestPortCheckRateLimit(t *testing.T) {
	c, srv := pcSetup(t)
	srv.PortProber = noProber{}
	n429 := 0
	for i := 0; i < 12; i++ {
		code, _, _ := c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "vless", "port": 9000})
		if code == 429 {
			n429++
		}
	}
	if n429 != 2 {
		t.Fatalf("429s: %d", n429)
	}
}

func TestPortCheckDNS(t *testing.T) {
	c, srv := pcSetup(t)
	hub := cores.NewDNSHub(0)
	defer hub.Close()
	srv.DNSHub = hub
	port := freeTCPUDP(t)
	oldPort, oldRes := DNSResolverPort, dnstun.Resolvers
	DNSResolverPort = port
	// The "public resolvers" are the router itself: it answers the probe
	// name authoritatively.
	dnstun.Resolvers = []string{"127.0.0.1:" + strconv.Itoa(port)}
	defer func() { DNSResolverPort, dnstun.Resolvers = oldPort, oldRes }()

	_, r, _ := c.do("POST", pcAPI+"/inbounds/port-check", map[string]any{"protocol": "dnstt", "port": port})
	d := r["dns"].(map[string]any)
	if r["status"] != "local_only" || d["result"] != "no_domain" || !hasHint(r, "dns_domain") || local(r)["state"] != "free" {
		t.Fatalf("no domain: %v", r)
	}
	body := map[string]any{"protocol": "dnstt", "port": port, "settings": map[string]any{"domain": "t.example.com"}}
	_, r, _ = c.do("POST", pcAPI+"/inbounds/port-check", body)
	d = r["dns"].(map[string]any)
	if r["status"] != "open" || d["result"] != "open" || d["arrived"].(float64) < 1 || external(r)["udp"] != "open" {
		t.Fatalf("dns open: %v", r)
	}
	if hub.Listening(port) || !portFree(port) {
		t.Fatal("probe responder left open")
	}
	body["port"] = port + 1
	_, r, _ = c.do("POST", pcAPI+"/inbounds/port-check", body)
	if r["dns"].(map[string]any)["result"] != "not_53" || !hasHint(r, "dns_port") {
		t.Fatalf("not 53: %v", r)
	}
	// Another program on the port.
	u, err := net.ListenPacket("udp", ":"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	body["port"] = port
	_, r, _ = c.do("POST", pcAPI+"/inbounds/port-check", body)
	u.Close()
	if r["status"] != "busy" || local(r)["state"] != "process" {
		t.Fatalf("dns busy: %v", r)
	}
}

func TestClassifyDNS(t *testing.T) {
	mk := func(ok, records bool, arrived int, udp int) *portCheckResp {
		r := &portCheckResp{UDP: true, Hints: []string{}, DNS: &pcDNS{RecordsOK: records, Arrived: arrived, ArrivedUDP: udp, ArrivedTCP: arrived - udp,
			Resolvers: []dnstun.ResolverAnswer{{Resolver: "8.8.8.8", OK: ok}, {Resolver: "1.1.1.1"}}}}
		classifyDNS(r)
		finishPortCheck(r)
		return r
	}
	for _, c := range []struct {
		ok, records  bool
		arrived, udp int
		result       string
		status       string
	}{
		{true, false, 1, 1, "open", "open"},
		{true, true, 1, 0, "tcp_only", "partial"}, // the resolver fell back to TCP
		{false, false, 0, 0, "records", "blocked"},
		{false, true, 0, 0, "blocked", "blocked"},
		{false, true, 2, 2, "answer_lost", "blocked"},
		{false, false, 2, 1, "answer_lost", "blocked"},
	} {
		r := mk(c.ok, c.records, c.arrived, c.udp)
		if r.DNS.Result != c.result || r.Status != c.status {
			t.Fatalf("%+v: got %s/%s", c, r.DNS.Result, r.Status)
		}
	}
}
