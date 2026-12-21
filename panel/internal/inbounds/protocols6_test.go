package inbounds

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/veilonhq/veilon/panel/internal/certs"
	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/testutil"
)

func TestNormalizeProtocols6(t *testing.T) {
	h := norm(t, View{Remark: "r", Protocol: Hysteria1, Port: 1})
	if h.Settings.UpMbps != 100 || h.Settings.DownMbps != 100 || h.Network != "udp" || h.Security != "tls" || len(h.TLS.ALPN) != 1 || h.TLS.ALPN[0] != "hysteria" {
		t.Fatalf("hysteria1 %+v %+v", h.Settings, h.TLS)
	}
	m := norm(t, View{Remark: "r", Protocol: Mieru, Port: 1})
	if m.Settings.Multiplexing != "MULTIPLEXING_LOW" || m.TLS != nil {
		t.Fatalf("mieru %+v", m.Settings)
	}
	q := norm(t, View{Remark: "r", Protocol: ShadowQUIC, Port: 1, Settings: Settings{HandshakeServer: " WWW.Google.com "}})
	if q.Settings.HandshakeServer != "www.google.com" || q.Settings.HandshakePort != 443 || q.Settings.Congestion != "bbr" || q.Network != "udp" {
		t.Fatalf("shadowquic %+v", q.Settings)
	}
	tt := norm(t, View{Remark: "r", Protocol: TrustTunnel, Port: 1})
	if tt.Settings.Upstream != "both" || tt.Security != "tls" || len(tt.TLS.ALPN) != 0 {
		t.Fatalf("trusttunnel %+v %+v", tt.Settings, tt.TLS)
	}
	for _, c := range []struct {
		v    View
		want string
	}{
		{View{Remark: "r", Protocol: Hysteria1, Port: 1, Settings: Settings{UpMbps: -1}}, "up_mbps"},
		{View{Remark: "r", Protocol: Hysteria1, Port: 1, Settings: Settings{DownMbps: 100001}}, "down_mbps"},
		{View{Remark: "r", Protocol: Hysteria1, Port: 1, Settings: Settings{ObfsPassword: strings.Repeat("x", 129)}}, "obfs_password"},
		{View{Remark: "r", Protocol: Mieru, Port: 1, Settings: Settings{Multiplexing: "MULTIPLEXING_MAX"}}, "multiplexing"},
		{View{Remark: "r", Protocol: ShadowQUIC, Port: 1, Settings: Settings{HandshakeServer: "bad host"}}, "handshake_server"},
		{View{Remark: "r", Protocol: ShadowQUIC, Port: 1, Settings: Settings{HandshakePort: 70000}}, "handshake_port"},
		{View{Remark: "r", Protocol: ShadowQUIC, Port: 1, Settings: Settings{Congestion: "vegas"}}, "congestion"},
		{View{Remark: "r", Protocol: TrustTunnel, Port: 1, Settings: Settings{Upstream: "http1"}}, "upstream"},
	} {
		v := c.v
		if err := Normalize(&v); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %+v: %v (want %s)", c.v.Protocol, c.v.Settings, err, c.want)
		}
	}
	// Engines, transports, main server only.
	for p, e := range map[string]string{Hysteria1: EngineSingbox, Mieru: EngineMihomo, ShadowQUIC: EngineMihomo, TrustTunnel: EngineTT} {
		if Engine(p) != e || !Bridged(p) || NodeCapable(p) {
			t.Errorf("%s: engine %s bridged %v node %v", p, Engine(p), Bridged(p), NodeCapable(p))
		}
	}
	if Bridged(VLESS) || Bridged(AmneziaWG) || Bridged(MTProto) {
		t.Fatal("only sing-box, mihomo and TrustTunnel are bridged")
	}
	for _, c := range []struct {
		v        View
		tcp, udp bool
	}{
		{m, true, false}, {q, false, true}, {h, false, true}, {tt, true, true},
		{norm(t, View{Remark: "r", Protocol: TrustTunnel, Port: 1, Settings: Settings{Upstream: "http2"}}), true, false},
		{norm(t, View{Remark: "r", Protocol: TrustTunnel, Port: 1, Settings: Settings{Upstream: "http3"}}), false, true},
	} {
		if tc, uc := Transports(&c.v); tc != c.tcp || uc != c.udp {
			t.Errorf("%s %s: tcp %v udp %v", c.v.Protocol, c.v.Settings.Upstream, tc, uc)
		}
	}
}

// oldSelfSigned is a self-signed certificate as older Veilon versions made
// them (basic constraints CA:FALSE).
func oldSelfSigned(t *testing.T, domain string) string {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: domain}, DNSNames: []string{domain},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(1, 0, 0), BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestTrustTunnelSelfSigned(t *testing.T) {
	gdb := testutil.DB(t)
	old := db.Cert{Domain: "www.bing.com", Source: "self", CertPEM: oldSelfSigned(t, "www.bing.com"), KeyPEM: "k"}
	gdb.Create(&old)
	made := 0
	svc := &Service{DB: gdb, SelfSigned: func(d string) (int64, error) {
		made++
		cp, kp, err := certs.GenerateSelfSigned(d)
		if err != nil {
			return 0, err
		}
		c := db.Cert{Domain: d, Source: "self", CertPEM: cp, KeyPEM: kp}
		gdb.Create(&c)
		return c.ID, nil
	}}
	mk := func(v View) (*View, error) { v.Enabled = true; return svc.Create(&v) }
	// Other protocols keep reusing the old certificate (they pin it).
	hy, err := mk(View{Remark: "hy", Protocol: Hysteria, Port: 4443})
	if err != nil || *hy.TLS.CertID != old.ID || made != 0 {
		t.Fatalf("hysteria: %v cert %v made %d", err, hy.TLS, made)
	}
	// TrustTunnel gets a new one its apps can trust, once.
	tt, err := mk(View{Remark: "tt", Protocol: TrustTunnel, Port: 4444})
	if err != nil || *tt.TLS.CertID == old.ID || made != 1 {
		t.Fatalf("trusttunnel: %v cert %v made %d", err, tt.TLS, made)
	}
	tt2, err := mk(View{Remark: "tt2", Protocol: TrustTunnel, Port: 4445})
	if err != nil || *tt2.TLS.CertID != *tt.TLS.CertID || made != 1 {
		t.Fatalf("second trusttunnel: %v cert %v made %d", err, tt2.TLS, made)
	}
	// Picking the old certificate for TrustTunnel is refused.
	id := old.ID
	if _, err := mk(View{Remark: "tt3", Protocol: TrustTunnel, Port: 4446, Security: "tls", TLS: &TLS{CertID: &id}}); err == nil || !strings.Contains(err.Error(), "older Veilon") {
		t.Fatalf("old certificate accepted: %v", err)
	}
}
