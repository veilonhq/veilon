package tunnel

import (
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Renderers of the protocols added after the first four: frp, Chisel,
// Hysteria 2, TUIC (sing-box), KCP (GOST's kcptun-compatible KCP) and
// udp2raw (carrying GOST's KCP). SSH is Veilon's own (sshtun.go).

// fwdListen is where the tool takes forward f on the entry: its public
// port, or 127.0.0.1:innerPort behind a real-IP shim.
func fwdListen(f Forward) string {
	if f.innerPort > 0 {
		return hostPort("127.0.0.1", f.innerPort)
	}
	return hostPort("0.0.0.0", f.Listen)
}

func fwdHost(f Forward) string {
	h := strings.Trim(f.Target, "[]")
	if h == "" {
		h = "127.0.0.1"
	}
	return h
}

// allowedTargets are the exit's destinations a side may reach: the probe
// answer and the forwards' targets (host, port, l4).
type allowedTarget struct {
	Host  string
	Port  int
	Proto string
}

func allowedTargets(s Side, l4 string) []allowedTarget {
	seen := map[allowedTarget]bool{}
	out := []allowedTarget{{echoHost, s.ProbePort, l4}}
	seen[out[0]] = true
	for _, f := range s.Forwards {
		a := allowedTarget{fwdHost(f), f.TargetPort, f.Proto}
		if !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	return out
}

// ---------------------------------------------------------------- frp ---

// frpBindAddr is where frps opens the forwarded ports and the probe (frps
// has one address for all of them; the probe answer is HMAC-keyed, so its
// port being public gives nothing away). Tests on loopback use 127.0.0.1.
var frpBindAddr = "0.0.0.0"

func renderFRP(s Side, o Options, dir string) (Proc, error) {
	if o.CertPEM == "" || o.KeyPEM == "" {
		return Proc{}, fmt.Errorf("tunnel %d: frp needs a certificate", s.ID)
	}
	var b strings.Builder
	l4 := ProbeL4(s.Protocol, o.Transport)
	if s.Role == RoleEntry {
		cfg := filepath.Join(dir, "frps.toml")
		bind := "0.0.0.0"
		if o.Transport == "kcp" {
			bind = udpBind(s)
		}
		fmt.Fprintf(&b, "bindAddr = %s\nbindPort = %d\n", q(bind), s.ControlPort)
		if o.Transport == "kcp" {
			fmt.Fprintf(&b, "kcpBindPort = %d\n", s.ControlPort)
		}
		fmt.Fprintf(&b, "proxyBindAddr = %s\n", q(frpBindAddr))
		fmt.Fprintf(&b, "auth.method = \"token\"\nauth.token = %s\n", q(o.Token))
		fmt.Fprintf(&b, "transport.tls.force = true\ntransport.tls.certFile = %s\ntransport.tls.keyFile = %s\n",
			q(filepath.Join(dir, "cert.pem")), q(filepath.Join(dir, "key.pem")))
		b.WriteString("log.level = \"warn\"\nlog.to = \"console\"\n")
		// Only this tunnel's ports may be opened on the entry.
		ports := []string{fmt.Sprintf("{ single = %d }", s.ProbePort)}
		for _, f := range s.Forwards {
			ports = append(ports, fmt.Sprintf("{ single = %d }", f.Listen))
		}
		fmt.Fprintf(&b, "allowPorts = [%s]\n", strings.Join(ports, ", "))
		return Proc{Tool: "frps", Args: []string{"-c", cfg}, Files: map[string][]byte{
			"frps.toml": []byte(b.String()), "cert.pem": []byte(o.CertPEM), "key.pem": []byte(o.KeyPEM)}}, nil
	}
	cfg := filepath.Join(dir, "frpc.toml")
	fmt.Fprintf(&b, "serverAddr = %s\nserverPort = %d\nloginFailExit = false\n", q(strings.Trim(s.Peer, "[]")), s.ControlPort)
	fmt.Fprintf(&b, "auth.method = \"token\"\nauth.token = %s\n", q(o.Token))
	fmt.Fprintf(&b, "transport.protocol = %s\ntransport.tls.enable = true\ntransport.tls.trustedCaFile = %s\ntransport.tls.serverName = %s\n",
		q(o.Transport), q(filepath.Join(dir, "cert.pem")), q(o.SNI))
	b.WriteString("transport.poolCount = 4\nlog.level = \"warn\"\nlog.to = \"console\"\n")
	proxy := func(name string, f Forward, real bool) {
		fmt.Fprintf(&b, "\n[[proxies]]\nname = %s\ntype = %s\nlocalIP = %s\nlocalPort = %d\nremotePort = %d\n",
			q(fmt.Sprintf("t%d-%s", s.ID, name)), q(f.Proto), q(fwdHost(f)), f.TargetPort, f.Listen)
		if real {
			b.WriteString("transport.proxyProtocolVersion = \"v2\"\n")
		}
	}
	proxy("probe", probeForward(s, l4), false)
	for i, f := range s.Forwards {
		proxy(fmt.Sprintf("f%d-%s", i+1, f.Proto), f, f.RealIP && f.Proto == "tcp")
	}
	return Proc{Tool: "frpc", Args: []string{"-c", cfg}, Files: map[string][]byte{
		"frpc.toml": []byte(b.String()), "cert.pem": []byte(o.CertPEM)}}, nil
}

// ------------------------------------------------------------- Chisel ---

func renderChisel(s Side, o Options, dir string) (Proc, error) {
	tls := o.Transport == "tls"
	if tls && (o.CertPEM == "" || o.KeyPEM == "") {
		return Proc{}, fmt.Errorf("tunnel %d: chisel tls needs a certificate", s.ID)
	}
	if o.ChiselKey == "" || o.ChiselFP == "" {
		return Proc{}, fmt.Errorf("tunnel %d: chisel key missing", s.ID)
	}
	files := map[string][]byte{}
	if s.Role == RoleExit {
		// The tunnel's user may reach only its targets.
		var re []string
		for _, a := range allowedTargets(s, "tcp") {
			re = append(re, "^"+regexp.QuoteMeta(a.Host+":"+strconv.Itoa(a.Port))+"$")
		}
		sort.Strings(re)
		auth, _ := json.Marshal(map[string][]string{o.User + ":" + o.Token: re})
		files["users.json"] = auth
		files["chisel.key"] = []byte(o.ChiselKey)
		args := []string{"server", "--host", "0.0.0.0", "--port", strconv.Itoa(s.ControlPort),
			"--authfile", filepath.Join(dir, "users.json"), "--keyfile", filepath.Join(dir, "chisel.key"), "--keepalive", "25s"}
		if tls {
			files["cert.pem"], files["key.pem"] = []byte(o.CertPEM), []byte(o.KeyPEM)
			args = append(args, "--tls-cert", filepath.Join(dir, "cert.pem"), "--tls-key", filepath.Join(dir, "key.pem"))
		}
		return Proc{Tool: "chisel", Args: args, Files: files}, nil
	}
	scheme := "http"
	if tls {
		scheme = "https"
	}
	args := []string{"client", "--fingerprint", o.ChiselFP, "--auth", o.User + ":" + o.Token, "--keepalive", "25s",
		"--max-retry-interval", "5s"}
	if tls {
		files["cert.pem"] = []byte(o.CertPEM)
		args = append(args, "--tls-ca", filepath.Join(dir, "cert.pem"), "--hostname", o.SNI, "--sni", o.SNI)
	}
	args = append(args, scheme+"://"+hostPort(s.Peer, s.ControlPort))
	remote := func(listen string, f Forward) string {
		r := listen + ":" + hostPort(fwdHost(f), f.TargetPort)
		if f.Proto == "udp" {
			r += "/udp"
		}
		return r
	}
	args = append(args, remote(hostPort("127.0.0.1", s.ProbePort), probeForward(s, "tcp")))
	for _, f := range s.Forwards {
		args = append(args, remote(fwdListen(f), f))
	}
	return Proc{Tool: "chisel", Args: args, Files: files}, nil
}

// --------------------------------------------------------- Hysteria 2 ---

// hy2ACL is one inline ACL rule: direct for the tunnel's targets.
func hy2ACL(a allowedTarget) string {
	return fmt.Sprintf("direct(%s, %s/%d)", a.Host, a.Proto, a.Port)
}

// renderHy2 renders Hysteria 2. Its TCP forwards are hot (hot.go): the
// client takes none of them itself but opens a SOCKS5 listener Veilon
// dials through, and the server sends TCP streams to Veilon's gate, so the
// config (and the process) stays the same when they change. UDP forwards
// and the probe stay in the config.
func renderHy2(s Side, o Options, dir string) (Proc, *HotPlan, error) {
	if o.CertPEM == "" || o.KeyPEM == "" {
		return Proc{}, nil, fmt.Errorf("tunnel %d: hysteria2 needs a certificate", s.ID)
	}
	var obfs obj
	if o.Transport == "salamander" {
		if o.Obfs == "" {
			return Proc{}, nil, fmt.Errorf("tunnel %d: salamander password missing", s.ID)
		}
		obfs = obj{"type": "salamander", "salamander": obj{"password": o.Obfs}}
	}
	port, err := shimPort()
	if err != nil {
		return Proc{}, nil, fmt.Errorf("tunnel %d: hot forwards: %v", s.ID, err)
	}
	hp := &HotPlan{Socks: hostPort("127.0.0.1", port), User: "v" + randHex(6), Pass: randHex(16), Gate: s.Role == RoleExit}
	files := map[string][]byte{}
	var c obj
	if s.Role == RoleExit {
		acl := []string{hy2ACL(allowedTarget{echoHost, s.ProbePort, "tcp"})}
		for _, a := range allowedTargets(s, "tcp") {
			if a.Proto == "udp" {
				acl = append(acl, hy2ACL(a))
			}
		}
		acl = append(acl, "gate(all, tcp/*)", "reject(all)")
		c = obj{"listen": fmt.Sprintf(":%d", s.ControlPort),
			"tls":            obj{"cert": filepath.Join(dir, "cert.pem"), "key": filepath.Join(dir, "key.pem")},
			"auth":           obj{"type": "password", "password": o.Token},
			"outbounds":      []any{obj{"name": "gate", "type": "socks5", "socks5": obj{"addr": hp.Socks, "username": hp.User, "password": hp.Pass}}},
			"acl":            obj{"inline": acl},
			"speedTest":      false,
			"disableUDP":     false,
			"udpIdleTimeout": "60s"}
		files["cert.pem"], files["key.pem"] = []byte(o.CertPEM), []byte(o.KeyPEM)
	} else {
		tcp := []any{obj{"listen": hostPort("127.0.0.1", s.ProbePort), "remote": hostPort(echoHost, s.ProbePort)}}
		var udp []any
		for _, f := range s.Forwards {
			if f.Proto == "udp" {
				udp = append(udp, obj{"listen": fwdListen(f), "remote": hostPort(fwdHost(f), f.TargetPort), "timeout": "60s"})
			}
		}
		c = obj{"server": hostPort(s.Peer, s.ControlPort), "auth": o.Token,
			"tls":           obj{"sni": o.SNI, "ca": filepath.Join(dir, "cert.pem")},
			"tcpForwarding": tcp,
			"socks5":        obj{"listen": hp.Socks, "username": hp.User, "password": hp.Pass, "disableUDP": true}}
		if len(udp) > 0 {
			c["udpForwarding"] = udp
		}
		files["cert.pem"] = []byte(o.CertPEM)
	}
	if obfs != nil {
		c["obfs"] = obfs
	}
	// A short idle timeout with frequent keepalives: when the other end
	// restarts (a change of the tunnel itself restarts both), the client
	// notices the dead QUIC connection in seconds instead of the default
	// 30 s. (keepAlivePeriod is a client option.)
	if s.Role == RoleExit {
		c["quic"] = obj{"maxIdleTimeout": "8s"}
	} else {
		c["quic"] = obj{"maxIdleTimeout": "8s", "keepAlivePeriod": "2s"}
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	files["hysteria.json"] = b
	mode := "server"
	if s.Role == RoleEntry {
		mode = "client"
	}
	return Proc{Tool: "hysteria", Args: []string{mode, "-c", filepath.Join(dir, "hysteria.json"), "--disable-update-check", "-l", "warn"}, Files: files}, hp, nil
}

// --------------------------------------------------- TUIC (sing-box) ---

func renderTUIC(s Side, o Options, dir string) (Proc, error) {
	if o.CertPEM == "" || o.KeyPEM == "" {
		return Proc{}, fmt.Errorf("tunnel %d: tuic needs a certificate", s.ID)
	}
	files := map[string][]byte{}
	var c obj
	if s.Role == RoleExit {
		var rules []any
		for _, a := range allowedTargets(s, "tcp") {
			r := obj{"inbound": []string{"tunnel"}, "network": []string{a.Proto}, "port": []int{a.Port}, "outbound": "direct"}
			if ip := net.ParseIP(a.Host); ip != nil {
				bits := 32
				if ip.To4() == nil {
					bits = 128
				}
				r["ip_cidr"] = []string{fmt.Sprintf("%s/%d", a.Host, bits)}
			} else {
				r["domain"] = []string{a.Host}
			}
			rules = append(rules, r)
		}
		rules = append(rules, obj{"inbound": []string{"tunnel"}, "action": "reject"})
		c = obj{"log": obj{"level": "warn"},
			"inbounds": []any{obj{"type": "tuic", "tag": "tunnel", "listen": "0.0.0.0", "listen_port": s.ControlPort,
				"users":              []any{obj{"uuid": o.User, "password": o.Token}},
				"congestion_control": "bbr",
				"tls": obj{"enabled": true, "alpn": []string{"h3"},
					"certificate_path": filepath.Join(dir, "cert.pem"), "key_path": filepath.Join(dir, "key.pem")}}},
			"outbounds": []any{obj{"type": "direct", "tag": "direct"}},
			"route":     obj{"rules": rules, "final": "direct"}}
		files["cert.pem"], files["key.pem"] = []byte(o.CertPEM), []byte(o.KeyPEM)
	} else {
		ins := []any{obj{"type": "direct", "tag": "probe", "listen": "127.0.0.1", "listen_port": s.ProbePort, "network": "tcp",
			"override_address": echoHost, "override_port": s.ProbePort}}
		for i, f := range s.Forwards {
			h, p := "0.0.0.0", f.Listen
			if f.innerPort > 0 {
				h, p = "127.0.0.1", f.innerPort
			}
			ins = append(ins, obj{"type": "direct", "tag": fmt.Sprintf("f%d-%s", i+1, f.Proto), "listen": h, "listen_port": p,
				"network": f.Proto, "override_address": fwdHost(f), "override_port": f.TargetPort})
		}
		c = obj{"log": obj{"level": "warn"}, "inbounds": ins,
			"outbounds": []any{obj{"type": "tuic", "tag": "tunnel", "server": strings.Trim(s.Peer, "[]"), "server_port": s.ControlPort,
				"uuid": o.User, "password": o.Token, "congestion_control": "bbr", "udp_relay_mode": "native",
				"tls": obj{"enabled": true, "server_name": o.SNI, "alpn": []string{"h3"}, "certificate_path": filepath.Join(dir, "cert.pem")}}},
			"route": obj{"final": "tunnel"}}
		files["cert.pem"] = []byte(o.CertPEM)
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	files["sing-box.json"] = b
	return Proc{Tool: "sing-box", Args: []string{"run", "-c", filepath.Join(dir, "sing-box.json"), "--disable-color"}, Files: files}, nil
}

// ------------------------------------------- KCP and udp2raw (GOST) ---

// kcpMeta is GOST's KCP setup (kcptun's KCP + smux with AES); mode is
// fast3 | fast2 | fast | normal.
func kcpMeta(key, mode string) obj {
	return obj{
		"kcp.config": obj{"key": key, "crypt": "aes", "mode": mode, "mtu": 1350, "sndwnd": 1024, "rcvwnd": 1024,
			"datashard": 10, "parityshard": 3, "sockbuf": 4194304, "smuxver": 1, "smuxbuf": 4194304, "streambuf": 2097152, "keepalive": 10},
		"kcp.key": key, "kcp.crypt": "aes", "kcp.mode": mode, "kcp.mtu": 1350, "kcp.sndwnd": 1024, "kcp.rcvwnd": 1024,
		"kcp.keepalive": 10, "kcp.smuxver": 1, "kcp.smuxbuf": 4194304, "kcp.streambuf": 2097152,
	}
}

// gostRelayEntry is the entry's GOST config: a service per forward (and
// the probe) through a relay chain to node.
func gostRelayEntry(s Side, o Options, node obj) obj {
	chain := obj{"name": "tunnel", "hops": []any{obj{"name": "hop0", "nodes": []any{node}}}}
	var svcs []any
	add := func(name, listen string, f Forward) {
		h := obj{"type": f.Proto, "chain": "tunnel"}
		if f.RealIP && f.Proto == "tcp" {
			h["metadata"] = obj{"proxyProtocol": "2"}
		}
		svcs = append(svcs, obj{"name": name, "addr": listen,
			"handler": h, "listener": obj{"type": f.Proto},
			"forwarder": obj{"nodes": []any{obj{"name": "target", "addr": target(f)}}}})
	}
	add("probe", hostPort("127.0.0.1", s.ProbePort), probeForward(s, "tcp"))
	for i, f := range s.Forwards {
		add(fmt.Sprintf("f%d-%s", i+1, f.Proto), fmt.Sprintf(":%d", f.Listen), f)
	}
	return obj{"services": svcs, "chains": []any{chain}, "log": obj{"level": "warn"}}
}

// kcpMode is the KCP mode of a side: its transport for KCP, fast3 under
// udp2raw.
func kcpMode(s Side, o Options) string {
	if s.Protocol == KCP {
		return o.Transport
	}
	return "fast3"
}

// renderKCP renders GOST relay over KCP. listen is where the exit's KCP
// listens and dial where the entry dials it (udp2raw puts itself between).
func renderKCP(s Side, o Options, dir, listen, dial string) Proc {
	auth := obj{"username": o.User, "password": o.Token}
	md := kcpMeta(o.Token, kcpMode(s, o))
	var c obj
	if s.Role == RoleExit {
		c = obj{"services": []any{obj{"name": "relay", "addr": listen,
			"handler": obj{"type": "relay", "auth": auth}, "listener": obj{"type": "kcp", "metadata": md}}}, "log": obj{"level": "warn"}}
	} else {
		c = gostRelayEntry(s, o, obj{"name": "exit", "addr": dial,
			"connector": obj{"type": "relay", "auth": auth}, "dialer": obj{"type": "kcp", "metadata": md}})
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	return Proc{Tool: GOST, Args: []string{"-C", filepath.Join(dir, "gost.json")}, Files: map[string][]byte{"gost.json": b}}
}

// udp2rawPort picks a free local UDP port for the hop between udp2raw and
// GOST's KCP.
var udp2rawPort = func() (int, error) {
	for i := 0; i < 50; i++ {
		pc, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		p := pc.LocalAddr().(*net.UDPAddr).Port
		pc.Close()
		if p >= 1024 {
			return p, nil
		}
	}
	return 0, fmt.Errorf("no free local udp port")
}

// renderUDP2Raw: udp2raw carries GOST's KCP between the servers, hiding
// it as fake TCP (or raw UDP / ICMP). Needs root and iptables (-a adds the
// rule that keeps the kernel from answering the fake TCP).
func renderUDP2Raw(s Side, o Options, dir string) (Plan, error) {
	local, err := udp2rawPort()
	if err != nil {
		return Plan{}, fmt.Errorf("tunnel %d: %v", s.ID, err)
	}
	lp := hostPort("127.0.0.1", local)
	common := []string{"-k", o.Token, "--raw-mode", o.Transport, "--cipher-mode", "aes128cbc", "--auth-mode", "hmac_sha1", "-a", "--wait-lock"}
	var u Proc
	var g Proc
	if s.Role == RoleExit {
		u = Proc{Tool: "udp2raw", Args: append([]string{"-s", "-l", hostPort("0.0.0.0", s.ControlPort), "-r", lp}, common...)}
		g = renderKCP(s, o, dir, lp, "")
	} else {
		u = Proc{Tool: "udp2raw", Args: append([]string{"-c", "-l", lp, "-r", hostPort(s.Peer, s.ControlPort)}, common...)}
		g = renderKCP(s, o, dir, "", lp)
	}
	return Plan{Proc: g, Extra: []Proc{u}}, nil
}
