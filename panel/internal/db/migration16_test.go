package db

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Upgrading a schema-15 database (v0.3.16) adds the adult filter columns
// on users and groups (empty = inherit), changes no existing value and can
// run again.
func TestUpgradeFromSchema15AddsAdultFilter(t *testing.T) {
	gdb := rawSQLite(t, filepath.Join(t.TempDir(), "u15.db"))
	saved := migrations
	migrations = saved[:15]
	if err := Migrate(gdb, "sqlite"); err != nil {
		t.Fatal(err)
	}
	migrations = saved
	if columnCount(t, gdb, "users", "adult_filter") != 0 || columnCount(t, gdb, "user_groups", "adult_filter") != 0 {
		t.Fatal("column exists before schema 16")
	}
	now := time.Now().UTC()
	gdb.Exec(`INSERT INTO user_groups (name, color, ad_block, inbound_ids, defaults, created_at, updated_at) VALUES ('g', '', TRUE, '[]', '{}', ?, ?)`, now, now)
	gdb.Exec(`INSERT INTO users (username, status, uuid, password, sub_token, created_at, updated_at, data_limit, up, down, block_torrent, group_id)
		VALUES ('hosein','active','u-1','p-1','tok-1',?,?,5000,11,22,TRUE,1)`, now, now)
	snap := func() string {
		var us, gs []map[string]any
		gdb.Raw("SELECT id, username, status, data_limit, up, down, block_torrent, group_id FROM users ORDER BY id").Scan(&us)
		gdb.Raw("SELECT id, name, ad_block FROM user_groups ORDER BY id").Scan(&gs)
		return fmt.Sprint(us, gs)
	}
	before := snap()
	for i := 0; i < 2; i++ {
		if err := Migrate(gdb, "sqlite"); err != nil {
			t.Fatal(err)
		}
	}
	if v := SchemaVersion(gdb); v != len(migrations) || v < 16 {
		t.Fatalf("schema %d", v)
	}
	if after := snap(); after != before {
		t.Fatalf("data changed by the upgrade:\n%s\n%s", before, after)
	}
	var u User
	gdb.First(&u, 1)
	var g Group
	gdb.First(&g, 1)
	if u.AdultFilter != "" || g.AdultFilter != "" {
		t.Fatalf("not inherit after upgrade: user %q group %q", u.AdultFilter, g.AdultFilter)
	}
	gdb.Model(&u).Update("adult_filter", AdultOff)
	gdb.Model(&g).Update("adult_filter", AdultOn)
	if err := gdb.Exec("DELETE FROM schema_migrations WHERE version = 16").Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(gdb, "sqlite"); err != nil {
		t.Fatalf("schema 16 not idempotent: %v", err)
	}
	gdb.First(&u, 1)
	gdb.First(&g, 1)
	if u.AdultFilter != AdultOff || g.AdultFilter != AdultOn {
		t.Fatalf("values lost on re-run: user %q group %q", u.AdultFilter, g.AdultFilter)
	}
}

func TestSchema16Dialects(t *testing.T) {
	m := migrations[15]
	if m.Version != 16 || LatestSchema() < 16 {
		t.Fatalf("migration 16 at index 15 is %d (latest %d)", m.Version, LatestSchema())
	}
	for _, d := range []string{"sqlite", "postgres"} {
		for _, st := range m.SQL {
			if s := dialect(st, d); strings.Contains(s, "{{") {
				t.Fatalf("%s: unrendered placeholder: %s", d, s)
			}
			if !reAddColumn.MatchString(st) {
				t.Fatalf("not handled idempotently: %s", st)
			}
		}
	}
}

func TestAdultEffective(t *testing.T) {
	cases := []struct {
		global      bool
		group, user string
		want        bool
	}{
		{false, "", "", false},
		{true, "", "", true},
		{false, AdultOn, "", true},
		{true, AdultOff, "", false},
		{true, AdultOn, AdultOff, false},
		{false, AdultOff, AdultOn, true},
		{false, "", AdultOn, true},
		{true, "", AdultOff, false},
	}
	for _, c := range cases {
		if got := AdultEffective(c.global, c.group, c.user); got != c.want {
			t.Errorf("AdultEffective(%v, %q, %q) = %v", c.global, c.group, c.user, got)
		}
	}
	for in, want := range map[string]string{"": "", "inherit": "", " ON ": "on", "off": "off"} {
		if got, ok := NormAdult(in); !ok || got != want {
			t.Errorf("NormAdult(%q) = %q %v", in, got, ok)
		}
	}
	if _, ok := NormAdult("maybe"); ok {
		t.Error("NormAdult accepted maybe")
	}
	if AdultAPI("") != "inherit" || AdultAPI("on") != "on" || AdultAPI("x") != "inherit" {
		t.Error("AdultAPI")
	}
}
