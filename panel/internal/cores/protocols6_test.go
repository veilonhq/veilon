package cores

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/veilonhq/veilon/panel/internal/inbounds"
	"github.com/veilonhq/veilon/panel/internal/xray"
)

// add6 adds a normalized inbound served to the input's two users.
func add6(t *testing.T, in *xray.Input, v inbounds.View) *inbounds.View {
	t.Helper()
	if err := inbounds.Normalize(&v); err != nil {
		t.Fatalf("%s: %v", v.Protocol, err)
	}
	if v.TLS != nil {
		one := int64(1)
		v.TLS.CertID = &one
	}
	in.Inbounds = append(in.Inbounds, v)
	in.Users[v.ID] = in.Users[1]
	return &in.Inbounds[len(in.Inbounds)-1]
}

func TestMihomoConfig(t *testing.T) {
	in := input(t)
	if b, _ := MihomoConfig(in, 30555); b != nil {
		t.Fatal("no Mieru/ShadowQUIC inbound: expected nil config")
	}
	add6(t, in, inbounds.View{ID: 21, Remark: "mieru", Protocol: inbounds.Mieru, Port: 32021})
	add6(t, in, inbounds.View{ID: 22, Remark: "sq", Protocol: inbounds.ShadowQUIC, Port: 32022, Settings: inbounds.Settings{HandshakeServer: "www.google.com"}})
	in.Policy.BlockedIPs = map[string][]string{"7.alice": {"203.0.113.9"}}
	b, err := MihomoConfig(in, 30555)
	if err != nil || b == nil {
		t.Fatal(err)
	}
	var cfg struct {
		Listeners []map[string]any `json:"listeners"`
		Proxies   []map[string]any `json:"proxies"`
		Rules     []string         `json:"rules"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Listeners) != 2 {
		t.Fatalf("listeners %v", cfg.Listeners)
	}
	m, sq := cfg.Listeners[0], cfg.Listeners[1]
	if m["type"] != "mieru" || m["transport"] != "TCP" || m["port"].(float64) != 32021 || m["listen"] != "::" {
		t.Fatalf("mieru %v", m)
	}
	if u := m["users"].(map[string]any); u["7.alice"] != "pw7" || u["8.bob"] != "pw8" {
		t.Fatalf("mieru users %v", u)
	}
	if sq["type"] != "shadowquic" || sq["congestion-controller"] != "bbr" || sq["jls-upstream"].(map[string]any)["addr"] != "www.google.com:443" {
		t.Fatalf("shadowquic %v", sq)
	}
	if len(sq["users"].([]any)) != 2 {
		t.Fatalf("shadowquic users %v", sq["users"])
	}
	// One bridge proxy per user (not per inbound), with the user's login.
	if len(cfg.Proxies) != 2 || cfg.Proxies[0]["name"] != "u-7" || cfg.Proxies[0]["username"] != "7.alice" || cfg.Proxies[0]["port"].(float64) != 30555 || cfg.Proxies[0]["udp"] != true {
		t.Fatalf("proxies %v", cfg.Proxies)
	}
	rules := strings.Join(cfg.Rules, "\n")
	for _, want := range []string{"AND,((IN-USER,7.alice),(SRC-IP-CIDR,203.0.113.9/32)),REJECT", "IN-USER,7.alice,u-7", "IN-USER,8.bob,u-8"} {
		if !strings.Contains(rules, want) {
			t.Fatalf("rules lack %q:\n%s", want, rules)
		}
	}
	if cfg.Rules[len(cfg.Rules)-1] != "MATCH,REJECT" {
		t.Fatalf("last rule %s", cfg.Rules[len(cfg.Rules)-1])
	}
	// The block rule comes before the user's route.
	if strings.Index(rules, "SRC-IP-CIDR,203.0.113.9") > strings.Index(rules, "IN-USER,7.alice,u-7") {
		t.Fatal("block rule after the route")
	}
}

func TestSingboxHysteria1(t *testing.T) {
	in := input(t)
	add6(t, in, inbounds.View{ID: 23, Remark: "hy1", Protocol: inbounds.Hysteria1, Port: 32023, Settings: inbounds.Settings{ObfsPassword: "ob", UpMbps: 30, DownMbps: 60}})
	b, err := SingboxConfig(in, 30555)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Inbounds []map[string]any `json:"inbounds"`
	}
	_ = json.Unmarshal(b, &cfg)
	var h map[string]any
	for _, ib := range cfg.Inbounds {
		if ib["tag"] == "inbound-23" {
			h = ib
		}
	}
	if h == nil || h["type"] != "hysteria" || h["obfs"] != "ob" || h["up_mbps"].(float64) != 30 || h["down_mbps"].(float64) != 60 {
		t.Fatalf("hysteria v1 %v", h)
	}
	u := h["users"].([]any)[0].(map[string]any)
	if u["name"] != "7.alice" || u["auth_str"] != "pw7" {
		t.Fatalf("hysteria v1 user %v", u)
	}
	alpn := h["tls"].(map[string]any)["alpn"].([]any)
	if len(alpn) != 1 || alpn[0] != "hysteria" {
		t.Fatalf("alpn %v", alpn)
	}
}

func TestTrustTunnelFiles(t *testing.T) {
	in := input(t)
	both := add6(t, in, inbounds.View{ID: 24, Remark: "tt", Protocol: inbounds.TrustTunnel, Port: 32024})
	both.TLS.SNI = "tt.example.com"
	f := TrustTunnelFiles(both, in, "/d/inbound-24", 40001)
	if f == nil {
		t.Fatal("nil files")
	}
	vpn := string(f.VPN)
	for _, want := range []string{`listen_address = "0.0.0.0:32024"`, "[listen_protocols.http2]", "[listen_protocols.quic]",
		`credentials_file = "/d/inbound-24/credentials.toml"`, "[forward_protocol.socks5]", `address = "127.0.0.1:40001"`, "extended_auth = true",
		"allow_private_network_connections = false"} {
		if !strings.Contains(vpn, want) {
			t.Fatalf("vpn.toml lacks %q:\n%s", want, vpn)
		}
	}
	if !strings.Contains(string(f.Hosts), `hostname = "tt.example.com"`) {
		t.Fatalf("hosts %s", f.Hosts)
	}
	cred := string(f.Credentials)
	if !strings.Contains(cred, `username = "7.alice"`) || !strings.Contains(cred, `password = "pw8"`) || strings.Count(cred, "[[client]]") != 2 {
		t.Fatalf("credentials %s", cred)
	}
	h3 := add6(t, in, inbounds.View{ID: 25, Remark: "tt3", Protocol: inbounds.TrustTunnel, Port: 32025, Listen: "::", Settings: inbounds.Settings{Upstream: "http3"}})
	v3 := string(TrustTunnelFiles(h3, in, "/d", 1).VPN)
	if strings.Contains(v3, "http2") || !strings.Contains(v3, "[listen_protocols.quic]") || !strings.Contains(v3, `"[::]:32025"`) {
		t.Fatalf("http3 only:\n%s", v3)
	}
	h2 := add6(t, in, inbounds.View{ID: 26, Remark: "tt2", Protocol: inbounds.TrustTunnel, Port: 32026, Settings: inbounds.Settings{Upstream: "http2"}})
	if v := string(TrustTunnelFiles(h2, in, "/d", 1).VPN); strings.Contains(v, "quic") {
		t.Fatalf("http2 only:\n%s", v)
	}
	// No users: a file nobody can sign in with.
	in.Users[26] = nil
	if c := string(TrustTunnelFiles(h2, in, "/d", 1).Credentials); strings.Contains(c, "[[client]]") {
		t.Fatalf("no users: %s", c)
	}
	// Missing certificate: nothing to run.
	nine := int64(9)
	h2.TLS.CertID = &nine
	if TrustTunnelFiles(h2, in, "/d", 1) != nil {
		t.Fatal("missing certificate must skip the inbound")
	}
}

// ttHello is what the endpoint sends the gate: greeting with method 0x80,
// then the extended login (version 1, TLVs, end).
func ttHello(user, pass string, ip net.IP) []byte {
	var b bytes.Buffer
	b.Write([]byte{5, 2, 0, 0x80, 1})
	tlv := func(typ byte, v []byte) {
		b.WriteByte(typ)
		b.Write([]byte{byte(len(v) >> 8), byte(len(v))})
		b.Write(v)
	}
	if ip != nil {
		if v4 := ip.To4(); v4 != nil {
			ip = v4
		}
		tlv(0x02, ip)
	}
	tlv(0x04, []byte(base64.StdEncoding.EncodeToString([]byte(user+":"+pass))))
	b.Write([]byte{0, 0, 0})
	return b.Bytes()
}

func TestReadTTLogin(t *testing.T) {
	var w bytes.Buffer
	l, err := readTTLogin(bufio.NewReader(bytes.NewReader(ttHello("7.alice", "p:w", net.ParseIP("2001:db8::1")))), &w)
	if err != nil || l.User != "7.alice" || l.Pass != "p:w" || l.ClientIP != "2001:db8::1" {
		t.Fatalf("%+v %v", l, err)
	}
	if !bytes.Equal(w.Bytes(), []byte{5, 0x80}) {
		t.Fatalf("greeting answer %v", w.Bytes())
	}
	// IPv4 client.
	l, err = readTTLogin(bufio.NewReader(bytes.NewReader(ttHello("8.bob", "x", net.ParseIP("198.51.100.4")))), io.Discard)
	if err != nil || l.ClientIP != "198.51.100.4" {
		t.Fatalf("%+v %v", l, err)
	}
	// Plain SOCKS5 without the extended login is refused.
	w.Reset()
	if _, err := readTTLogin(bufio.NewReader(bytes.NewReader([]byte{5, 1, 2})), &w); err == nil || !bytes.Equal(w.Bytes(), []byte{5, 0xff}) {
		t.Fatalf("plain login accepted: %v %v", err, w.Bytes())
	}
	// No user login.
	if _, err := readTTLogin(bufio.NewReader(bytes.NewReader([]byte{5, 1, 0x80, 1, 0, 0, 0})), io.Discard); err == nil {
		t.Fatal("empty login accepted")
	}
	// Bad base64, wrong version, not SOCKS5.
	for _, b := range [][]byte{{5, 1, 0x80, 1, 4, 0, 2, '!', '!', 0, 0, 0}, {5, 1, 0x80, 2}, {4, 1, 0}} {
		if _, err := readTTLogin(bufio.NewReader(bytes.NewReader(b)), io.Discard); err == nil {
			t.Fatalf("accepted %v", b)
		}
	}
}

// fakeBridge is Xray's loopback SOCKS5 bridge: it checks the login and
// echoes what follows.
func fakeBridge(t *testing.T, users map[string]string) (int, func() []string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var mu sync.Mutex
	var logins []string
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				h := make([]byte, 3)
				if _, err := io.ReadFull(r, h); err != nil || h[0] != 5 || h[2] != 2 {
					return
				}
				_, _ = c.Write([]byte{5, 2})
				v, _ := r.ReadByte()
				ul, _ := r.ReadByte()
				u := make([]byte, ul)
				_, _ = io.ReadFull(r, u)
				pl, _ := r.ReadByte()
				p := make([]byte, pl)
				_, _ = io.ReadFull(r, p)
				if v != 1 || users[string(u)] != string(p) {
					_, _ = c.Write([]byte{1, 1})
					return
				}
				mu.Lock()
				logins = append(logins, string(u))
				mu.Unlock()
				_, _ = c.Write([]byte{1, 0})
				_, _ = io.Copy(c, r)
			}(c)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string{}, logins...) }
}

func TestTTGate(t *testing.T) {
	bridge, logins := fakeBridge(t, map[string]string{"7.alice": "pw7", "8.bob": "pw8"})
	type obs struct {
		id int64
		ip string
	}
	seen := make(chan obs, 8)
	g := &TTGate{BridgePort: bridge, Observe: func(id int64, ip string) { seen <- obs{id, ip} }}
	port, err := g.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if p2, _ := g.Start(); p2 != port {
		t.Fatal("Start must listen once")
	}
	g.SetBlocked(map[string][]string{"8.bob": {" 198.51.100.7 "}})

	dial := func(user, pass, ip string) (net.Conn, []byte) {
		t.Helper()
		c, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := c.Write(ttHello(user, pass, net.ParseIP(ip))); err != nil {
			t.Fatal(err)
		}
		resp := make([]byte, 4)
		n, _ := io.ReadFull(c, resp)
		return c, resp[:n]
	}
	// A good login is passed to the bridge and the data flows (echo).
	c, resp := dial("7.alice", "pw7", "203.0.113.5")
	if !bytes.Equal(resp, []byte{5, 0x80, 1, 0}) {
		t.Fatalf("login answer %v", resp)
	}
	if _, err := c.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 5)
	if _, err := io.ReadFull(c, buf); err != nil || string(buf) != "hello" {
		t.Fatalf("echo %q %v", buf, err)
	}
	c.Close()
	select {
	case o := <-seen:
		if o.id != 7 || o.ip != "203.0.113.5" {
			t.Fatalf("observed %+v", o)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("connection not observed")
	}
	// Wrong password: the bridge refuses, the gate answers failure.
	c, resp = dial("7.alice", "nope", "203.0.113.5")
	c.Close()
	if !bytes.Equal(resp, []byte{5, 0x80, 1, 1}) {
		t.Fatalf("bad password answer %v", resp)
	}
	// A blocked IP never reaches the bridge.
	before := len(logins())
	c, resp = dial("8.bob", "pw8", "198.51.100.7")
	c.Close()
	if !bytes.Equal(resp, []byte{5, 0x80, 1, 1}) || len(logins()) != before {
		t.Fatalf("blocked IP answer %v, bridge logins %v", resp, logins())
	}
	// The same user from another IP works.
	c, resp = dial("8.bob", "pw8", "198.51.100.8")
	c.Close()
	if !bytes.Equal(resp, []byte{5, 0x80, 1, 0}) {
		t.Fatalf("other IP answer %v", resp)
	}
	select {
	case o := <-seen:
		if o.id != 8 || o.ip != "198.51.100.8" {
			t.Fatalf("observed %+v", o)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("connection not observed")
	}
}
