package tunnel

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func tgz(t *testing.T, name string, body []byte) []byte {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "dir/" + name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(body)
	tw.Close()
	gz.Close()
	return b.Bytes()
}

func TestBinsChecksum(t *testing.T) {
	arc := tgz(t, "faketool", []byte("#!/bin/sh\necho hi\n"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(arc) }))
	defer srv.Close()
	sum := sha256.Sum256(arc)
	Tools["faketool"] = Tool{Name: "faketool", Version: "v1", Bin: "faketool", Assets: map[string]Asset{"amd64": {URL: srv.URL + "/x.tar.gz", SHA256: hex.EncodeToString(sum[:])}}}
	Tools["badtool"] = Tool{Name: "badtool", Version: "v1", Bin: "faketool", Assets: map[string]Asset{"amd64": {URL: srv.URL + "/x.tar.gz", SHA256: strings.Repeat("0", 64)}}}
	defer delete(Tools, "faketool")
	defer delete(Tools, "badtool")
	b := &Bins{Dir: t.TempDir(), Arch: "amd64"}
	p, err := b.Ensure(context.Background(), "faketool")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); !strings.Contains(string(got), "echo hi") {
		t.Fatal("wrong binary")
	}
	if _, err := b.Ensure(context.Background(), "badtool"); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("bad checksum accepted: %v", err)
	}
	if _, err := (&Bins{Dir: t.TempDir(), Arch: "mips"}).Ensure(context.Background(), "faketool"); err == nil {
		t.Fatal("unknown arch accepted")
	}
}

func TestPinnedTools(t *testing.T) {
	for _, n := range []string{Backhaul, Rathole, GOST, "frps", "frpc", "chisel", "hysteria", "sing-box", "udp2raw", "mihomo", "trusttunnel"} {
		tl := Tools[n]
		for _, a := range []string{"amd64", "arm64"} {
			if as, ok := tl.Assets[a]; !ok || len(as.SHA256) != 64 || !strings.HasPrefix(as.URL, "https://github.com/") {
				t.Fatalf("%s %s not pinned", n, a)
			}
		}
	}
}

func TestRenderSecretsAndPorts(t *testing.T) {
	for _, p := range Protocols {
		for _, tr := range Transports(p) {
			o := Options{Transport: tr}
			if err := o.Secrets(p); err != nil {
				t.Fatal(err)
			}
			for _, role := range []string{RoleEntry, RoleExit} {
				s := Side{ID: 7, Protocol: p, Role: role, Peer: "198.51.100.7", ControlPort: 3080, ProbePort: 41000, Options: o,
					Forwards: []Forward{{Listen: 443, Target: "127.0.0.1", TargetPort: 8443, Proto: ProbeL4(p, tr)}}}
				pl, err := Render(s, "/var/lib/x/t7")
				if err != nil {
					t.Fatalf("%s/%s/%s: %v", p, tr, role, err)
				}
				for _, f := range pl.Proc.Files {
					if o.Token != "" && strings.Contains(string(f), o.Token) && pl.Proc.Tool == "" {
						t.Fatal("token in an empty plan")
					}
				}
			}
		}
	}
	// Bad values never reach a config file.
	s := Side{ID: 1, Protocol: Rathole, Role: RoleEntry, ControlPort: 1, ProbePort: 2, Forwards: []Forward{{Listen: 3, Target: "a\"b", TargetPort: 4, Proto: "tcp"}}}
	if _, err := Render(s, "/tmp"); err == nil {
		t.Fatal("quote in target accepted")
	}
	if got := ListensOn(GOST, RoleExit, "relay", 9000, 41000, nil); len(got) != 2 || got[0] != 9000 {
		t.Fatalf("gost exit ports %v", got)
	}
	if got := ListensOn(Backhaul, RoleEntry, "", 3080, 41000, []Forward{{Listen: 443}}); len(got) != 3 {
		t.Fatalf("backhaul entry ports %v", got)
	}
	if got := ListensOn(Backhaul, RoleExit, "", 3080, 41000, []Forward{{Listen: 443}}); len(got) != 1 {
		t.Fatalf("backhaul exit ports %v", got)
	}
}

func TestProxyHeaderRoundTrip(t *testing.T) {
	for _, c := range []struct{ src, dst string }{{"203.0.113.7", "10.0.0.1"}, {"2001:db8::5", "2001:db8::1"}, {"203.0.113.7", "2001:db8::1"}} {
		h := ProxyHeaderV2(&net.TCPAddr{IP: net.ParseIP(c.src), Port: 4321}, &net.TCPAddr{IP: net.ParseIP(c.dst), Port: 443})
		br := bufio.NewReader(bytes.NewReader(append(h, []byte("rest")...)))
		got, err := ReadProxyHeader(br)
		if err != nil || got == nil || !got.IP.Equal(net.ParseIP(c.src)) || got.Port != 4321 {
			t.Fatalf("%v: %v %v", c, got, err)
		}
		if r, _ := io.ReadAll(br); string(r) != "rest" {
			t.Fatalf("payload %q", r)
		}
	}
	br := bufio.NewReader(strings.NewReader("PROXY TCP4 198.51.100.9 10.0.0.1 4444 443\r\nxyz"))
	if got, err := ReadProxyHeader(br); err != nil || got.IP.String() != "198.51.100.9" {
		t.Fatalf("v1: %v %v", got, err)
	}
	br = bufio.NewReader(strings.NewReader("0123456789abcdefNONCE"))
	if got, err := ReadProxyHeader(br); err != nil || got != nil {
		t.Fatalf("no header: %v %v", got, err)
	}
	if r, _ := io.ReadAll(br); string(r) != "0123456789abcdefNONCE" {
		t.Fatalf("no header consumed %q", r)
	}
}

func TestRenderRealIP(t *testing.T) {
	o := Options{Token: "tok", NoisePrivate: "a", NoisePublic: "b", CertPEM: "c", KeyPEM: "k", ProbeSecret: "p"}
	rf := Forward{Listen: 8443, Target: "127.0.0.1", TargetPort: 443, Proto: "tcp", InboundID: 3, RealIP: true}
	pf := Forward{Listen: 9000, Target: "127.0.0.1", TargetPort: 9000, Proto: "tcp"}
	side := func(proto, tr, mode, role string, f ...Forward) Side {
		oo := o
		oo.Transport, oo.Mode = tr, mode
		return Side{ID: 1, Protocol: proto, Role: role, Peer: "198.51.100.1", ControlPort: 2000, ProbePort: 2001, Forwards: f, Options: oo}
	}
	file := func(p Plan, n string) string { return string(p.Proc.Files[n]) }
	// Backhaul native: every tcp forward is real-IP.
	p, err := Render(side(Backhaul, "tcpmux", "", RoleEntry, rf), t.TempDir())
	if err != nil || !strings.Contains(file(p, "backhaul.toml"), "proxy_protocol = true") || len(p.Shims) != 0 {
		t.Fatalf("backhaul native: %v %s %v", err, file(p, "backhaul.toml"), p.Shims)
	}
	// Backhaul with a plain forward, or over ws: shim, no global option.
	for _, s := range []Side{side(Backhaul, "tcp", "", RoleEntry, rf, pf), side(Backhaul, "ws", "", RoleEntry, rf)} {
		p, err = Render(s, t.TempDir())
		cfg := file(p, "backhaul.toml")
		if err != nil || strings.Contains(cfg, "proxy_protocol") || len(p.Shims) != 1 || p.Shims[0].Listen != ":8443" || !strings.Contains(cfg, `"`+strings.TrimPrefix(p.Shims[0].Upstream, "")+`=127.0.0.1:443"`) {
			t.Fatalf("backhaul shim: %v %s %+v", err, cfg, p.Shims)
		}
		if !strings.Contains(cfg, `"9000=127.0.0.1:9000"`) && len(s.Forwards) > 1 {
			t.Fatalf("plain forward lost: %s", cfg)
		}
	}
	// Rathole: shim, the service on 127.0.0.1.
	p, err = Render(side(Rathole, "noise", "", RoleEntry, rf), t.TempDir())
	if err != nil || len(p.Shims) != 1 || !strings.Contains(file(p, "rathole.toml"), `bind_addr = "`+p.Shims[0].Upstream+`"`) {
		t.Fatalf("rathole shim: %v %s %+v", err, file(p, "rathole.toml"), p.Shims)
	}
	// The exit sides run no shim.
	if p, _ = Render(side(Rathole, "noise", "", RoleExit, rf), t.TempDir()); len(p.Shims) != 0 {
		t.Fatal("exit shim")
	}
	// GOST relay: per-service metadata, plain forward untouched.
	p, err = Render(side(GOST, "tls", "relay", RoleEntry, rf, pf), t.TempDir())
	if err != nil || strings.Count(file(p, "gost.json"), `"proxyProtocol": "2"`) != 1 {
		t.Fatalf("gost: %v %s", err, file(p, "gost.json"))
	}
	// Xray reverse: the bridge routes the real-IP target to direct-pp.
	p, err = Render(side(XrayRev, "none", "", RoleExit, rf, pf), t.TempDir())
	x := file(p, "xray.json")
	if err != nil || !strings.Contains(x, `"direct-pp"`) || !strings.Contains(x, `"proxyProtocol": 2`) || !strings.Contains(x, `"port": "443"`) {
		t.Fatalf("xray: %v %s", err, x)
	}
	if p, _ = Render(side(XrayRev, "none", "", RoleExit, pf), t.TempDir()); strings.Contains(file(p, "xray.json"), "direct-pp") {
		t.Fatal("xray: direct-pp without real-IP forwards")
	}
	if RealIPCapable(GOST, "forward") || !RealIPCapable(GOST, "relay") || !RealIPCapable(Rathole, "") {
		t.Fatal("RealIPCapable")
	}
}

func TestShimAddsHeader(t *testing.T) {
	tp := ppTargetUnit(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	go runShim(ctx, Shim{Listen: fmt.Sprintf("127.0.0.1:%d", port), Upstream: fmt.Sprintf("127.0.0.1:%d", tp)}, func(string) {})
	var c net.Conn
	var err error
	for i := 0; i < 50; i++ {
		d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.9")}}
		if c, err = d.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = c.Write([]byte("x"))
	line, _ := bufio.NewReader(c).ReadString('\n')
	if line != "SRC 127.0.0.9\n" {
		t.Fatalf("got %q", line)
	}
}

func ppTargetUnit(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				src, err := ReadProxyHeader(bufio.NewReader(c))
				if err == nil && src != nil {
					_, _ = fmt.Fprintf(c, "SRC %s\n", src.IP)
				}
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}
