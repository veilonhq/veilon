package api

import (
	"testing"

	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/sub"
)

// The adult content filter: the global switch re-renders the cores at
// once (as ad and torrent blocking do), users and groups take
// inherit/on/off, anything else is refused, and the user's own setting
// wins over the group's, which wins over the global one.
func TestAdultFilterAPI(t *testing.T) {
	c, srv := setup(t)
	api := "/secret/api/v1"
	_, lm, _ := c.do("POST", api+"/auth/login", map[string]string{"username": "root", "password": "password123"})
	c.tok = lm["token"].(string)
	reloads := 0
	srv.OnCoreSettings = func() { reloads++ }

	code, m, _ := c.do("GET", api+"/settings", nil)
	if code != 200 || m["adult_block"] != false {
		t.Fatalf("default %d %v", code, m["adult_block"])
	}
	if code, _, _ = c.do("PATCH", api+"/settings", map[string]any{"sub_title": "x"}); code != 200 || reloads != 0 {
		t.Fatalf("unrelated setting reloaded cores: %d %d", code, reloads)
	}
	for i, body := range []map[string]any{{"adult_block": true}, {"ad_block": true}, {"block_torrent": true}} {
		if code, m, _ = c.do("PATCH", api+"/settings", body); code != 200 || reloads != i+1 {
			t.Fatalf("%v: %d reloads %d", body, code, reloads)
		}
	}
	if code, _, _ = c.do("PATCH", api+"/settings", map[string]any{"adult_block": true}); reloads != 3 {
		t.Fatal("unchanged value reloaded cores")
	}
	if !db.LoadSettings(srv.DB).AdultBlock {
		t.Fatal("not stored")
	}

	code, g, _ := c.do("POST", api+"/groups", map[string]any{"name": "kids", "adult_filter": "off"})
	if code != 201 && code != 200 || g["adult_filter"] != "off" {
		t.Fatalf("group %d %v", code, g)
	}
	gid := g["id"].(float64)
	if code, _, _ = c.do("PATCH", api+"/groups/"+itoa(int(gid)), map[string]any{"adult_filter": "maybe"}); code != 400 {
		t.Fatalf("bad group value %d", code)
	}
	code, u, _ := c.do("POST", api+"/users", map[string]any{"username": "alice", "group_id": gid})
	if code != 201 && code != 200 || u["adult_filter"] != "inherit" {
		t.Fatalf("user %d %v", code, u)
	}
	uid := itoa(int(u["id"].(float64)))
	var du db.User
	load := func() bool {
		srv.DB.First(&du, u["id"].(float64))
		return sub.AdultFor(srv.DB, &du)
	}
	if load() {
		t.Fatal("group off should win over global on")
	}
	if code, u, _ = c.do("PATCH", api+"/users/"+uid, map[string]any{"adult_filter": "on"}); code != 200 || u["adult_filter"] != "on" || !load() {
		t.Fatalf("user on %d %v", code, u)
	}
	if code, _, _ = c.do("PATCH", api+"/users/"+uid, map[string]any{"adult_filter": "yes"}); code != 400 {
		t.Fatalf("bad user value %d", code)
	}
	c.do("PATCH", api+"/users/"+uid, map[string]any{"adult_filter": "inherit"})
	c.do("PATCH", api+"/groups/"+itoa(int(gid)), map[string]any{"adult_filter": "inherit"})
	if !load() {
		t.Fatal("global on not inherited")
	}
	c.do("PATCH", api+"/settings", map[string]any{"adult_block": false})
	if load() {
		t.Fatal("global off not inherited")
	}
}
