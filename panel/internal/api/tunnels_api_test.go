package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/nodes"
	"github.com/veilonhq/veilon/panel/internal/tunnel"
	"github.com/veilonhq/veilon/panel/internal/tunnels"
)

func errOf(r map[string]any) map[string]any {
	e, _ := r["error"].(map[string]any)
	if e == nil {
		return map[string]any{}
	}
	return e
}

// Tunnels: CRUD, secrets kept out of the API, ports locked both ways
// against inbounds, inbounds served through a tunnel (placement, links,
// entry port checks) and the sides each server runs.
func TestTunnelsAPI(t *testing.T) {
	c, srv := setup(t)
	_ = db.SaveSettings(srv.DB, db.Settings{PanelPort: 9000, PanelPath: "secret", SubPath: "sub", SubUpdateHours: 12, Language: "en", Timezone: "UTC", ServerAddress: "ir.example.com"})
	srv.ReloadSettings()
	m := &nodes.Manager{DB: srv.DB, DataDir: t.TempDir(), PKI: &nodes.PKI{Dir: t.TempDir()}}
	tun := &tunnels.Service{DB: srv.DB, ReservedPorts: func() []int { return []int{9000} }, MainAddress: func() string { return "ir.example.com" }}
	tun.Hook(srv.Inbounds)
	srv.Tunnels = tun
	srv.Nodes = &nodes.Service{DB: srv.DB, PKI: m.PKI, Manager: m, InUse: tun.NodeInUse}
	const api = "/secret/api/v1"
	_, r, _ := c.do("POST", api+"/auth/login", map[string]string{"username": "root", "password": "password123"})
	c.tok = r["token"].(string)
	code, r, _ := c.do("POST", api+"/nodes", map[string]any{"name": "DE", "address": "de.example.com"})
	if code != 201 {
		t.Fatalf("node %d %v", code, r)
	}
	nid := r["node"].(map[string]any)["id"].(float64)
	if code, r, _ = c.do("POST", api+"/inbounds", map[string]any{"remark": "M", "protocol": "vless", "port": 443}); code != 201 {
		t.Fatalf("inbound %d %v", code, r)
	}

	// create
	body := map[string]any{"name": "T1", "protocol": "rathole", "entry_node_id": 0, "exit_node_id": nid, "control_port": 2333,
		"forwards": []map[string]any{{"listen": 8443, "target_port": 8443, "proto": "tcp"}}}
	code, r, _ = c.do("POST", api+"/tunnels", body)
	if code != 201 {
		t.Fatalf("create %d %v", code, r)
	}
	tid := r["id"].(float64)
	raw, _ := json.Marshal(r)
	var row db.Tunnel
	srv.DB.First(&row, int64(tid))
	var o tunnel.Options
	_ = json.Unmarshal([]byte(row.Options), &o)
	if o.Token == "" || o.NoisePrivate == "" || o.Transport != "noise" || strings.Contains(string(raw), o.Token) || strings.Contains(string(raw), o.NoisePrivate) {
		t.Fatalf("secrets: transport %q, leaked %v", o.Transport, strings.Contains(string(raw), o.Token))
	}
	if r["probe_port"].(float64) < 40000 || r["exit_name"] != "DE" || r["entry_name"] != "main" {
		t.Fatalf("create view %v", r)
	}
	// same name, bad protocol, same servers, unsupported transport
	for _, bad := range []map[string]any{
		{"name": "t1", "protocol": "rathole", "entry_node_id": 0, "exit_node_id": nid},
		{"name": "X", "protocol": "nope", "entry_node_id": 0, "exit_node_id": nid},
		{"name": "X", "protocol": "gost", "entry_node_id": nid, "exit_node_id": nid},
		{"name": "X", "protocol": "backhaul", "entry_node_id": 0, "exit_node_id": nid, "options": map[string]any{"transport": "noise"}},
		{"name": "X", "protocol": "xray_reverse", "entry_node_id": 0, "exit_node_id": nid, "forwards": []map[string]any{{"listen": 5000, "target_port": 5000, "proto": "udp"}}},
	} {
		if code, r, _ = c.do("POST", api+"/tunnels", bad); code != 400 && code != 409 {
			t.Fatalf("bad tunnel accepted %v: %d %v", bad, code, r)
		}
	}

	// tunnel ports vs inbounds, both ways
	code, r, _ = c.do("POST", api+"/inbounds", map[string]any{"remark": "C", "protocol": "vless", "port": 8443})
	if e := errOf(r); code != 409 || e["tunnel"] != "T1" || e["server"] != "main" {
		t.Fatalf("inbound on a tunnel port: %d %v", code, r)
	}
	code, r, _ = c.do("POST", api+"/inbounds", map[string]any{"remark": "C", "protocol": "vless", "port": 2333})
	if code != 409 {
		t.Fatalf("inbound on the tunnel's control port: %d %v", code, r)
	}
	code, r, _ = c.do("POST", api+"/tunnels", map[string]any{"name": "T2", "protocol": "gost", "entry_node_id": 0, "exit_node_id": nid,
		"forwards": []map[string]any{{"listen": 443, "target_port": 443}}})
	if e := errOf(r); code != 409 || e["inbound"] != "M" {
		t.Fatalf("tunnel on an inbound port: %d %v", code, r)
	}
	code, r, _ = c.do("POST", api+"/tunnels", map[string]any{"name": "T2", "protocol": "gost", "entry_node_id": 0, "exit_node_id": nid,
		"forwards": []map[string]any{{"listen": 8443, "target_port": 1}}})
	if e := errOf(r); code != 409 || e["tunnel"] != "T1" {
		t.Fatalf("tunnel on another tunnel's port: %d %v", code, r)
	}
	// GOST relay listens on the exit: a node inbound on that port clashes
	code, r, _ = c.do("POST", api+"/tunnels", map[string]any{"name": "T2", "protocol": "gost", "entry_node_id": 0, "exit_node_id": nid, "control_port": 7443})
	if code != 201 {
		t.Fatalf("gost %d %v", code, r)
	}
	code, r, _ = c.do("POST", api+"/inbounds", map[string]any{"remark": "N", "protocol": "vless", "port": 7443, "node_ids": []float64{nid}})
	if e := errOf(r); code != 409 || e["server"] != "node" || e["tunnel"] != "T2" {
		t.Fatalf("node inbound on the gost port: %d %v", code, r)
	}
	if code, r, _ = c.do("POST", api+"/inbounds", map[string]any{"remark": "N", "protocol": "vless", "port": 7443}); code != 201 {
		t.Fatalf("main inbound on the node-only gost port: %d %v", code, r)
	}

	// an inbound through T1: it runs on the exit (the node), links use the
	// entry server's address and the entry port
	code, r, _ = c.do("POST", api+"/inbounds", map[string]any{"remark": "VT", "protocol": "vless", "port": 2096, "tunnel_id": tid, "tunnel_port": 9443})
	if code != 201 || r["serve_main"] != false || len(r["node_ids"].([]any)) != 1 || r["tunnel_port"].(float64) != 9443 {
		t.Fatalf("through tunnel %d %v", code, r)
	}
	vt := r["id"].(float64)
	code, r, _ = c.do("POST", api+"/inbounds", map[string]any{"remark": "VT2", "protocol": "vless", "port": 2097, "tunnel_id": tid, "tunnel_port": 443})
	if e := errOf(r); code != 409 || e["field"] != "tunnel_port" || e["inbound"] != "M" {
		t.Fatalf("entry port on an inbound: %d %v", code, r)
	}
	code, r, _ = c.do("POST", api+"/inbounds", map[string]any{"remark": "VT2", "protocol": "vless", "port": 2097, "tunnel_id": tid, "tunnel_port": 9443})
	if code != 409 {
		t.Fatalf("entry port taken twice: %d %v", code, r)
	}
	code, r, _ = c.do("POST", api+"/inbounds", map[string]any{"remark": "C9", "protocol": "vless", "port": 9443})
	if e := errOf(r); code != 409 || e["inbound"] != "VT" {
		t.Fatalf("main inbound on an entry port: %d %v", code, r)
	}
	code, r, _ = c.do("POST", api+"/tunnels", map[string]any{"name": "XR", "protocol": "xray_reverse", "entry_node_id": 0, "exit_node_id": nid})
	if code != 201 {
		t.Fatalf("xray reverse %d %v", code, r)
	}
	xr := r["id"].(float64)
	code, r, _ = c.do("POST", api+"/inbounds", map[string]any{"remark": "HY", "protocol": "hysteria", "port": 3443, "tunnel_id": xr})
	if code != 400 {
		t.Fatalf("udp inbound through a tcp-only tunnel: %d %v", code, r)
	}
	// edit keeps the inbound's own entry port
	if code, r, _ = c.do("PATCH", api+"/inbounds/"+ftoa(vt), map[string]any{"remark": "VT"}); code != 200 {
		t.Fatalf("edit through-tunnel inbound: %d %v", code, r)
	}

	code, r, _ = c.do("POST", api+"/users", map[string]any{"username": "user1", "inbound_ids": []float64{vt}})
	if code != 201 {
		t.Fatalf("user %d %v", code, r)
	}
	uid := r["id"].(float64)
	code, r, _ = c.do("GET", api+"/users/"+ftoa(uid)+"/links", nil)
	links, _ := r["links"].([]any)
	if code != 200 || len(links) != 1 || !strings.Contains(links[0].(map[string]any)["uri"].(string), "@ir.example.com:9443") {
		t.Fatalf("links %d %v", code, r)
	}

	// sides: the main server is T1's entry (with the inbound's forward),
	// the node its exit
	sides, _ := tun.Sides(0)
	var s0 *tunnel.Side
	for i := range sides {
		if sides[i].ID == int64(tid) {
			s0 = &sides[i]
		}
	}
	if s0 == nil || s0.Role != tunnel.RoleEntry || s0.Peer != "de.example.com" || len(s0.Forwards) != 2 || s0.Forwards[1].Listen != 9443 || s0.Forwards[1].TargetPort != 2096 || s0.Options.Token == "" {
		t.Fatalf("main sides %+v", sides)
	}
	ns, _ := tun.Sides(int64(nid))
	if len(ns) != 3 || ns[0].Role != tunnel.RoleExit || ns[0].Peer != "ir.example.com" {
		t.Fatalf("node sides %+v", ns)
	}

	// in use: tunnel delete and node delete refused; switching T1's servers too
	if code, r, _ = c.do("DELETE", api+"/tunnels/"+ftoa(tid), nil); code != 409 || errOf(r)["code"] != "in_use" {
		t.Fatalf("delete in use: %d %v", code, r)
	}
	if code, r, _ = c.do("PATCH", api+"/tunnels/"+ftoa(tid), map[string]any{"entry_node_id": nid, "exit_node_id": 0}); code != 409 {
		t.Fatalf("move in use: %d %v", code, r)
	}
	if code, r, _ = c.do("DELETE", api+"/nodes/"+ftoa(nid), nil); code != 409 || errOf(r)["code"] != "in_use" {
		t.Fatalf("node delete with tunnels: %d %v", code, r)
	}
	// edit keeps secrets
	if code, r, _ = c.do("PATCH", api+"/tunnels/"+ftoa(tid), map[string]any{"name": "T1b"}); code != 200 || r["name"] != "T1b" {
		t.Fatalf("rename %d %v", code, r)
	}
	var row2 db.Tunnel
	srv.DB.First(&row2, int64(tid))
	var o2 tunnel.Options
	_ = json.Unmarshal([]byte(row2.Options), &o2)
	if o2.Token != o.Token || o2.NoisePrivate != o.NoisePrivate {
		t.Fatal("secrets changed on rename")
	}
	// restart: both sides change (a new restart count), secrets kept;
	// a disabled tunnel is refused
	restarts := func() (int64, string) {
		ss, _ := tun.Sides(0)
		for _, x := range ss {
			if x.ID == int64(tid) {
				return x.Options.Restarts, x.Options.Token
			}
		}
		return -1, ""
	}
	n0, _ := restarts()
	if code, r, _ = c.do("POST", api+"/tunnels/"+ftoa(tid)+"/restart", nil); code != 200 || r["name"] != "T1b" {
		t.Fatalf("restart %d %v", code, r)
	}
	if n1, tok := restarts(); n0 < 0 || n1 != n0+1 || tok != o.Token {
		t.Fatalf("restart count %d -> %d, token kept %v", n0, n1, tok == o.Token)
	}
	if code, r, _ = c.do("POST", api+"/tunnels/9999/restart", nil); code != 404 {
		t.Fatalf("restart missing %d %v", code, r)
	}
	if code, r, _ = c.do("PATCH", api+"/tunnels/"+ftoa(tid), map[string]any{"enabled": false}); code != 200 {
		t.Fatalf("disable %d %v", code, r)
	}
	if code, r, _ = c.do("POST", api+"/tunnels/"+ftoa(tid)+"/restart", nil); code != 400 {
		t.Fatalf("restart disabled %d %v", code, r)
	}
	if code, r, _ = c.do("PATCH", api+"/tunnels/"+ftoa(tid), map[string]any{"enabled": true}); code != 200 {
		t.Fatalf("enable %d %v", code, r)
	}
	if code, r, _ = c.do("PATCH", api+"/inbounds/"+ftoa(vt), map[string]any{"tunnel_id": 0}); code != 200 {
		t.Fatalf("off tunnel %d %v", code, r)
	}
	if code, r, _ = c.do("DELETE", api+"/tunnels/"+ftoa(tid), nil); code != 200 {
		t.Fatalf("delete %d %v", code, r)
	}
	if code, r, _ = c.do("GET", api+"/tunnels/meta", nil); code != 200 || len(r["protocols"].([]any)) != 11 {
		t.Fatalf("meta %d %v", code, r)
	}
}
func ftoa(f float64) string { return itoa(int(f)) }
