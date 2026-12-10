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

func TestHotKeyIgnoresTCPForwardsOnly(t *testing.T) {
	base := Side{ID: 1, Protocol: Hy2, Role: RoleEntry, Peer: "10.0.0.2", ControlPort: 4000, ProbePort: 4001,
		Forwards: []Forward{{Listen: 5000, Target: "127.0.0.1", TargetPort: 6000, Proto: "udp"}}}
	more := base
	more.Forwards = append(append([]Forward(nil), base.Forwards...), Forward{Listen: 5001, Target: "127.0.0.1", TargetPort: 2306, Proto: "tcp", InboundID: 9, RealIP: true})
	if hotKey(base) != hotKey(more) {
		t.Fatal("a tcp forward changed the hot key")
	}
	udp := base
	udp.Forwards = []Forward{{Listen: 5000, Target: "127.0.0.1", TargetPort: 6001, Proto: "udp"}}
	if hotKey(base) == hotKey(udp) {
		t.Fatal("a udp forward change must restart the tool")
	}
	peer := more
	peer.Peer = "10.0.0.3"
	if hotKey(more) == hotKey(peer) {
		t.Fatal("a peer change must restart the tool")
	}
	rs := more
	rs.Options.Restarts = 1
	if hotKey(more) == hotKey(rs) {
		t.Fatal("a restart must restart the tool")
	}
	if !hotCapable(Hy2) || hotCapable(TUIC) || hotCapable(Backhaul) {
		t.Fatal("hot capable list")
	}
}

func TestHy2ConfigKeepsTCPForwardsOut(t *testing.T) {
	o := Options{Transport: "quic"}
	if err := o.Secrets(Hy2); err != nil {
		t.Fatal(err)
	}
	s := Side{ID: 3, Protocol: Hy2, Peer: "10.0.0.2", ControlPort: 4000, ProbePort: 4001, Options: o,
		Forwards: []Forward{{Listen: 5000, Target: "127.0.0.1", TargetPort: 2306, Proto: "tcp", RealIP: true}, {Listen: 5001, Target: "10.0.0.5", TargetPort: 53, Proto: "udp"}}}
	for _, role := range []string{RoleEntry, RoleExit} {
		s.Role = role
		p, err := Render(s, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		h := string(p.Proc.Files["hysteria.json"])
		if p.Hot == nil || p.Hot.Gate != (role == RoleExit) || len(p.Shims) != 0 {
			t.Fatalf("%s: hot plan %+v shims %v", role, p.Hot, p.Shims)
		}
		if strings.Contains(h, "2306") || strings.Contains(h, ":5000") {
			t.Fatalf("%s: the tcp forward is in the tool config:\n%s", role, h)
		}
		if !strings.Contains(h, p.Hot.Pass) {
			t.Fatalf("%s: socks credentials missing:\n%s", role, h)
		}
		if role == RoleExit {
			for _, w := range []string{`"direct(10.0.0.5, udp/53)"`, `"direct(127.0.0.1, tcp/4001)"`, `"gate(all, tcp/*)"`, `"reject(all)"`, `"type": "socks5"`} {
				if !strings.Contains(h, w) {
					t.Fatalf("exit lacks %s:\n%s", w, h)
				}
			}
		} else if !strings.Contains(h, `"udpForwarding"`) || !strings.Contains(h, `"socks5"`) {
			t.Fatalf("entry:\n%s", h)
		}
	}
}

// The gate lets through only the tunnel's current tcp targets and only with
// its credentials; socksDial talks to it.
func TestGateAndSocksDial(t *testing.T) {
	ok, other := tcpTarget(t), tcpTarget(t)
	side := Side{Forwards: []Forward{{Listen: 1, Target: "127.0.0.1", TargetPort: ok, Proto: "tcp"}}}
	hot := newHotSet(side)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hp := &HotPlan{Socks: ln.Addr().String(), User: "u1", Pass: "p1", Gate: true}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go acceptLoop(ctx, ln, "gate", func(c net.Conn) { serveGateConn(ctx, c, hp, hot) })
	try := func(user string, port int) error {
		c, err := socksDial(ctx, hp.Socks, user, "p1", "127.0.0.1", port)
		if err != nil {
			return err
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		_, _ = c.Write([]byte("abc"))
		b := make([]byte, 3)
		if _, err := io.ReadFull(c, b); err != nil {
			return err
		}
		if string(b) != "ABC" {
			return fmt.Errorf("got %q", b)
		}
		return nil
	}
	if err := try("u1", ok); err != nil {
		t.Fatalf("allowed target: %v", err)
	}
	if err := try("u1", other); err == nil {
		t.Fatal("gate let through a target that is not the tunnel's")
	}
	if err := try("bad", ok); err == nil {
		t.Fatal("gate accepted wrong credentials")
	}
	side.Forwards = []Forward{{Listen: 2, Target: "127.0.0.1", TargetPort: other, Proto: "tcp"}}
	hot.update(side)
	if err := try("u1", other); err != nil {
		t.Fatalf("new target after update: %v", err)
	}
	if err := try("u1", ok); err == nil {
		t.Fatal("removed target still allowed")
	}
}

// Real binaries: adding and removing tcp forwards on a Hysteria 2 tunnel
// keeps both processes and an open stream running, the new forward works
// at once and a removed one stops.
func TestE2EHy2HotForwards(t *testing.T) {
	src := os.Getenv("VEILON_TUNNEL_TEST_BINS")
	if src == "" {
		t.Skip("VEILON_TUNNEL_TEST_BINS not set")
	}
	echoHost = "127.0.0.2"
	defer func() { echoHost = "127.0.0.1" }()
	tp, tp2 := tcpTarget(t), tcpTarget(t)
	base := t.TempDir()
	bins := installBins(t, src, filepath.Join(base, "bin"))
	o := Options{Transport: "salamander"}
	if err := o.Secrets(Hy2); err != nil {
		t.Fatal(err)
	}
	f1, f2 := freePort(t), freePort(t)
	side := Side{ID: 400, Protocol: Hy2, Peer: "127.0.0.1", ControlPort: freePort(t), ProbePort: freePort(t), Options: o,
		Forwards: []Forward{{Listen: f1, Target: "127.0.0.1", TargetPort: tp, Proto: "tcp"}}}
	re := &Runner{Dir: filepath.Join(base, "entry"), Bins: bins, ProbeEvery: time.Hour}
	rx := &Runner{Dir: filepath.Join(base, "exit"), Bins: bins, ProbeEvery: time.Hour}
	defer re.Stop()
	defer rx.Stop()
	apply := func(s Side) {
		e, x := s, s
		e.Role, x.Role = RoleEntry, RoleExit
		// the entry first: the order a push may come in
		if err := re.Apply([]Side{e}); err != nil {
			t.Fatal(err)
		}
		if err := rx.Apply([]Side{x}); err != nil {
			t.Fatal(err)
		}
	}
	apply(side)
	roundTrip := func(c net.Conn, msg string) error {
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := c.Write([]byte(msg)); err != nil {
			return err
		}
		b := make([]byte, len(msg))
		if _, err := io.ReadFull(c, b); err != nil {
			return err
		}
		if string(b) != strings.ToUpper(msg) {
			return fmt.Errorf("got %q", b)
		}
		return nil
	}
	dial := func(port int) (net.Conn, error) {
		return net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 2*time.Second)
	}
	var held net.Conn
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		c, err := dial(f1)
		if err == nil && roundTrip(c, "one") == nil {
			held = c
			break
		}
		if c != nil {
			c.Close()
		}
		time.Sleep(300 * time.Millisecond)
	}
	if held == nil {
		t.Fatalf("first forward never worked: %v %v", re.Logs(400), rx.Logs(400))
	}
	defer held.Close()
	cfgs := func() string {
		out := ""
		for _, d := range []string{"entry", "exit"} {
			b, _ := os.ReadFile(filepath.Join(base, d, "t400", "hysteria.json"))
			out += fmt.Sprint(len(b))
		}
		return out
	}
	cfgBefore := cfgs()
	logsBefore := len(re.Logs(400)) + len(rx.Logs(400))
	side.Forwards = append(side.Forwards, Forward{Listen: f2, Target: "127.0.0.1", TargetPort: tp2, Proto: "tcp", RealIP: false})
	apply(side)
	// the new forward works on the first try
	c2 := (net.Conn)(nil)
	for k := 0; k < 20; k++ { // the listener opens a moment after Apply
		var err error
		if c2, err = dial(f2); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if c2 == nil {
		t.Fatal("new forward not listening")
	}
	if err := roundTrip(c2, "two"); err != nil {
		t.Fatalf("first stream on the new forward: %v", err)
	}
	c2.Close()
	if err := roundTrip(held, "still"); err != nil {
		t.Fatalf("open stream broke on a forward change: %v", err)
	}
	if cfgs() != cfgBefore || len(re.Logs(400))+len(rx.Logs(400)) != logsBefore {
		t.Fatalf("tool restarted: %v %v", re.Logs(400), rx.Logs(400))
	}
	// remove the first forward: its listener and stream go, the exit
	// no longer lets it through.
	side.Forwards = side.Forwards[1:]
	apply(side)
	time.Sleep(200 * time.Millisecond)
	if err := roundTrip(held, "gone"); err == nil {
		t.Fatal("stream of a removed forward still open")
	}
	if c, err := dial(f1); err == nil {
		c.Close()
		t.Fatal("removed forward still listening")
	}
	c3, err := dial(f2)
	if err != nil {
		t.Fatal(err)
	}
	defer c3.Close()
	if err := roundTrip(c3, "three"); err != nil {
		t.Fatalf("remaining forward: %v", err)
	}
	if st := re.Statuses(); len(st) != 1 || st[0].Error != "" {
		t.Fatalf("entry status %+v", st)
	}
}
