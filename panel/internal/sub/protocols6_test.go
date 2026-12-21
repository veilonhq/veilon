package sub

import (
	"bytes"
	"encoding/base64"
	"net/url"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/veilonhq/veilon/panel/internal/certs"
	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/inbounds"
)

func p6Proxies(t *testing.T, ex Extras) map[string]Proxy {
	t.Helper()
	mk := func(v inbounds.View) inbounds.View {
		if err := inbounds.Normalize(&v); err != nil {
			t.Fatalf("%s: %v", v.Protocol, err)
		}
		if v.TLS != nil {
			v.TLS.CertID = certID(9)
			v.TLS.SNI = "srv.example.com"
			v.TLS.AllowInsecure = true
		}
		return v
	}
	ibs := []inbounds.View{
		mk(inbounds.View{ID: 41, Remark: "HY1", Protocol: inbounds.Hysteria1, Port: 9441, Settings: inbounds.Settings{ObfsPassword: "ob", UpMbps: 20, DownMbps: 80}}),
		mk(inbounds.View{ID: 42, Remark: "Mieru", Protocol: inbounds.Mieru, Port: 9442, Settings: inbounds.Settings{Multiplexing: "MULTIPLEXING_HIGH"}}),
		mk(inbounds.View{ID: 43, Remark: "SQ", Protocol: inbounds.ShadowQUIC, Port: 9443, Settings: inbounds.Settings{HandshakeServer: "www.google.com"}}),
		mk(inbounds.View{ID: 44, Remark: "TT", Protocol: inbounds.TrustTunnel, Port: 9444}),
		mk(inbounds.View{ID: 45, Remark: "TT3", Protocol: inbounds.TrustTunnel, Port: 9445, Settings: inbounds.Settings{Upstream: "http3"}}),
	}
	ps := BuildProxiesX(user(), ibs, db.Settings{ServerAddress: "srv.example.com"}, "h", ex)
	out := map[string]Proxy{}
	for _, p := range ps {
		out[p.Name] = p
	}
	return out
}

// readVarint reads a QUIC variable-length integer.
func readVarint(t *testing.T, b []byte) (uint64, []byte) {
	t.Helper()
	if len(b) == 0 {
		t.Fatal("short varint")
	}
	n := 1 << (b[0] >> 6)
	v := uint64(b[0] & 0x3f)
	for i := 1; i < n; i++ {
		v = v<<8 | uint64(b[i])
	}
	return v, b[n:]
}

func ttFields(t *testing.T, link string) map[uint64][]byte {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(link, "tt://?"))
	if err != nil || !strings.HasPrefix(link, "tt://?") {
		t.Fatalf("tt link %s: %v", link, err)
	}
	f := map[uint64][]byte{}
	for len(raw) > 0 {
		var tag, n uint64
		tag, raw = readVarint(t, raw)
		n, raw = readVarint(t, raw)
		f[tag], raw = raw[:n], raw[n:]
	}
	return f
}

func TestAppendVarint(t *testing.T) {
	for _, c := range []struct {
		v    uint64
		want []byte
	}{{0, []byte{0}}, {63, []byte{63}}, {64, []byte{0x40, 64}}, {16383, []byte{0x7f, 0xff}}, {16384, []byte{0x80, 0, 0x40, 0}}, {1 << 30, []byte{0xc0, 0, 0, 0, 0x40, 0, 0, 0}}} {
		if got := appendVarint(nil, c.v); !bytes.Equal(got, c.want) {
			t.Fatalf("%d: %x want %x", c.v, got, c.want)
		}
	}
}

func TestProtocols6Outputs(t *testing.T) {
	cp, _, _ := certs.GenerateSelfSigned("srv.example.com")
	pins, _ := certs.PinsOf(cp)
	ps := p6Proxies(t, Extras{Pins: map[int64]certs.Pins{9: pins}})
	u := user()
	hy, mi, sq, tt, tt3 := ps["HY1"], ps["Mieru"], ps["SQ"], ps["TT"], ps["TT3"]

	// Hysteria v1 URI.
	hl, err := url.Parse(URI(&hy))
	if err != nil || hl.Scheme != "hysteria" || hl.Host != "srv.example.com:9441" || hl.Fragment != "HY1" {
		t.Fatalf("hysteria link %s", URI(&hy))
	}
	q := hl.Query()
	if q.Get("auth") != u.Password || q.Get("peer") != "srv.example.com" || q.Get("upmbps") != "20" || q.Get("downmbps") != "80" ||
		q.Get("obfs") != "xplus" || q.Get("obfsParam") != "ob" || q.Get("alpn") != "hysteria" || q.Get("insecure") != "1" || q.Get("protocol") != "udp" {
		t.Fatalf("hysteria query %v", q)
	}
	// Mieru simple link.
	ml, err := url.Parse(URI(&mi))
	if err != nil || ml.Scheme != "mierus" || ml.Hostname() != "srv.example.com" || ml.User.Username() != xrayEmail(u) {
		t.Fatalf("mieru link %s", URI(&mi))
	}
	if pw, _ := ml.User.Password(); pw != u.Password {
		t.Fatal("mieru password")
	}
	if mq := ml.Query(); mq.Get("port") != "9442" || mq.Get("protocol") != "TCP" || mq.Get("multiplexing") != "MULTIPLEXING_HIGH" || mq.Get("profile") != "Mieru" {
		t.Fatalf("mieru query %v", mq)
	}
	// ShadowQUIC has no share link.
	if URI(&sq) != "" {
		t.Fatal("ShadowQUIC has no share-link standard")
	}
	// TrustTunnel deep link: TLV fields, the self-signed leaf embedded.
	f := ttFields(t, URI(&tt))
	if !bytes.Equal(f[0x00], []byte{1}) || string(f[0x01]) != "srv.example.com" || string(f[0x02]) != "srv.example.com:9444" ||
		string(f[0x05]) != xrayEmail(u) || string(f[0x06]) != u.Password || !bytes.Equal(f[0x09], []byte{1}) || string(f[0x0C]) != "TT" {
		t.Fatalf("tt fields %q", f)
	}
	if !bytes.Equal(f[0x08], pins.LeafDER) {
		t.Fatal("tt link must carry the self-signed certificate")
	}
	if f3 := ttFields(t, URI(&tt3)); !bytes.Equal(f3[0x09], []byte{2}) {
		t.Fatalf("http3-only link must use HTTP/3: %v", f3[0x09])
	}
	// A CA certificate (verification on): no certificate in the link.
	tt.Insecure, tt.CertDER = false, nil
	if _, ok := ttFields(t, URI(&tt))[0x08]; ok {
		t.Fatal("CA certificate must not be embedded")
	}

	// Outputs: Clash has all four; sing-box only Hysteria v1; Xray none.
	all := []Proxy{hy, mi, sq, ps["TT"], tt3}
	for _, p := range all {
		if !ClashSupported(&p) {
			t.Fatalf("clash: %s", p.Protocol)
		}
		if XraySupported(&p) {
			t.Fatalf("xray: %s", p.Protocol)
		}
		if SingboxSupported(&p) != (p.Protocol == inbounds.Hysteria1) {
			t.Fatalf("sing-box: %s", p.Protocol)
		}
	}
	b, err := Clash(all)
	if err != nil {
		t.Fatal(err)
	}
	var cl struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(b, &cl); err != nil {
		t.Fatal(err)
	}
	by := map[string]map[string]any{}
	for _, p := range cl.Proxies {
		by[p["name"].(string)] = p
	}
	if h := by["HY1"]; h["type"] != "hysteria" || h["auth-str"] != u.Password || h["up"] != "20 Mbps" || h["down"] != "80 Mbps" || h["obfs"] != "ob" || h["protocol"] != "udp" {
		t.Fatalf("clash hysteria %v", h)
	}
	if m := by["Mieru"]; m["type"] != "mieru" || m["transport"] != "TCP" || m["multiplexing"] != "MULTIPLEXING_HIGH" || m["username"] != xrayEmail(u) || m["port"] != 9442 {
		t.Fatalf("clash mieru %v", m)
	}
	if s := by["SQ"]; s["type"] != "shadowquic" || s["sni"] != "www.google.com" || s["password"] != u.Password || s["congestion-controller"] != "bbr" {
		t.Fatalf("clash shadowquic %v", s)
	}
	if x := by["TT"]; x["type"] != "trusttunnel" || x["username"] != xrayEmail(u) || x["quic"] != nil {
		t.Fatalf("clash trusttunnel %v", x)
	}
	if x := by["TT3"]; x["quic"] != true {
		t.Fatalf("clash trusttunnel http3 %v", x)
	}
}
