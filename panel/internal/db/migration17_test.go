package db

import (
	"path/filepath"
	"testing"
	"time"
)

// Upgrading a schema-16 database (v0.3.17) adds the tunnel traffic tables,
// changes nothing else and can run again; orphan rows are pruned.
func TestUpgradeFromSchema16AddsTunnelTraffic(t *testing.T) {
	gdb := rawSQLite(t, filepath.Join(t.TempDir(), "u16.db"))
	saved := migrations
	migrations = saved[:16]
	if err := Migrate(gdb, "sqlite"); err != nil {
		t.Fatal(err)
	}
	migrations = saved
	now := time.Now().UTC()
	gdb.Exec(`INSERT INTO tunnels (name, protocol, options, forwards, created_at, updated_at) VALUES ('t', 'gost', '{}', '[]', ?, ?)`, now, now)
	for i := 0; i < 2; i++ {
		if err := Migrate(gdb, "sqlite"); err != nil {
			t.Fatal(err)
		}
	}
	if v := SchemaVersion(gdb); v != len(migrations) || v < 17 {
		t.Fatalf("schema %d", v)
	}
	if err := gdb.Create(&TunnelTotal{TunnelID: 1, Listen: 443, Proto: "tcp", Up: 1, Down: 2}).Error; err != nil {
		t.Fatal(err)
	}
	if err := gdb.Create(&TunnelTraffic{TunnelID: 1, Listen: 443, Proto: "tcp", T: now.Truncate(time.Hour), Up: 1, Down: 2}).Error; err != nil {
		t.Fatal(err)
	}
	gdb.Create(&TunnelTotal{TunnelID: 99, Listen: 1, Proto: "tcp", Up: 1})
	if err := gdb.Exec("DELETE FROM schema_migrations WHERE version = 17").Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(gdb, "sqlite"); err != nil {
		t.Fatalf("schema 17 not idempotent: %v", err)
	}
	PruneOrphanTunnelTraffic(gdb)
	var n int64
	gdb.Model(&TunnelTotal{}).Count(&n)
	if n != 1 {
		t.Fatalf("totals after prune %d", n)
	}
}
