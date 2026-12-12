package users

import (
	"testing"
	"time"

	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/testutil"
	"github.com/veilonhq/veilon/panel/internal/usage"
)

// Deleting users (one or in bulk) and resetting their usage never lowers
// the lifetime total; the retired usage stays with the owning admin.
func TestLifetimeTotalSurvivesDeleteAndReset(t *testing.T) {
	gdb := testutil.DB(t)
	s := &Service{DB: gdb}
	sub := int64(7)
	now := time.Now().UTC()
	mk := func(name string, owner *int64, up, down int64) int64 {
		u := db.User{Username: name, Status: db.StatusActive, ResetStrategy: db.ResetNone, UUID: name, Password: "p", SubToken: name,
			Up: up, Down: down, AdminID: owner, CreatedAt: now, UpdatedAt: now}
		if err := gdb.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	a := mk("a", nil, 100, 1000)
	b := mk("b", &sub, 20, 200)
	c := mk("c", &sub, 3, 30)
	d := mk("d", nil, 4, 40)
	total := func() (int64, int64) {
		t.Helper()
		u, dn, err := usage.Totals(gdb)
		if err != nil {
			t.Fatal(err)
		}
		return u, dn
	}
	if u, dn := total(); u != 127 || dn != 1270 {
		t.Fatalf("start %d/%d", u, dn)
	}
	if n, err := s.Delete(a); err != nil || n != 1 {
		t.Fatalf("delete %d %v", n, err)
	}
	if u, dn := total(); u != 127 || dn != 1270 {
		t.Fatalf("after delete %d/%d", u, dn)
	}
	if err := s.ResetTraffic(d); err != nil {
		t.Fatal(err)
	}
	if u, dn := total(); u != 127 || dn != 1270 {
		t.Fatalf("after reset %d/%d", u, dn)
	}
	// bulk delete across owners, with an unknown id
	if n, err := s.Delete(b, c, 999); err != nil || n != 2 {
		t.Fatalf("bulk %d %v", n, err)
	}
	if u, dn := total(); u != 127 || dn != 1270 {
		t.Fatalf("after bulk %d/%d", u, dn)
	}
	var left int64
	gdb.Model(&db.User{}).Count(&left)
	if left != 1 {
		t.Fatalf("users left %d", left)
	}
	// per owner: sudo-owned a + d, sub-admin b + c
	zero := int64(0)
	if u, dn, _ := db.RetiredTotals(gdb, &zero); u != 104 || dn != 1040 {
		t.Fatalf("retired sudo %d/%d", u, dn)
	}
	if u, dn, _ := db.RetiredTotals(gdb, &sub); u != 23 || dn != 230 {
		t.Fatalf("retired sub-admin %d/%d", u, dn)
	}
	// usage after the reset adds on top
	gdb.Model(&db.User{}).Where("id = ?", d).Updates(map[string]any{"up": 1, "down": 2})
	if u, dn := total(); u != 128 || dn != 1272 {
		t.Fatalf("after new usage %d/%d", u, dn)
	}
}
