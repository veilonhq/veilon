package tunnel

import (
	"bufio"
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

// ppTarget answers "SRC <ip>\n" (or "NONE\n" without a PROXY header) and
// then echoes in upper case, like an inbound that accepts PROXY protocol.
func ppTarget(t *testing.T) int {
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
				_ = c.SetDeadline(time.Now().Add(15 * time.Second))
				br := bufio.NewReader(c)
				src, err := ReadProxyHeader(br)
				if err != nil {
					return
				}
				if src == nil {
					_, _ = c.Write([]byte("NONE\n"))
				} else {
					_, _ = fmt.Fprintf(c, "SRC %s\n", src.IP)
				}
				buf := make([]byte, 32*1024)
				for {
					n, err := br.Read(buf)
					if err != nil {
						return
					}
					_, _ = c.Write([]byte(strings.ToUpper(string(buf[:n]))))
				}
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

// dialFrom connects to the entry's forward from 127.0.0.9 (the "client").
func dialFrom(t *testing.T, port int) net.Conn {
	d := net.Dialer{Timeout: 5 * time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.9")}}
	c, err := d.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	return c
}

func TestE2ERealIP(t *testing.T) {
	src := os.Getenv("VEILON_TUNNEL_TEST_BINS")
	if src == "" {
		t.Skip("VEILON_TUNNEL_TEST_BINS not set")
	}
	cases := []struct {
		proto, transport, mode string
		plain                  bool // also a forward without the real IP
	}{
		{Backhaul, "tcp", "", false}, {Backhaul, "tcp", "", true}, {Backhaul, "tcpmux", "", false},
		{Backhaul, "ws", "", false}, {Backhaul, "wsmux", "", false}, {Backhaul, "wss", "", true}, {Backhaul, "wssmux", "", false},
		{Rathole, "noise", "", true}, {Rathole, "tcp", "", false},
		{GOST, "tls", "relay", true}, {GOST, "wss", "relay", false}, {GOST, "tcp", "relay", false},
		{XrayRev, "tls", "", true}, {XrayRev, "none", "", false},
		{FRP, "tcp", "", true}, {FRP, "websocket", "", false},
		{Chisel, "tls", "", true}, {Hy2, "quic", "", true}, {TUIC, "quic", "", true},
		{KCP, "fast3", "", true}, {UDP2Raw, "udp", "", true}, {SSH, "ssh", "", true},
	}
	echoHost = "127.0.0.2"
	frpBindAddr = "127.0.0.1"
	defer func() { echoHost, frpBindAddr = "127.0.0.1", "0.0.0.0" }()
	only := os.Getenv("VEILON_TUNNEL_TEST_ONLY")
	pp, plain := ppTarget(t), tcpTarget(t)
	for i, c := range cases {
		c := c
		name := fmt.Sprintf("%s-%s-plain%v", c.proto, c.transport, c.plain)
		t.Run(name, func(t *testing.T) {
			if only != "" && !strings.Contains(","+only+",", ","+c.proto+",") {
				t.Skip("not in VEILON_TUNNEL_TEST_ONLY")
			}
			if c.proto == UDP2Raw && os.Geteuid() != 0 {
				t.Skip("udp2raw needs root (raw sockets, iptables)")
			}
			base := t.TempDir()
			bins := installBins(t, src, filepath.Join(base, "bin"))
			xray := func() string { return filepath.Join(src, "xray") }
			o := Options{Transport: c.transport, Mode: c.mode}
			if err := o.Secrets(c.proto); err != nil {
				t.Fatal(err)
			}
			fwR, fwP := freePort(t), freePort(t)
			fwds := []Forward{{Listen: fwR, Target: "127.0.0.1", TargetPort: pp, Proto: "tcp", InboundID: 7, RealIP: true}}
			if c.plain {
				fwds = append(fwds, Forward{Listen: fwP, Target: "127.0.0.1", TargetPort: plain, Proto: "tcp"})
			}
			side := Side{ID: int64(200 + i), Name: name, Protocol: c.proto, Peer: "127.0.0.1", ControlPort: freePort(t), ProbePort: freePort(t), Forwards: fwds, Options: o}
			entry, exit := side, side
			entry.Role, exit.Role = RoleEntry, RoleExit
			re := &Runner{Dir: filepath.Join(base, "entry"), Bins: bins, Xray: xray, ProbeEvery: time.Hour}
			rx := &Runner{Dir: filepath.Join(base, "exit"), Bins: bins, Xray: xray, ProbeEvery: time.Hour}
			defer re.Stop()
			defer rx.Stop()
			if err := rx.Apply([]Side{exit}); err != nil {
				t.Fatal(err)
			}
			if err := re.Apply([]Side{entry}); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(25 * time.Second)
			var st Status
			for time.Now().Before(deadline) {
				re.ProbeNow(context.Background())
				if st = re.Statuses()[0]; st.Up {
					break
				}
				time.Sleep(500 * time.Millisecond)
			}
			if !st.Up {
				t.Fatalf("probe never up: %+v\nentry log: %v\nexit log: %v", st, re.Logs(side.ID), rx.Logs(side.ID))
			}
			var line string
			for k := 0; k < 10; k++ { // the data path may come up just after the probe
				cn := dialFrom(t, fwR)
				_, _ = cn.Write([]byte("hello"))
				br := bufio.NewReader(cn)
				line, _ = br.ReadString('\n')
				if line != "" {
					rest := make([]byte, 5)
					if _, err := io.ReadFull(br, rest); err != nil || string(rest) != "HELLO" {
						t.Fatalf("real-IP forward data: %q %v", rest, err)
					}
					cn.Close()
					break
				}
				cn.Close()
				time.Sleep(300 * time.Millisecond)
			}
			if line != "SRC 127.0.0.9\n" {
				t.Fatalf("target saw %q, want the client 127.0.0.9\nentry log: %v\nexit log: %v", line, re.Logs(side.ID), rx.Logs(side.ID))
			}
			if c.plain {
				var got []byte
				var err error
				for k := 0; k < 20; k++ {
					d := net.Dialer{Timeout: 5 * time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.9")}}
					cn, derr := d.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", fwP))
					if derr != nil {
						err = derr
						time.Sleep(300 * time.Millisecond)
						continue
					}
					_ = cn.SetDeadline(time.Now().Add(10 * time.Second))
					_, _ = cn.Write([]byte("abc"))
					got = make([]byte, 3)
					_, err = io.ReadFull(cn, got)
					cn.Close()
					if err == nil {
						break
					}
					time.Sleep(300 * time.Millisecond)
				}
				if err != nil || string(got) != "ABC" {
					t.Fatalf("plain forward got %q %v (a PROXY header would show here)", got, err)
				}
			}
			t.Logf("ok: %s", strings.TrimSpace(line))
		})
	}
}
