package nodes

import (
	"testing"
	"time"

	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/stats"
)

// A deleted node leaves no row in "traffic by server": its per-server
// points go with it, orphans left by older versions are pruned, and the
// breakdown skips any node id that does not exist (the main server always
// shows), so the total matches the rows. Users' counted usage stays.
func TestDeletedNodeTrafficRows(t *testing.T) {
	r := newRig(t)
	keep := r.addNode(t, "keep")
	gone := r.addNode(t, "gone")
	r.gdb.Model(&db.User{}).Where("id = ?", 1).Updates(map[string]any{"up": 111, "down": 222})
	now := time.Now().UTC().Add(-time.Hour)
	for _, p := range []db.TrafficPoint{
		{T: now, Up: 10, Down: 100, NodeID: 0},
		{T: now, Up: 20, Down: 200, NodeID: keep.ID},
		{T: now, Up: 30, Down: 300, NodeID: gone.ID},
		{T: now, Up: 40, Down: 400, NodeID: 999}, // orphan from an older version
	} {
		p := p
		if err := r.gdb.Create(&p).Error; err != nil {
			t.Fatal(err)
		}
	}
	check := func(want map[int64]int64) {
		t.Helper()
		pts, servers, err := stats.TrafficByServer(r.gdb, 24*time.Hour, time.Hour, time.Now(), time.UTC, nil)
		if err != nil {
			t.Fatal(err)
		}
		got := map[int64]int64{}
		var sumServers, sumPoints int64
		for _, s := range servers {
			got[s.ID] = s.Up + s.Down
			sumServers += s.Up + s.Down
		}
		for _, p := range pts {
			sumPoints += p.Up + p.Down
		}
		if len(got) != len(want) {
			t.Fatalf("servers %v, want %v", got, want)
		}
		for id, v := range want {
			if got[id] != v {
				t.Fatalf("servers %v, want %v", got, want)
			}
		}
		if sumServers != sumPoints {
			t.Fatalf("total %d != points %d", sumServers, sumPoints)
		}
	}
	// the orphan is skipped even before it is pruned
	check(map[int64]int64{0: 110, keep.ID: 220, gone.ID: 330})
	if err := r.svc.Delete(gone.ID); err != nil {
		t.Fatal(err)
	}
	var n int64
	r.gdb.Model(&db.TrafficPoint{}).Where("node_id = ?", gone.ID).Count(&n)
	if n != 0 {
		t.Fatalf("%d points of the deleted node left", n)
	}
	check(map[int64]int64{0: 110, keep.ID: 220})
	if got := db.PruneOrphanTraffic(r.gdb); got != 1 {
		t.Fatalf("pruned %d, want 1", got)
	}
	if got := db.PruneOrphanTraffic(r.gdb); got != 0 {
		t.Fatalf("second prune removed %d", got)
	}
	r.gdb.Model(&db.TrafficPoint{}).Count(&n)
	if n != 2 {
		t.Fatalf("%d points left, want main + keep", n)
	}
	var alice db.User
	r.gdb.First(&alice, 1)
	if alice.Up != 111 || alice.Down != 222 {
		t.Fatalf("user usage changed: %d/%d", alice.Up, alice.Down)
	}
}
