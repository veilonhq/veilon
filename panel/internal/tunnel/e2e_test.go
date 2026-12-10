package tunnel

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// End-to-end on loopback with the real upstream binaries. Set
// VEILON_TUNNEL_TEST_BINS to a directory with backhaul, rathole, gost and
// xray (Xray-core) to run it.

func freePort(t *testing.T) int {
	t.Helper()
	for {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		p := l.Addr().(*net.TCPAddr).Port
		l.Close()
		u, err := net.ListenPacket("udp", fmt.Sprintf("127.0.0.1:%d", p))
		if err == nil {
			u.Close()
			return p
		}
	}
}

func installBins(t *testing.T, src, dir string) *Bins {
	b := &Bins{Dir: dir}
	for name, tool := range Tools {
		data, err := os.ReadFile(filepath.Join(src, name))
		if err != nil {
			t.Skipf("%s missing: %v", name, err)
		}
		p := b.Path(tool)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

// upper echoes in upper case so a reply cannot be the request bounced back.
func tcpTarget(t *testing.T) int {
	l, err := net.Listen("tcp", "0.0.0.0:0")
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
				buf := make([]byte, 64*1024)
				for {
					n, err := c.Read(buf)
					if err != nil {
						return
					}
					for i := range buf[:n] {
						if buf[i] >= 'a' && buf[i] <= 'z' {
							buf[i] -= 32
						}
					}
					if _, err := c.Write(buf[:n]); err != nil {
						return
					}
				}
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

func udpTarget(t *testing.T, host string) int {
	pc, err := net.ListenPacket("udp", host+":0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	go func() {
		buf := make([]byte, 2048)
		for {
			n, a, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			out := append([]byte("U:"), buf[:n]...)
			_, _ = pc.WriteTo(out, a)
		}
	}()
	return pc.LocalAddr().(*net.UDPAddr).Port
}

func TestE2ELoopback(t *testing.T) {
	src := os.Getenv("VEILON_TUNNEL_TEST_BINS")
	if src == "" {
		t.Skip("VEILON_TUNNEL_TEST_BINS not set")
	}
	cases := []struct {
		proto, transport, mode string
	}{
		{Backhaul, "tcp", ""}, {Backhaul, "tcpmux", ""}, {Backhaul, "ws", ""}, {Backhaul, "wsmux", ""},
		{Backhaul, "wss", ""}, {Backhaul, "wssmux", ""}, {Backhaul, "udp", ""},
		{Rathole, "noise", ""}, {Rathole, "tcp", ""},
		{GOST, "tls", "relay"}, {GOST, "mtls", "relay"}, {GOST, "wss", "relay"}, {GOST, "tcp", "relay"}, {GOST, "", "forward"},
		{XrayRev, "reality", ""}, {XrayRev, "tls", ""}, {XrayRev, "none", ""},
		{FRP, "tcp", ""}, {FRP, "kcp", ""}, {FRP, "websocket", ""},
		{Chisel, "tls", ""}, {Chisel, "ws", ""},
		{Hy2, "quic", ""}, {Hy2, "salamander", ""},
		{TUIC, "quic", ""},
		{KCP, "fast3", ""}, {KCP, "normal", ""},
		{UDP2Raw, "faketcp", ""}, {UDP2Raw, "udp", ""}, {UDP2Raw, "icmp", ""},
		{SSH, "ssh", ""},
	}
	echoHost = "127.0.0.2"
	frpBindAddr = "127.0.0.1"
	defer func() { echoHost, frpBindAddr = "127.0.0.1", "0.0.0.0" }()
	only := os.Getenv("VEILON_TUNNEL_TEST_ONLY")
	tp, up, up2 := tcpTarget(t), udpTarget(t, "127.0.0.1"), udpTarget(t, "127.0.0.2")
	for i, c := range cases {
		c := c
		name := c.proto + "-" + c.transport + c.mode
		t.Run(name, func(t *testing.T) {
			if only != "" && !strings.Contains(","+only+",", ","+c.proto+",") {
				t.Skip("not in VEILON_TUNNEL_TEST_ONLY")
			}
			if c.proto == UDP2Raw && os.Geteuid() != 0 {
				t.Skip("udp2raw needs root (raw sockets, iptables)")
			}
			if c.proto == XrayRev && c.transport == "reality" && os.Getenv("VEILON_TUNNEL_TEST_REALITY") == "" {
				// Reality needs its target site reachable from the entry.
				t.Log("reality runs against www.speedtest.net")
			}
			base := t.TempDir()
			bins := installBins(t, src, filepath.Join(base, "bin"))
			xray := func() string { return filepath.Join(src, "xray") }
			o := Options{Transport: c.transport, Mode: c.mode}
			if err := o.Secrets(c.proto); err != nil {
				t.Fatal(err)
			}
			ctrl, probe := freePort(t), freePort(t)
			fwT := freePort(t)
			fwds := []Forward{}
			if Supports(c.proto, o.Transport, "tcp") {
				fwds = append(fwds, Forward{Listen: fwT, Target: "127.0.0.1", TargetPort: tp, Proto: "tcp"})
			}
			fwU := freePort(t)
			if Supports(c.proto, o.Transport, "udp") {
				up := up
				if c.mode == "forward" {
					up = up2 // a reply must come from the address it was sent to
				}
				fwds = append(fwds, Forward{Listen: fwU, Target: "127.0.0.1", TargetPort: up, Proto: "udp"})
			}
			side := Side{ID: int64(100 + i), Name: name, Protocol: c.proto, Peer: "127.0.0.1", ControlPort: ctrl, ProbePort: probe, Forwards: fwds, Options: o}
			entry, exit := side, side
			entry.Role, exit.Role = RoleEntry, RoleExit
			if c.mode == "forward" {
				// GOST forward: the exit's probe answer is on its public
				// address; on loopback that is 127.0.0.1 as well, so the
				// entry's own probe listener and the echo would clash: use
				// a second loopback address for the exit.
				entry.Peer = "127.0.0.2"
			}
			re := &Runner{Dir: filepath.Join(base, "entry"), Bins: bins, Xray: xray, ProbeEvery: time.Hour}
			rx := &Runner{Dir: filepath.Join(base, "exit"), Bins: bins, Xray: xray, ProbeEvery: time.Hour}
			defer re.Stop()
			defer rx.Stop()
			if c.mode == "forward" {
				e, err := StartEcho(fmt.Sprintf("127.0.0.2:%d", probe), "tcp", o.ProbeSecret)
				if err != nil {
					t.Fatal(err)
				}
				defer e.Close()
			} else if err := rx.Apply([]Side{exit}); err != nil {
				t.Fatal(err)
			}
			if err := re.Apply([]Side{entry}); err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			deadline := time.Now().Add(25 * time.Second)
			var st Status
			for time.Now().Before(deadline) {
				re.ProbeNow(ctx)
				st = re.Statuses()[0]
				if st.Up {
					break
				}
				time.Sleep(500 * time.Millisecond)
			}
			if !st.Up {
				t.Fatalf("probe never up: %+v\nentry log: %v\nexit: %+v log: %v", st, re.Logs(side.ID), rx.Statuses(), rx.Logs(side.ID))
			}
			t.Logf("up, latency %d ms", st.LatencyMS)
			for _, f := range fwds {
				if f.Proto == "tcp" {
					c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", f.Listen), 5*time.Second)
					if err != nil {
						t.Fatal(err)
					}
					_ = c.SetDeadline(time.Now().Add(10 * time.Second))
					msg := make([]byte, 256*1024)
					for i := range msg {
						msg[i] = 'a' + byte(i%26)
					}
					go func() { _, _ = c.Write(msg) }()
					got := make([]byte, len(msg))
					if _, err := io.ReadFull(c, got); err != nil {
						t.Fatalf("tcp forward: %v", err)
					}
					if got[0] != 'A' || got[len(got)-1] != 'A'+byte((len(msg)-1)%26) {
						t.Fatal("tcp forward: wrong data")
					}
					c.Close()
				} else {
					c, err := net.Dial("udp", fmt.Sprintf("127.0.0.1:%d", f.Listen))
					if err != nil {
						t.Fatal(err)
					}
					ok := false
					for k := 0; k < 10 && !ok; k++ {
						_, _ = c.Write([]byte("ping"))
						_ = c.SetReadDeadline(time.Now().Add(time.Second))
						b := make([]byte, 64)
						n, err := c.Read(b)
						ok = err == nil && string(b[:n]) == "U:ping"
					}
					c.Close()
					if !ok {
						t.Fatal("udp forward: no answer")
					}
				}
			}
		})
	}
}

// The exit lets a tunnel reach only its own targets: an entry that asks for
// another one (a forward the exit does not list) gets nothing.
func TestE2ETargetLock(t *testing.T) {
	src := os.Getenv("VEILON_TUNNEL_TEST_BINS")
	if src == "" {
		t.Skip("VEILON_TUNNEL_TEST_BINS not set")
	}
	echoHost = "127.0.0.2"
	defer func() { echoHost = "127.0.0.1" }()
	tp, other := tcpTarget(t), tcpTarget(t)
	for i, c := range []struct{ proto, transport string }{{Chisel, "tls"}, {Hy2, "quic"}, {TUIC, "quic"}, {SSH, "ssh"}} {
		c := c
		t.Run(c.proto, func(t *testing.T) {
			base := t.TempDir()
			bins := installBins(t, src, filepath.Join(base, "bin"))
			o := Options{Transport: c.transport}
			if err := o.Secrets(c.proto); err != nil {
				t.Fatal(err)
			}
			ok, bad := freePort(t), freePort(t)
			side := Side{ID: int64(300 + i), Protocol: c.proto, Peer: "127.0.0.1", ControlPort: freePort(t), ProbePort: freePort(t), Options: o,
				Forwards: []Forward{{Listen: ok, Target: "127.0.0.1", TargetPort: tp, Proto: "tcp"}}}
			entry, exit := side, side
			entry.Role, exit.Role = RoleEntry, RoleExit
			entry.Forwards = append(entry.Forwards, Forward{Listen: bad, Target: "127.0.0.1", TargetPort: other, Proto: "tcp"})
			re := &Runner{Dir: filepath.Join(base, "entry"), Bins: bins, ProbeEvery: time.Hour}
			rx := &Runner{Dir: filepath.Join(base, "exit"), Bins: bins, ProbeEvery: time.Hour}
			defer re.Stop()
			defer rx.Stop()
			if err := rx.Apply([]Side{exit}); err != nil {
				t.Fatal(err)
			}
			if err := re.Apply([]Side{entry}); err != nil {
				t.Fatal(err)
			}
			try := func(port int) bool {
				cn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 3*time.Second)
				if err != nil {
					return false
				}
				defer cn.Close()
				_ = cn.SetDeadline(time.Now().Add(3 * time.Second))
				_, _ = cn.Write([]byte("abc"))
				b := make([]byte, 3)
				_, err = io.ReadFull(cn, b)
				return err == nil && string(b) == "ABC"
			}
			if c.proto == Chisel {
				// Chisel refuses the whole client when one of its remotes
				// is not allowed.
				deadline := time.Now().Add(15 * time.Second)
				for time.Now().Before(deadline) && !strings.Contains(fmt.Sprint(re.Logs(side.ID)), "denied") {
					time.Sleep(500 * time.Millisecond)
				}
				if !strings.Contains(fmt.Sprint(re.Logs(side.ID)), "denied") || try(bad) {
					t.Fatalf("chisel did not refuse: %v", re.Logs(side.ID))
				}
				return
			}
			deadline := time.Now().Add(20 * time.Second)
			for time.Now().Before(deadline) && !try(ok) {
				time.Sleep(500 * time.Millisecond)
			}
			if !try(ok) {
				t.Fatalf("allowed forward does not work: %v", re.Logs(side.ID))
			}
			if try(bad) {
				t.Fatal("the exit let the entry reach a target that is not the tunnel's")
			}
		})
	}
}
