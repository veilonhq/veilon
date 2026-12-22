package veiloncore

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// 1.0.15: Mieru / TrustTunnel links, Clash mapping, mihomo core selection.
// Only fake credentials and documentation addresses (192.0.2.0/24,
// 2001:db8::/32) are used here.

func TestMieruLink115(t *testing.T) {
	p, err := ParseLink("mierus://45.user%40x:p%2Fa%3Ass@192.0.2.10?multiplexing=MULTIPLEXING_LOW&port=27001&profile=My%20Mieru&protocol=TCP")
	if err != nil {
		t.Fatal(err)
	}
	if p.Type != TypeMieru || p.Server != "192.0.2.10" || p.Port != 27001 || p.Username != "45.user@x" || p.Password != "p/a:ss" ||
		p.Multiplexing != "MULTIPLEXING_LOW" || p.Name != "My Mieru" || p.Security != "none" {
		t.Fatalf("bad profile %+v", p)
	}
	if CoreOf(p) != CoreMihomo {
		t.Fatalf("core %s", CoreOf(p))
	}
	// Round trip.
	l, err := ToLink(p)
	if err != nil {
		t.Fatal(err)
	}
	q, err := ParseLink(l)
	if err != nil || q.ID != p.ID {
		t.Fatalf("round trip: %v %+v", err, q)
	}
	// Optional multiplexing; IPv6; first TCP pair wins; range.
	p, err = ParseLink("mierus://u:p@[2001:db8::1]?port=2000-2010&protocol=TCP&port=3000&protocol=UDP")
	if err != nil || p.Server != "2001:db8::1" || p.Port != 2000 || p.Ports != "2000-2010" || p.Multiplexing != "" || p.Name != "2001:db8::1" {
		t.Fatalf("v6/range: %v %+v", err, p)
	}
	if l := mieruLink(p); !strings.Contains(l, "@[2001:db8::1]?") || !strings.Contains(l, "port=2000-2010") {
		t.Fatalf("v6 export %s", l)
	}
	// UDP only / missing parts.
	for _, bad := range []string{
		"mierus://u:p@192.0.2.1?port=1&protocol=UDP",
		"mierus://u@192.0.2.1?port=1&protocol=TCP",
		"mierus://192.0.2.1?port=1",
		"mierus://u:p@192.0.2.1?protocol=TCP",
		"mierus://u:p@192.0.2.1?port=70000&protocol=TCP",
	} {
		if _, err := ParseLink(bad); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}

func testCertDER(t *testing.T) []byte {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "tt.example"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), DNSNames: []string{"tt.example"}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

func TestVarint115(t *testing.T) {
	for _, v := range []uint64{0, 1, 63, 64, 300, 16383, 16384, 1<<30 - 1, 1 << 30, 1 << 40} {
		b := appendVarint(nil, v)
		got, n, err := readVarint(append(b, 0xAA))
		if err != nil || got != v || n != len(b) {
			t.Fatalf("%d: %v %d %d", v, err, got, n)
		}
	}
	// RFC 9000 A.1 examples.
	for hexv, want := range map[string]uint64{"\x25": 37, "\x7b\xbd": 15293, "\x9d\x7f\x3e\x7d": 494878333} {
		got, _, err := readVarint([]byte(hexv))
		if err != nil || got != want {
			t.Fatalf("% x: %d %v", hexv, got, err)
		}
	}
	if _, _, err := readVarint([]byte{0x40}); err == nil {
		t.Fatal("truncated two-byte varint accepted")
	}
}

func buildTT(fields ...ttField) string {
	var b []byte
	for _, f := range fields {
		b = appendVarint(b, f.tag)
		b = appendVarint(b, uint64(len(f.val)))
		b = append(b, f.val...)
	}
	return "tt://?" + base64.RawURLEncoding.EncodeToString(b)
}

func TestTrustTunnelLink115(t *testing.T) {
	der := testCertDER(t)
	if len(der) < 64 {
		t.Fatalf("cert too short for a two-byte length: %d", len(der))
	}
	link := buildTT(
		ttField{0x00, []byte{0x01}},
		ttField{0x01, []byte("tt.example")},
		ttField{0x02, []byte("192.0.2.20:27003")},
		ttField{0x05, []byte("user1")},
		ttField{0x06, []byte("secret")},
		ttField{0x08, der},
		ttField{0x1234, []byte("future field")}, // unknown, two-byte tag
		ttField{0x09, []byte{0x01}},
		ttField{0x0C, []byte("تونل")},
	)
	p, err := ParseLink(link)
	if err != nil {
		t.Fatal(err)
	}
	if p.Type != TypeTrustTunnel || p.Server != "192.0.2.20" || p.Port != 27003 || p.SNI != "tt.example" || p.Username != "user1" ||
		p.Password != "secret" || p.Quic || p.Name != "تونل" || p.Security != "tls" {
		t.Fatalf("bad profile %+v", p)
	}
	if p.PinSHA256 != certHash(der) {
		t.Fatalf("pin %s", p.PinSHA256)
	}
	raw, _ := base64.StdEncoding.DecodeString(p.CertDER)
	if !bytes.Equal(raw, der) {
		t.Fatal("certificate not kept")
	}
	// The pin, not a blanket skip, reaches mihomo.
	m, err := mihomoProxyMap(p)
	if err != nil || m["fingerprint"] != p.PinSHA256 || m["skip-cert-verify"] != nil || m["quic"] != nil || m["type"] != "trusttunnel" || m["sni"] != "tt.example" {
		t.Fatalf("map %v %v", err, m)
	}
	// Round trip keeps everything (unknown tags dropped).
	l, _ := ToLink(p)
	q, err := ParseLink(l)
	if err != nil || q.ID != p.ID || q.Name != p.Name {
		t.Fatalf("round trip %v %+v", err, q)
	}
	// HTTP/3, IPv6, no certificate (CA-verified), padding tolerated.
	link = buildTT(ttField{0x01, []byte("h.example")}, ttField{0x02, []byte("[2001:db8::5]:443")},
		ttField{0x05, []byte("u")}, ttField{0x06, []byte("p")}, ttField{0x09, []byte{0x02}}) + "=="
	p, err = ParseLink(link)
	if err != nil || !p.Quic || p.Server != "2001:db8::5" || p.Port != 443 || p.PinSHA256 != "" || p.CertDER != "" {
		t.Fatalf("h3: %v %+v", err, p)
	}
	m, _ = mihomoProxyMap(p)
	if m["quic"] != true || m["fingerprint"] != nil || m["skip-cert-verify"] != nil {
		t.Fatalf("h3 map %v", m)
	}
	// Errors: truncated field, missing address, missing password, bad base64.
	full := buildTT(ttField{0x02, []byte("192.0.2.1:1")}, ttField{0x05, []byte("u")}, ttField{0x06, []byte("p")})
	raw, _ = base64.RawURLEncoding.DecodeString(strings.TrimPrefix(full, "tt://?"))
	for _, bad := range []string{
		"tt://?" + base64.RawURLEncoding.EncodeToString(raw[:len(raw)-1]),
		buildTT(ttField{0x05, []byte("u")}, ttField{0x06, []byte("p")}),
		buildTT(ttField{0x02, []byte("192.0.2.1:1")}, ttField{0x05, []byte("u")}),
		"tt://?!!!",
		"tt://?",
	} {
		if _, err := ParseLink(bad); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}

const clash115 = `proxies:
    - name: M
      type: mieru
      server: 192.0.2.30
      port: 27001
      password: pw
      udp: true
      username: us
      transport: TCP
      multiplexing: MULTIPLEXING_LOW
    - name: S
      type: shadowquic
      server: 192.0.2.30
      port: 27002
      password: pw
      udp: true
      sni: www.example.com
      alpn:
        - h3
      username: us
      congestion-controller: bbr
    - name: T
      type: trusttunnel
      server: 192.0.2.30
      port: 27003
      password: pw
      udp: true
      sni: tt.example
      username: us
      quic: true
      fingerprint: 1FA579D0107CAB6324AB4CD023DCB1B44DAF80E272D8D50467DF2A7D4A25C759
    - name: MU
      type: mieru
      server: 192.0.2.30
      port: 27009
      username: us
      password: pw
      transport: UDP
    - name: V
      type: vless
      server: 192.0.2.31
      port: 443
      uuid: 11111111-2222-3333-4444-555555555555
proxy-groups:
    - name: Proxy
      type: select
      proxies: [M, S, T]
`

func TestClash115(t *testing.T) {
	r := ParseContent(clash115)
	if len(r.Profiles) != 4 {
		t.Fatalf("got %d profiles: %+v", len(r.Profiles), r)
	}
	by := map[string]*Profile{}
	for _, p := range r.Profiles {
		by[p.Name] = p
	}
	m, s, tt := by["M"], by["S"], by["T"]
	if m == nil || m.Type != TypeMieru || m.Multiplexing != "MULTIPLEXING_LOW" || m.Port != 27001 {
		t.Fatalf("mieru %+v", m)
	}
	if s == nil || s.Type != TypeShadowQUIC || s.SNI != "www.example.com" || s.Congestion != "bbr" || len(s.ALPN) != 1 || s.ALPN[0] != "h3" {
		t.Fatalf("shadowquic %+v", s)
	}
	if tt == nil || tt.Type != TypeTrustTunnel || !tt.Quic || tt.PinSHA256 != "1fa579d0107cab6324ab4cd023dcb1b44daf80e272d8d50467df2a7d4a25c759" {
		t.Fatalf("trusttunnel %+v", tt)
	}
	if by["V"] == nil || by["V"].Type != TypeVLESS {
		t.Fatal("other clash types changed")
	}
	for _, p := range []*Profile{m, s, tt} {
		if CoreOf(p) != CoreMihomo {
			t.Fatalf("%s core %s", p.Type, CoreOf(p))
		}
		if err := checkMihomo(p); err != nil {
			t.Fatalf("%s: %v", p.Type, err)
		}
	}
	mm, _ := mihomoProxyMap(s)
	if mm["congestion-controller"] != "bbr" || mm["udp"] != true {
		t.Fatalf("sq map %v", mm)
	}
	// ShadowQUIC has no share link.
	if _, err := ToLink(s); err == nil {
		t.Fatal("shadowquic link")
	}
	// Same server from a share link and from Clash: one key.
	l, _ := ParseLink("mierus://us:pw@192.0.2.30?port=27001&protocol=TCP&profile=Other")
	if mihomoKey(l) != mihomoKey(m) || mihomoKey(by["V"]) != "" {
		t.Fatal("dedup key")
	}
	// Dry run through prepare picks the mihomo core.
	if _, err := checkProfile(tt, DefaultSettings(), true); err != nil {
		t.Fatalf("checkProfile: %v", err)
	}
	// udp: false is honoured.
	p := profileFromClashMihomo(jm{"type": "mieru", "server": "192.0.2.1", "port": 1, "username": "u", "password": "p", "udp": false})
	if p == nil || !p.NoUDP {
		t.Fatalf("udp false %+v", p)
	}
}

// TestDumpFixture115 writes the core JSON the Dart tests use
// (app/test/fixtures/v115_profiles.json) when VEILON_DUMP115 names a file.
func TestDumpFixture115(t *testing.T) {
	out := os.Getenv("VEILON_DUMP115")
	if out == "" {
		t.Skip("set VEILON_DUMP115")
	}
	r := ParseContent(clash115 + "\n")
	l1, err := ParseLink("mierus://45.user:pw@192.0.2.40?multiplexing=MULTIPLEXING_LOW&port=27001&profile=Mieru%20Link&protocol=TCP")
	if err != nil {
		t.Fatal(err)
	}
	r.Profiles = append(r.Profiles, l1)
	b, _ := json.MarshalIndent(r, "", "  ")
	if err := os.WriteFile(out, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestFetchMerge115: the default body (share links) plus the Clash format
// give each mihomo server once; ShadowQUIC comes only from Clash; the other
// types in the Clash body are not added (as before).
func TestFetchMerge115(t *testing.T) {
	der := testCertDER(t)
	tt := buildTT(ttField{0x01, []byte("tt.example")}, ttField{0x02, []byte("192.0.2.30:27003")},
		ttField{0x05, []byte("us")}, ttField{0x06, []byte("pw")}, ttField{0x08, der}, ttField{0x09, []byte{0x01}}, ttField{0x0C, []byte("T link")})
	base := strings.Join([]string{
		"vless://11111111-2222-3333-4444-555555555555@192.0.2.31:443?security=none&type=tcp#V",
		"mierus://us:pw@192.0.2.30?port=27001&protocol=TCP&profile=M%20link",
		tt,
	}, "\n")
	var formats []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f := r.URL.Query().Get("format")
		formats = append(formats, f)
		switch f {
		case "clash":
			_, _ = w.Write([]byte(clash115))
		case "":
			_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString([]byte(base))))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	res := fetchSubscription(srv.URL+"/sub/x", Device{HWID: "h"}, "", 5*time.Second)
	if res.HTTPStatusCode != 200 {
		t.Fatalf("status %d %v", res.HTTPStatusCode, res.Errors)
	}
	count := map[string]int{}
	names := map[string]string{}
	for _, p := range res.Profiles {
		count[p.Type]++
		names[p.Type] = p.Name
	}
	if count[TypeVLESS] != 1 || count[TypeMieru] != 1 || count[TypeTrustTunnel] != 1 || count[TypeShadowQUIC] != 1 || len(res.Profiles) != 4 {
		t.Fatalf("profiles %v", count)
	}
	if names[TypeMieru] != "M link" || names[TypeTrustTunnel] != "T link" {
		t.Fatalf("share-link entries must win: %v", names)
	}
	for _, p := range res.Profiles {
		if p.Type == TypeTrustTunnel && p.PinSHA256 != certHash(der) {
			t.Fatal("trusttunnel pin from the link certificate")
		}
	}
	if !(len(formats) == 3 && formats[0] == "" && formats[1] == "clash" && formats[2] == "json") {
		t.Fatalf("requests %v (no new request added)", formats)
	}
}
