package db

import (
	"path/filepath"
	"testing"
)

// Upgrading a schema-17 database (v0.3.18) adds the retired-traffic table,
// starts it empty and can run again; RetireTraffic adds per owner.
func TestUpgradeFromSchema17AddsRetiredTraffic(t *testing.T) {
	gdb := rawSQLite(t, filepath.Join(t.TempDir(), "u17.db"))
	saved := migrations
	migrations = saved[:17]
	if err := Migrate(gdb, "sqlite"); err != nil {
		t.Fatal(err)
	}
	migrations = saved
	for i := 0; i < 2; i++ {
		if err := Migrate(gdb, "sqlite"); err != nil {
			t.Fatal(err)
		}
	}
	if v := SchemaVersion(gdb); v != len(migrations) || v < 18 {
		t.Fatalf("schema %d", v)
	}
	if m := migrations[17]; m.Version != 18 {
		t.Fatalf("migration 18 at index 17 is %d", m.Version)
	}
	if u, d, err := RetiredTotals(gdb, nil); err != nil || u != 0 || d != 0 {
		t.Fatalf("fresh %d/%d %v", u, d, err)
	}
	sub := int64(3)
	for _, x := range []struct {
		owner    *int64
		up, down int64
	}{{nil, 1, 2}, {nil, 10, 20}, {&sub, 5, 6}, {&sub, -1, 0}, {nil, 0, 0}} {
		if err := RetireTraffic(gdb, x.owner, x.up, x.down); err != nil {
			t.Fatal(err)
		}
	}
	if u, d, _ := RetiredTotals(gdb, nil); u != 16 || d != 28 {
		t.Fatalf("all %d/%d", u, d)
	}
	zero := int64(0)
	if u, d, _ := RetiredTotals(gdb, &zero); u != 11 || d != 22 {
		t.Fatalf("sudo %d/%d", u, d)
	}
	if u, d, _ := RetiredTotals(gdb, &sub); u != 5 || d != 6 {
		t.Fatalf("sub %d/%d", u, d)
	}
	if err := gdb.Exec("DELETE FROM schema_migrations WHERE version = 18").Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(gdb, "sqlite"); err != nil {
		t.Fatalf("schema 18 not idempotent: %v", err)
	}
	if u, _, _ := RetiredTotals(gdb, nil); u != 16 {
		t.Fatalf("re-run lost the tally: %d", u)
	}
}
