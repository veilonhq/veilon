package tgbot_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/veilonhq/veilon/panel/internal/api"
	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/tgbot"
	"github.com/veilonhq/veilon/panel/internal/tunnel"
	"github.com/veilonhq/veilon/panel/internal/tunnels"
)

func newTunnelRig(t *testing.T) *rig {
	return newRigWith(t, func(srv *api.Server, b *tgbot.Bot) {
		tun := &tunnels.Service{DB: srv.DB, ReservedPorts: func() []int { return []int{9000} }, MainAddress: func() string { return "1.2.3.4" }}
		tun.Hook(srv.Inbounds)
		srv.Tunnels = tun
	})
}

// createTunnel makes a Hysteria 2 tunnel main -> a new node with one port
// and some counted traffic.
func (r *rig) createTunnel(name string) (tid, nid int64) {
	r.t.Helper()
	nid = r.createNode(name + "-node")
	st, raw := r.srv.Do(context.Background(), r.root(), "POST", "/tunnels", map[string]any{"name": name, "protocol": "hysteria2", "entry_node_id": 0, "exit_node_id": nid,
		"forwards": []map[string]any{{"listen": 8443, "target_port": 443, "proto": "tcp"}}, "options": map[string]any{"transport": "salamander"}})
	if st != 201 {
		r.t.Fatalf("tunnel %d %s", st, raw)
	}
	var v struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(raw, &v)
	now := time.Now().UTC().Truncate(time.Hour)
	if err := tunnels.ApplyTrafficTx(r.gdb, 0, []tunnel.Traffic{{ID: v.ID, Listen: 8443, Proto: "tcp", Up: 3 << 20, Down: 5 << 30}}, now.Add(-48*time.Hour)); err != nil {
		r.t.Fatal(err)
	}
	if err := tunnels.ApplyTrafficTx(r.gdb, 0, []tunnel.Traffic{{ID: v.ID, Listen: 8443, Proto: "tcp", Up: 1 << 20, Down: 1 << 30}}, now); err != nil {
		r.t.Fatal(err)
	}
	return v.ID, nid
}

func (r *rig) tunnelRow(id int64) (db.Tunnel, bool) {
	var t db.Tunnel
	err := r.gdb.First(&t, id).Error
	return t, err == nil
}

func TestTunnelsListAndDetail(t *testing.T) {
	r := newTunnelRig(t)
	tid, _ := r.createTunnel("IR-DE")
	home := r.start()
	r.press(button(t, home, "تانل ها"), "<b>تانل ها</b>")
	list := r.press("tl", "<b>تانل ها</b>")
	kb := fmt.Sprint(list.p["reply_markup"])
	// never reached node: one end is not reachable; totals ↓6 GB ↑4 MB
	if !strings.Contains(kb, "🟠 IR-DE") || !strings.Contains(kb, "↓ ۶ GB") || !strings.Contains(kb, "↑ ۴ MB") {
		t.Fatalf("list %v", kb)
	}
	if !strings.Contains(fmt.Sprint(list.p["text"]), "پنل وب") {
		t.Fatalf("list should say new tunnels are made in the web panel: %v", list.p["text"])
	}
	v := r.press(fmt.Sprintf("tv:%d", tid), "IR-DE")
	text := fmt.Sprint(v.p["text"])
	for _, w := range []string{"Hysteria 2 · salamander", "سرور اصلی</b> ➜ <b>IR-DE-node", "در دسترس نیست: main", "8443/tcp", "127.0.0.1:443", "۳۰ روز اخیر", "↓ ۶ GB", "پرکارترین روز"} {
		if !strings.Contains(text, w) {
			t.Fatalf("detail lacks %q:\n%s", w, text)
		}
	}
	if strings.Contains(text, "\u200c") {
		t.Fatal("ZWNJ in the screen")
	}
	kb = fmt.Sprint(v.p["reply_markup"])
	for _, w := range []string{"خاموش کردن", "شروع دوباره", "حذف"} {
		if !strings.Contains(kb, w) {
			t.Fatalf("detail buttons lack %q: %s", w, kb)
		}
	}
	// English
	if err := db.SetSetting(r.gdb, fmt.Sprintf("_telegram_lang_%d", adminID), "en"); err != nil {
		t.Fatal(err)
	}
	for _, s := range []struct{ data, want string }{{"tl", "Tunnels"}, {fmt.Sprintf("tv:%d", tid), "Last 30 days"}, {fmt.Sprintf("tr:%d", tid), "Restart both ends"}, {fmt.Sprintf("td:%d", tid), "Delete tunnel"}} {
		c := r.press(s.data, s.want)
		if m := rePersian.FindString(fmt.Sprint(c.p["text"]) + fmt.Sprint(c.p["reply_markup"])); m != "" {
			t.Errorf("%s: Persian left: %v", s.data, c.p["text"])
		}
	}
}

func TestTunnelToggleRestartDelete(t *testing.T) {
	r := newTunnelRig(t)
	tid, _ := r.createTunnel("IR-NL")
	r.start()
	// off (no inbounds: no question), then on
	v := r.press(fmt.Sprintf("tv:%d", tid), "IR-NL")
	r.press(button(t, v, "خاموش کردن"), "⛔️ خاموش")
	if row, _ := r.tunnelRow(tid); row.Enabled {
		t.Fatal("still enabled")
	}
	v = r.press(fmt.Sprintf("tv:%d", tid), "IR-NL")
	if strings.Contains(fmt.Sprint(v.p["reply_markup"]), "شروع دوباره") {
		t.Fatal("restart offered on a disabled tunnel")
	}
	r.press(button(t, v, "روشن کردن"), "IR-NL")
	if row, _ := r.tunnelRow(tid); !row.Enabled {
		t.Fatal("not enabled again")
	}
	// restart asks first, then bumps the restart count
	c := r.press(fmt.Sprintf("tr:%d", tid), "از نو راه اندازی شوند")
	row, _ := r.tunnelRow(tid)
	var o tunnel.Options
	_ = json.Unmarshal([]byte(row.Options), &o)
	if o.Restarts != 0 {
		t.Fatal("restarted before confirm")
	}
	// the result shows on the screen (the press was already answered by
	// the progress screen, so a toast would be lost)
	r.press(button(t, c, "بله"), "تانل از نو شروع شد")
	row, _ = r.tunnelRow(tid)
	_ = json.Unmarshal([]byte(row.Options), &o)
	if o.Restarts != 1 {
		t.Fatalf("restarts %d", o.Restarts)
	}
	var e db.AuditLog
	r.gdb.Where("action = ?", "tunnel.restart").Limit(1).Find(&e)
	if e.AdminName != fmt.Sprintf("telegram:%d", adminID) {
		t.Fatalf("audit actor %q", e.AdminName)
	}
	// an inbound on the tunnel: turning off asks, delete is refused with
	// the reason
	st, raw := r.srv.Do(context.Background(), r.root(), "POST", "/inbounds", map[string]any{"remark": "Through", "protocol": "vless", "port": 2096, "tunnel_id": tid, "tunnel_port": 9443})
	if st != 201 {
		t.Fatalf("inbound %d %s", st, raw)
	}
	v = r.press(fmt.Sprintf("tv:%d", tid), "Through")
	c = r.press(button(t, v, "خاموش کردن"), "کاربران این ورودی ها وصل نمی شوند")
	r.press(button(t, c, "نه"), "IR-NL")
	if row, _ := r.tunnelRow(tid); !row.Enabled {
		t.Fatal("turned off on no")
	}
	r.press(fmt.Sprintf("td:%d", tid), "تا وقتی روی تانل هستند حذف نمی شود")
	if _, ok := r.tunnelRow(tid); !ok {
		t.Fatal("deleted with an inbound on it")
	}
	var ib db.Inbound
	r.gdb.Where("remark = ?", "Through").First(&ib)
	if st, raw := r.srv.Do(context.Background(), r.root(), "DELETE", fmt.Sprintf("/inbounds/%d", ib.ID), nil); st != 200 && st != 204 {
		t.Fatalf("inbound delete %d %s", st, raw)
	}
	c = r.press(fmt.Sprintf("td:%d", tid), "حذف شود؟")
	if _, ok := r.tunnelRow(tid); !ok {
		t.Fatal("deleted before confirm")
	}
	if c = r.press(button(t, c, "بله"), "<b>تانل ها</b>"); !strings.Contains(fmt.Sprint(c.p["text"]), "حذف شد") {
		t.Fatalf("no deleted note: %v", c.p["text"])
	}
	if _, ok := r.tunnelRow(tid); ok {
		t.Fatal("tunnel still there")
	}
}

// A panel without tunnels (or a removed one) shows the error with a way
// back instead of an empty screen.
func TestTunnelsUnavailable(t *testing.T) {
	r := newRig(t)
	r.start()
	r.press("tl", "انجام نشد")
	r2 := newTunnelRig(t)
	r2.start()
	r2.press("tv:999", "پیدا نشد")
}
