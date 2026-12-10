package tunnels

import (
	"testing"
	"time"

	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/testutil"
	"github.com/veilonhq/veilon/panel/internal/tunnel"
)

func ptr[T any](v T) *T { return &v }

func TestStatesAndSides(t *testing.T) {
	gdb := testutil.DB(t)
	now := time.Now().UTC()
	n := db.Node{Name: "DE", Address: "de.example.com", APIPort: 62050, Enabled: true, CreatedAt: now, UpdatedAt: now}
	gdb.Create(&n)
	caps := []string{"update"}
	var sts []tunnel.Status
	s := &Service{DB: gdb, MainAddress: func() string { return "ir.example.com" },
		NodeCaps:   func(int64) ([]string, bool) { return caps, true },
		SideStatus: func(int64) ([]tunnel.Status, bool) { return sts, true }}
	v, err := s.Create(Input{Name: ptr("T"), Protocol: ptr(tunnel.GOST), EntryNodeID: ptr(int64(0)), ExitNodeID: ptr(n.ID),
		Forwards: &[]tunnel.Forward{{Listen: 443, TargetPort: 443, Proto: "udp"}}})
	if err != nil {
		t.Fatal(err)
	}
	if v.Status.State != "needs_update" || len(v.Status.NeedsUpdate) != 1 || v.Options.Mode != "relay" || v.ControlPort == 0 {
		t.Fatalf("old agent: %+v", v)
	}
	if v.Forwards[0].Target != "127.0.0.1" {
		t.Fatalf("default target %+v", v.Forwards)
	}
	caps = append(caps, CapTunnel)
	v, _ = s.Get(v.ID)
	if v.Status.State != "starting" {
		t.Fatalf("no status yet: %+v", v.Status)
	}
	sts = []tunnel.Status{{ID: v.ID, Role: "entry", Running: true, Up: true, LatencyMS: 42, CheckedAt: "x"}, {ID: v.ID, Role: "exit", Running: true}}
	v, _ = s.Get(v.ID)
	if v.Status.State != "up" || v.Status.LatencyMS != 42 {
		t.Fatalf("up: %+v", v.Status)
	}
	sts[0].Up, sts[0].ProbeErr = false, "refused"
	v, _ = s.Get(v.ID)
	if v.Status.State != "down" || v.Status.Error != "refused" {
		t.Fatalf("down: %+v", v.Status)
	}
	// GOST relay: the tunnel port is on the exit, the main server is the entry
	main, _ := s.Sides(0)
	node, _ := s.Sides(n.ID)
	if len(main) != 1 || main[0].Role != tunnel.RoleEntry || main[0].Peer != "de.example.com" || len(node) != 1 || node[0].Peer != "ir.example.com" ||
		main[0].Self != "ir.example.com" || node[0].Self != "de.example.com" {
		t.Fatalf("sides %+v %+v", main, node)
	}
	if hs := s.Ports(n.ID); len(hs) != 2 { // control + probe on the exit
		t.Fatalf("exit ports %+v", hs)
	}
	// a disabled node runs nothing, and neither does the main server's end
	gdb.Model(&db.Node{}).Where("id = ?", n.ID).Update("enabled", false)
	main, _ = s.Sides(0)
	node, _ = s.Sides(n.ID)
	if len(main) != 0 || len(node) != 0 {
		t.Fatalf("disabled node: %+v %+v", main, node)
	}
	if err := s.NodeInUse(n.ID); err == nil {
		t.Fatal("node delete allowed while it is an end")
	}
	// switched off
	if _, err := s.Update(v.ID, Input{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	v, _ = s.Get(v.ID)
	if v.Status.State != "disabled" {
		t.Fatalf("disabled: %+v", v.Status)
	}
	// changing the mode to forward drops the tunnel port
	v2, err := s.Update(v.ID, Input{Options: &OptionsInput{Mode: ptr("forward")}})
	if err != nil || v2.ControlPort != 0 {
		t.Fatalf("forward: %v %+v", err, v2)
	}
}

// The newer protocols run only on agents that announce them; an older
// agent keeps its other tunnels (its list never carries one it would
// refuse) and the tunnel says the node needs an update.
func TestMoreProtocolsNeedTheCap(t *testing.T) {
	gdb := testutil.DB(t)
	now := time.Now().UTC()
	n := db.Node{Name: "DE", Address: "de.example.com", APIPort: 62050, Enabled: true, CreatedAt: now, UpdatedAt: now}
	gdb.Create(&n)
	caps := []string{CapTunnel, CapTunnelRealIP}
	s := &Service{DB: gdb, MainAddress: func() string { return "ir.example.com" },
		NodeCaps: func(int64) ([]string, bool) { return caps, true }}
	for _, p := range tunnel.MoreProtocols {
		if _, err := s.Create(Input{Name: ptr("t-" + p), Protocol: ptr(p), EntryNodeID: ptr(int64(0)), ExitNodeID: ptr(n.ID),
			Forwards: &[]tunnel.Forward{}}); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
	if _, err := s.Create(Input{Name: ptr("old"), Protocol: ptr(tunnel.Rathole), EntryNodeID: ptr(int64(0)), ExitNodeID: ptr(n.ID)}); err != nil {
		t.Fatal(err)
	}
	node, _ := s.Sides(n.ID)
	if len(node) != 1 || node[0].Protocol != tunnel.Rathole {
		t.Fatalf("old agent got %+v", node)
	}
	main, _ := s.Sides(0)
	if len(main) != len(tunnel.MoreProtocols)+1 {
		t.Fatalf("main runs %d", len(main))
	}
	vs, _ := s.List()
	for _, v := range vs {
		if tunnel.IsMore(v.Protocol) != (v.Status.State == "needs_update") {
			t.Fatalf("%s state %s", v.Protocol, v.Status.State)
		}
		if !v.RealIP.Capable {
			t.Fatalf("%s not real-IP capable", v.Protocol)
		}
	}
	caps = append(caps, tunnel.CapTunnelMore)
	if node, _ = s.Sides(n.ID); len(node) != len(tunnel.MoreProtocols)+1 {
		t.Fatalf("new agent got %d", len(node))
	}
}
