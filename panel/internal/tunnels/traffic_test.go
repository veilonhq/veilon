package tunnels

import (
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/testutil"
	"github.com/veilonhq/veilon/panel/internal/tunnel"
)

func TestTunnelTrafficStoreHistoryDelete(t *testing.T) {
	gdb := testutil.DB(t)
	now := time.Date(2026, 12, 10, 15, 20, 0, 0, time.UTC)
	n := db.Node{Name: "DE", Address: "de.example.com", APIPort: 62050, Enabled: true, CreatedAt: now, UpdatedAt: now}
	gdb.Create(&n)
	s := &Service{DB: gdb, MainAddress: func() string { return "ir.example.com" }}
	v, err := s.Create(Input{Name: ptr("T"), Protocol: ptr(tunnel.Rathole), EntryNodeID: ptr(n.ID), ExitNodeID: ptr(int64(0)),
		Forwards: &[]tunnel.Forward{{Listen: 443, TargetPort: 443, Proto: "tcp"}, {Listen: 53, TargetPort: 53, Proto: "udp"}}})
	if err != nil {
		t.Fatal(err)
	}
	items := []tunnel.Traffic{{ID: v.ID, Listen: 443, Proto: "tcp", Up: 100, Down: 1000}, {ID: v.ID, Listen: 53, Proto: "udp", Up: 7, Down: 8},
		{ID: 999, Listen: 1, Proto: "tcp", Up: 1, Down: 1}} // no such tunnel
	// the main server is the exit, not the entry: its reads are dropped
	if err := s.StoreTraffic(items, now); err != nil {
		t.Fatal(err)
	}
	if got := s.Totals(v.ID); got.Up != 0 {
		t.Fatalf("exit counted: %+v", got)
	}
	for _, at := range []time.Time{now, now.Add(10 * time.Minute), now.Add(-26 * time.Hour)} {
		if err := gdb.Transaction(func(tx *gorm.DB) error { return ApplyTrafficTx(tx, n.ID, items, at) }); err != nil {
			t.Fatal(err)
		}
	}
	tot := s.Totals(v.ID)
	if tot.Up != 321 || tot.Down != 3024 || len(tot.Forwards) != 2 || tot.Forwards[0].Listen != 53 {
		t.Fatalf("totals %+v", tot)
	}
	var rows int64
	gdb.Model(&db.TunnelTraffic{}).Where("tunnel_id = ?", v.ID).Count(&rows)
	if rows != 4 { // two hours x two forwards
		t.Fatalf("rows %d", rows)
	}
	h, err := s.History(v.ID, 30, now, time.UTC)
	if err != nil || len(h.Points) != 30 || h.Bucket != "day" || h.Up != 321 {
		t.Fatalf("history %v %+v", err, h)
	}
	last := h.Points[29]
	if last.Up != 214 || last.Down != 2016 || h.Points[28].Up != 107 {
		t.Fatalf("days %+v %+v", h.Points[28], last)
	}
	hh, _ := s.History(v.ID, 1, now, time.UTC)
	if hh.Bucket != "hour" || len(hh.Points) != 24 || hh.Points[23].Up != 214 {
		t.Fatalf("hours %+v", hh.Points[23])
	}
	if _, err := s.History(v.ID, 0, now, time.UTC); err == nil {
		t.Fatal("days 0 accepted")
	}
	lv, _ := s.List()
	if lv[0].Traffic.Down != 3024 {
		t.Fatalf("list traffic %+v", lv[0].Traffic)
	}
	// deleting the tunnel removes its traffic
	if err := s.Delete(v.ID); err != nil {
		t.Fatal(err)
	}
	var left int64
	gdb.Model(&db.TunnelTraffic{}).Count(&left)
	var lt int64
	gdb.Model(&db.TunnelTotal{}).Count(&lt)
	if left != 0 || lt != 0 {
		t.Fatalf("left %d %d", left, lt)
	}
}
