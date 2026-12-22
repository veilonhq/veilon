package veiloncore

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/proxy"
)

// TestMihomoLive115 runs only with a real Veilon test server (not in CI):
//
//	VEILON_LIVE_SUB_FILE   file with the default subscription body
//	VEILON_LIVE_CLASH_FILE file with the ?format=clash body
//	VEILON_LIVE_EXPECT_IP  the exit IP every profile must show
//
// For every Mieru / ShadowQUIC / TrustTunnel profile (and TrustTunnel over
// HTTP/3 too) it checks: the sidecar's exit IP, the ping (urlTest), and the
// proxy mode (a sing-box session with a local mixed port).
func TestMihomoLive115(t *testing.T) {
	sf, cf, want := os.Getenv("VEILON_LIVE_SUB_FILE"), os.Getenv("VEILON_LIVE_CLASH_FILE"), os.Getenv("VEILON_LIVE_EXPECT_IP")
	if cf == "" || want == "" {
		t.Skip("live test: set VEILON_LIVE_CLASH_FILE and VEILON_LIVE_EXPECT_IP")
	}
	var ps []*Profile
	for _, f := range []string{sf, cf} {
		if f == "" {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range ParseContent(string(b)).Profiles {
			if CoreOf(p) == CoreMihomo {
				ps = append(ps, p)
				if p.Type == TypeTrustTunnel && !p.Quic {
					q := *p
					q.Quic, q.Name = true, p.Name+" (HTTP/3)"
					ps = append(ps, &q)
				}
			}
		}
	}
	if len(ps) == 0 {
		t.Fatal("no mihomo profiles")
	}
	for _, p := range ps {
		label := fmt.Sprintf("%s/%s/quic=%v/src=%s", p.Type, p.Name, p.Quic, map[bool]string{true: "link", false: "clash"}[p.Link != ""])
		t.Run(label, func(t *testing.T) {
			// 1) Sidecar exit IP.
			s, err := startMihomo(p)
			if err != nil {
				t.Fatal(err)
			}
			ip, err := ipViaSocks(fmt.Sprintf("127.0.0.1:%d", s.socks.Port()), &proxy.Auth{User: s.socks.user, Password: s.socks.pass})
			s.Close()
			if err != nil {
				t.Fatalf("exit ip: %v", err)
			}
			if ip != want {
				t.Fatalf("exit ip mismatch")
			}
			// 2) Ping through sing-box + sidecar.
			ms, err := urlTest(p, DefaultSettings(), "http://www.google.com/generate_204", 10*time.Second)
			if err != nil || ms <= 0 {
				t.Fatalf("ping: %d %v", ms, err)
			}
			// 3) Proxy mode: sing-box session with a local mixed port.
			port, _ := freePort()
			st := DefaultSettings()
			st.MixedPort = port
			ss, err := newSession(p, st, nil, false)
			if err != nil {
				t.Fatalf("session: %v", err)
			}
			defer ss.Close()
			ip2, err := ipViaHTTPProxy(port)
			if err != nil || ip2 != want {
				t.Fatalf("proxy mode: %v (match=%v)", err, ip2 == want)
			}
			t.Logf("ok: ping %d ms", ms)
		})
	}
}

func ipViaSocks(addr string, auth *proxy.Auth) (string, error) {
	d, err := proxy.SOCKS5("tcp", addr, auth, proxy.Direct)
	if err != nil {
		return "", err
	}
	cd := d.(proxy.ContextDialer)
	return getIP(&http.Transport{DialContext: cd.DialContext})
}

func ipViaHTTPProxy(port int) (string, error) {
	u, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	return getIP(&http.Transport{Proxy: http.ProxyURL(u), DialContext: (&net.Dialer{}).DialContext})
}

func getIP(tr *http.Transport) (string, error) {
	c := &http.Client{Transport: tr, Timeout: 20 * time.Second}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://api.ipify.org", nil)
	r, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	return strings.TrimSpace(string(b)), err
}
