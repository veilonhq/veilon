package tunnels

import (
	"testing"
	"time"

	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/testutil"
	"github.com/veilonhq/veilon/panel/internal/tunnel"
)

func TestRealIP(t *testing.T) {
	gdb := testutil.DB(t)
	now := time.Now().UTC()
	n := db.Node{Name: "IR", Address: "ir.example.com", APIPort: 62050, Enabled: true, CreatedAt: now, UpdatedAt: now}
	gdb.Create(&n)
	caps := []string{CapTunnel}
	s := &Service{DB: gdb, MainAddress: func() string { return "de.example.com" },
		NodeCaps: func(int64) ([]string, bool) { return caps, true }}
	// entry = the node (Iran), exit = main
	v, err := s.Create(Input{Name: ptr("R"), Protocol: ptr(tunnel.Rathole), EntryNodeID: ptr(n.ID), ExitNodeID: ptr(int64(0)),
		Forwards: &[]tunnel.Forward{{Listen: 9000, TargetPort: 9000, Proto: "tcp", RealIP: true}}})
	if err != nil {
		t.Fatal(err)
	}
	ibs := []db.Inbound{
		{Remark: "vless", Enabled: true, Protocol: "vless", Port: 443, Network: "tcp", TunnelID: v.ID, TunnelPort: 8443},
		{Remark: "hy2", Enabled: true, Protocol: "hysteria", Port: 8444, TunnelID: v.ID, TunnelPort: 8444},
		{Remark: "anytls", Enabled: true, Protocol: "anytls", Port: 8445, TunnelID: v.ID, TunnelPort: 8445},
	}
	for i := range ibs {
		if err := gdb.Create(&ibs[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	why := func() map[string]string {
		v, _ := s.Get(v.ID)
		out := map[string]string{}
		for _, r := range v.Inbounds {
			out[r.Remark] = r.RealIPWhy
			if r.RealIP {
				out[r.Remark] = "ok"
			}
		}
		return out
	}
	// the node's agent has no real-IP support yet: off everywhere
	if w := why(); w["vless"] != WhyAgent || w["hy2"] != WhyUDP || w["anytls"] != WhyEngine {
		t.Fatalf("old agent: %v", w)
	}
	if len(s.RealIPInbounds()) != 0 || len(s.EntryPorts(n.ID)) != 0 {
		t.Fatal("real IP on with an old agent")
	}
	g, _ := s.Get(v.ID)
	if g.RealIP.Ready || !g.RealIP.Capable || len(g.RealIP.NeedsUpdate) != 1 {
		t.Fatalf("info %+v", g.RealIP)
	}
	// a manual forward never carries it
	for _, f := range g.Forwards {
		if f.InboundID == 0 && f.RealIP {
			t.Fatal("manual forward kept real_ip")
		}
	}
	caps = append(caps, CapTunnelRealIP)
	if w := why(); w["vless"] != "ok" {
		t.Fatalf("new agent: %v", w)
	}
	if m := s.RealIPInbounds(); !m[ibs[0].ID] || len(m) != 1 {
		t.Fatalf("real-IP inbounds %v", m)
	}
	if p := s.EntryPorts(n.ID); len(p) != 1 || p[0] != 8443 {
		t.Fatalf("entry ports %v", p)
	}
	sides, _ := s.Sides(n.ID)
	var rf int
	for _, f := range sides[0].Forwards {
		if f.RealIP {
			rf++
			if f.Listen != 8443 || f.Proto != "tcp" {
				t.Fatalf("forward %+v", f)
			}
		}
	}
	if rf != 1 {
		t.Fatalf("real-IP forwards %d: %+v", rf, sides[0].Forwards)
	}
	if got := tunnel.RealIPEntryPorts(sides); len(got) != 1 || got[0] != 8443 {
		t.Fatalf("agent entry ports %v", got)
	}
	// GOST forward mode: the exit port is public, no real IP
	if _, err := s.Update(v.ID, Input{Protocol: ptr(tunnel.GOST), Options: &OptionsInput{Mode: ptr("forward")}}); err != nil {
		t.Fatal(err)
	}
	if w := why(); w["vless"] != WhyGOSTForward || len(s.RealIPInbounds()) != 0 {
		t.Fatalf("gost forward: %v", w)
	}
	addrs := s.ServerAddresses()
	if len(addrs) < 2 {
		t.Fatalf("server addresses %v", addrs)
	}
}
