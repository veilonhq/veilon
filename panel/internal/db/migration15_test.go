package db

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// Upgrading a schema-14 database (v0.3.15) adds the tunnels table and the
// inbounds' tunnel columns (0 = not through a tunnel), changes no existing
// value and can run again.
func TestUpgradeFromSchema14AddsTunnels(t *testing.T) {
	gdb := rawSQLite(t, filepath.Join(t.TempDir(), "u14.db"))
	saved := migrations
	migrations = saved[:14]
	if err := Migrate(gdb, "sqlite"); err != nil {
		t.Fatal(err)
	}
	migrations = saved
	if columnCount(t, gdb, "inbounds", "tunnel_id") != 0 {
		t.Fatal("column exists before schema 15")
	}
	now := time.Now().UTC()
	gdb.Exec(`INSERT INTO inbounds (remark, enabled, protocol, port, listen, network, security, tls, reality, transport, flow, ss_method, ss_server_key, sniffing, address_override, settings, created_at, updated_at)
		VALUES ('a', TRUE, 'vless', 443, '', 'tcp', 'none', '', '', '{}', '', '', '', TRUE, '', '{}', ?, ?)`, now, now)
	snap := func() string {
		var rows []map[string]any
		gdb.Raw("SELECT id, remark, port, protocol, serve_main FROM inbounds ORDER BY id").Scan(&rows)
		return fmt.Sprint(rows)
	}
	before := snap()
	for i := 0; i < 2; i++ {
		if err := Migrate(gdb, "sqlite"); err != nil {
			t.Fatal(err)
		}
	}
	if v := SchemaVersion(gdb); v != len(migrations) || v < 15 {
		t.Fatalf("schema %d", v)
	}
	if after := snap(); after != before {
		t.Fatalf("data changed by the upgrade:\n%s\n%s", before, after)
	}
	var ib Inbound
	gdb.First(&ib)
	if ib.TunnelID != 0 || ib.TunnelPort != 0 {
		t.Fatalf("tunnel columns not zero: %+v", ib)
	}
	if err := gdb.Create(&Tunnel{Name: "t", Protocol: "rathole", ExitNodeID: 1, Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := gdb.Exec("DELETE FROM schema_migrations WHERE version = 15").Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(gdb, "sqlite"); err != nil {
		t.Fatalf("schema 15 not idempotent: %v", err)
	}
	var n int64
	gdb.Model(&Tunnel{}).Count(&n)
	if n != 1 {
		t.Fatalf("tunnel lost on re-run: %d", n)
	}
}
