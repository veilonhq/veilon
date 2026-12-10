package tunnel

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func moreSide(t *testing.T, proto, tr, role string, f ...Forward) (Side, Plan) {
	t.Helper()
	o := Options{Transport: tr}
	if err := o.Secrets(proto); err != nil {
		t.Fatal(err)
	}
	s := Side{ID: 9, Protocol: proto, Role: role, Peer: "198.51.100.9", ControlPort: 2900, ProbePort: 41900, Forwards: f, Options: o}
	p, err := Render(s, "/var/lib/veilon/tunnels/t9")
	if err != nil {
		t.Fatalf("%s/%s/%s: %v", proto, tr, role, err)
	}
	return s, p
}

var (
	web = Forward{Listen: 443, Target: "127.0.0.1", TargetPort: 8443, Proto: "tcp"}
	dns = Forward{Listen: 53, Target: "10.0.0.5", TargetPort: 5353, Proto: "udp"}
	rip = Forward{Listen: 8444, Target: "127.0.0.1", TargetPort: 2001, Proto: "tcp", InboundID: 4, RealIP: true}
)

func TestRenderFRP(t *testing.T) {
	_, en := moreSide(t, FRP, "kcp", RoleEntry, web, dns)
	cfg := string(en.Proc.Files["frps.toml"])
	for _, w := range []string{"bindPort = 2900", "kcpBindPort = 2900", "transport.tls.force = true", "allowPorts = [{ single = 41900 }, { single = 443 }, { single = 53 }]", `proxyBindAddr = "0.0.0.0"`} {
		if !strings.Contains(cfg, w) {
			t.Fatalf("frps lacks %q:\n%s", w, cfg)
		}
	}
	if en.Proc.Tool != "frps" || len(en.Shims) != 0 {
		t.Fatal("frps tool / shim")
	}
	_, ex := moreSide(t, FRP, "kcp", RoleExit, web, rip)
	c := string(ex.Proc.Files["frpc.toml"])
	for _, w := range []string{`serverAddr = "198.51.100.9"`, `transport.protocol = "kcp"`, "transport.tls.trustedCaFile", "remotePort = 41900", "localPort = 8443", "remotePort = 8444"} {
		if !strings.Contains(c, w) {
			t.Fatalf("frpc lacks %q:\n%s", w, c)
		}
	}
	if strings.Count(c, `proxyProtocolVersion = "v2"`) != 1 {
		t.Fatalf("real IP only on its proxy:\n%s", c)
	}
}

func TestRenderChiselLocksTargets(t *testing.T) {
	_, ex := moreSide(t, Chisel, "tls", RoleExit, web, dns)
	var users map[string][]string
	if err := json.Unmarshal(ex.Proc.Files["users.json"], &users); err != nil || len(users) != 1 {
		t.Fatalf("authfile %s", ex.Proc.Files["users.json"])
	}
	for _, re := range users {
		j := strings.Join(re, " ")
		if !strings.Contains(j, `^127\.0\.0\.1:8443$`) || !strings.Contains(j, `^10\.0\.0\.5:5353$`) || len(re) != 3 {
			t.Fatalf("allowed %v", re)
		}
	}
	args := strings.Join(ex.Proc.Args, " ")
	if !strings.Contains(args, "--authfile") || !strings.Contains(args, "--tls-cert") || strings.Contains(args, "--reverse") || strings.Contains(args, "--socks5") {
		t.Fatalf("server args %s", args)
	}
	_, en := moreSide(t, Chisel, "tls", RoleEntry, web, dns, rip)
	a := strings.Join(en.Proc.Args, " ")
	if !strings.Contains(a, "--fingerprint") || !strings.Contains(a, "0.0.0.0:443:127.0.0.1:8443") || !strings.Contains(a, "0.0.0.0:53:10.0.0.5:5353/udp") ||
		!strings.Contains(a, "https://198.51.100.9:2900") || len(en.Shims) != 1 || !strings.Contains(a, en.Shims[0].Upstream+":127.0.0.1:2001") {
		t.Fatalf("client args %s shims %+v", a, en.Shims)
	}
}

func TestChiselFingerprint(t *testing.T) {
	k, fp, err := NewChiselKey()
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.ParsePrivateKey([]byte(k)) // what chisel --keyfile does
	if err != nil {
		t.Fatal(err)
	}
	if len(fp) != 44 || signer.PublicKey().Type() != "ecdsa-sha2-nistp256" {
		t.Fatalf("fp %q type %s", fp, signer.PublicKey().Type())
	}
}

func TestRenderHy2AndTUICACL(t *testing.T) {
	_, ex := moreSide(t, Hy2, "salamander", RoleExit, web, dns)
	h := string(ex.Proc.Files["hysteria.json"])
	// tcp targets are locked by Veilon's gate (hot.go), udp ones by the ACL
	for _, w := range []string{`"gate(all, tcp/*)"`, `"direct(10.0.0.5, udp/5353)"`, `"reject(all)"`, `"salamander"`} {
		if !strings.Contains(h, w) {
			t.Fatalf("hysteria server lacks %s:\n%s", w, h)
		}
	}
	_, en := moreSide(t, Hy2, "quic", RoleEntry, web, dns)
	h = string(en.Proc.Files["hysteria.json"])
	if !strings.Contains(h, `"keepAlivePeriod": "2s"`) || !strings.Contains(string(ex.Proc.Files["hysteria.json"]), `"maxIdleTimeout": "8s"`) {
		t.Errorf("hysteria quic timeouts missing:\n%s", h)
	}
	if !strings.Contains(h, `"udpForwarding"`) || !strings.Contains(h, `"ca":`) || strings.Contains(h, "insecure") {
		t.Fatalf("hysteria client:\n%s", h)
	}
	_, tx := moreSide(t, TUIC, "quic", RoleExit, web)
	c := string(tx.Proc.Files["sing-box.json"])
	if !strings.Contains(c, `"action": "reject"`) || !strings.Contains(c, `"127.0.0.1/32"`) || !strings.Contains(c, `"type": "tuic"`) {
		t.Fatalf("tuic server:\n%s", c)
	}
	_, te := moreSide(t, TUIC, "quic", RoleEntry, web, rip)
	c = string(te.Proc.Files["sing-box.json"])
	if !strings.Contains(c, `"override_port": 8443`) || len(te.Shims) != 1 || !strings.Contains(c, `"certificate_path"`) {
		t.Fatalf("tuic client:\n%s %+v", c, te.Shims)
	}
}

func TestRenderKCPAndUDP2Raw(t *testing.T) {
	_, en := moreSide(t, KCP, "fast2", RoleEntry, web, rip)
	g := string(en.Proc.Files["gost.json"])
	if !strings.Contains(g, `"kcp.mode": "fast2"`) || strings.Count(g, `"proxyProtocol": "2"`) != 1 || !strings.Contains(g, `"198.51.100.9:2900"`) {
		t.Fatalf("kcp entry:\n%s", g)
	}
	s, ex := moreSide(t, UDP2Raw, "faketcp", RoleExit, web)
	if len(ex.Extra) != 1 || ex.Extra[0].Tool != "udp2raw" || ex.Proc.Tool != GOST {
		t.Fatalf("udp2raw plan %+v", ex)
	}
	a := strings.Join(ex.Extra[0].Args, " ")
	if !strings.Contains(a, "-s -l 0.0.0.0:2900 -r 127.0.0.1:") || !strings.Contains(a, "--raw-mode faketcp") || !strings.Contains(a, "-k "+s.Options.Token) {
		t.Fatalf("udp2raw server %s", a)
	}
	if !strings.Contains(string(ex.Proc.Files["gost.json"]), `"addr": "127.0.0.1:`) {
		t.Fatal("kcp under udp2raw not on loopback")
	}
}

func TestPublicHidesNewSecrets(t *testing.T) {
	for _, p := range MoreProtocols {
		o := Options{Transport: Transports(p)[0]}
		if err := o.Secrets(p); err != nil {
			t.Fatal(err)
		}
		pub := o.Public()
		b, _ := json.Marshal(pub)
		for _, sec := range []string{o.Token, o.SSHHostKey, o.SSHClientKey, o.ChiselKey, o.KeyPEM, o.Obfs} {
			if sec != "" && strings.Contains(string(b), sec) {
				t.Fatalf("%s: secret in the API view", p)
			}
		}
	}
	if !IsMore(FRP) || IsMore(GOST) || ControlOn(FRP, "") != RoleEntry || ControlOn(SSH, "") != RoleExit || Supports(SSH, "ssh", "udp") {
		t.Fatal("spec")
	}
}

// The SSH exit opens channels only to the tunnel's targets.
func TestSSHRejectsOtherTargets(t *testing.T) {
	allowedPort := tcpTarget(t)
	otherPort := tcpTarget(t)
	o := Options{}
	if err := o.Secrets(SSH); err != nil {
		t.Fatal(err)
	}
	ctrl := freePort(t)
	s := Side{ID: 5, Protocol: SSH, Role: RoleExit, ControlPort: ctrl, ProbePort: freePort(t), Options: o,
		Forwards: []Forward{{Listen: 1, Target: "127.0.0.1", TargetPort: allowedPort, Proto: "tcp"}}}
	run, err := renderSSH(s, o)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	up := make(chan struct{}, 1)
	go func() { _ = run(ctx, func(string) {}, func() { up <- struct{}{} }) }()
	<-up
	signer, _ := sshSigner(o.SSHClientKey)
	hk, _ := sshPub(o.SSHHostPub)
	cfg := &ssh.ClientConfig{User: sshUser, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: ssh.FixedHostKey(hk), Timeout: 5 * time.Second}
	c, err := ssh.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", ctrl), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if ch, err := c.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", allowedPort)); err != nil {
		t.Fatalf("allowed target refused: %v", err)
	} else {
		ch.Close()
	}
	if _, err := c.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", otherPort)); err == nil {
		t.Fatal("other target allowed")
	}
	// another key is refused
	seed, _ := NewSSHKey()
	bad, _ := sshSigner(seed)
	cfg.Auth = []ssh.AuthMethod{ssh.PublicKeys(bad)}
	if _, err := ssh.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", ctrl), cfg); err == nil {
		t.Fatal("unknown key accepted")
	}
}

func TestUDPBindOwnAddress(t *testing.T) {
	old := localIPs
	defer func() { localIPs = old }()
	localIPs = func() []net.IP { return []net.IP{net.ParseIP("10.0.0.5"), net.ParseIP("203.0.113.7")} }
	for self, want := range map[string]string{"203.0.113.7": "203.0.113.7", "198.51.100.1": "0.0.0.0", "ir.example.com": "0.0.0.0", "": "0.0.0.0"} {
		if got := udpBind(Side{Self: self}); got != want {
			t.Errorf("udpBind(%q) = %q, want %q", self, got, want)
		}
	}
	o := Options{Transport: "kcp", Token: "t", CertPEM: "c", KeyPEM: "k"}
	p, err := renderFRP(Side{ID: 3, Protocol: FRP, Role: RoleEntry, Self: "203.0.113.7", ControlPort: 7000, ProbePort: 7001}, o, t.TempDir())
	if err != nil || !strings.Contains(string(p.Files["frps.toml"]), `bindAddr = "203.0.113.7"`) {
		t.Fatalf("frps kcp bind: %v\n%s", err, p.Files["frps.toml"])
	}
	o.Transport = "tcp"
	p, _ = renderFRP(Side{ID: 3, Protocol: FRP, Role: RoleEntry, Self: "203.0.113.7", ControlPort: 7000, ProbePort: 7001}, o, t.TempDir())
	if !strings.Contains(string(p.Files["frps.toml"]), `bindAddr = "0.0.0.0"`) {
		t.Fatalf("frps tcp should bind all:\n%s", p.Files["frps.toml"])
	}
}
