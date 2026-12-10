package xray

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/inbounds"
	"github.com/veilonhq/veilon/panel/internal/testutil"
	"gorm.io/gorm"
)

// pbBytes is a length-delimited protobuf field.
func pbBytes(field int, b []byte) []byte {
	out := pbUvarint(uint64(field<<3 | 2))
	out = append(out, pbUvarint(uint64(len(b)))...)
	return append(out, b...)
}

func pbUvarint(v uint64) []byte {
	var out []byte
	for v >= 0x80 {
		out = append(out, byte(v)|0x80)
		v >>= 7
	}
	return append(out, byte(v))
}

// writeGeosite writes a geosite.dat with the given categories (type 0
// keyword, 1 regexp, 2 domain, 3 full).
func writeGeosite(t *testing.T, path string, cats map[string][]GeoDomain) {
	t.Helper()
	types := map[string]uint64{"keyword": 0, "regexp": 1, "domain": 2, "full": 3}
	var list []byte
	for code, ds := range cats {
		site := pbBytes(1, []byte(code))
		for _, d := range ds {
			dom := append(pbUvarint(1<<3|0), pbUvarint(types[d.Type])...)
			dom = append(dom, pbBytes(2, []byte(d.Value))...)
			site = append(site, pbBytes(2, dom)...)
		}
		list = append(list, pbBytes(1, site)...)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, list, 0o644); err != nil {
		t.Fatal(err)
	}
}

var adultTestDomains = []GeoDomain{{"domain", "adult.example"}, {"full", "www.only.example"}, {"regexp", `^porn\d+\.`}, {"keyword", "xxxkw"}}

func TestGeositeCategory(t *testing.T) {
	p := filepath.Join(t.TempDir(), "geosite.dat")
	writeGeosite(t, p, map[string][]GeoDomain{"CN": {{"domain", "cn.example"}}, "CATEGORY-PORN": adultTestDomains})
	got, err := GeositeCategory(p, "category-porn")
	if err != nil || !reflect.DeepEqual(got, adultTestDomains) {
		t.Fatalf("got %v %v", got, err)
	}
	if v, err := GeositeCategory(p, "category-ads-all"); err != nil || v != nil {
		t.Fatalf("missing category: %v %v", v, err)
	}
	if !HasGeositeCategory(p, "CATEGORY-PORN") || HasGeositeCategory(p, "nope") {
		t.Fatal("HasGeositeCategory")
	}
	// A replaced file is read again.
	time.Sleep(10 * time.Millisecond)
	writeGeosite(t, p, map[string][]GeoDomain{"CATEGORY-PORN": {{"domain", "new.example"}, {"domain", "two.example"}}})
	if got, _ := GeositeCategory(p, "category-porn"); len(got) != 2 || got[0].Value != "new.example" {
		t.Fatalf("not re-read: %v", got)
	}
	_ = os.WriteFile(p, []byte{0x0a, 0xff, 0xff}, 0o644)
	if _, err := GeositeCategory(p, "category-porn"); err == nil {
		t.Fatal("corrupt file accepted")
	}
}

// adultRig: one VLESS inbound with four users in two groups; global,
// group and user settings combine (user > group > global).
func adultRig(t *testing.T, geo bool) (*gorm.DB, string, map[string]db.User) {
	t.Helper()
	g := testutil.DB(t)
	dir := t.TempDir()
	if geo {
		writeGeosite(t, filepath.Join(dir, "xray", "geosite.dat"), map[string][]GeoDomain{"CATEGORY-PORN": adultTestDomains})
	}
	svc := &inbounds.Service{DB: g}
	vl, err := svc.Create(&inbounds.View{Remark: "VL", Enabled: true, Protocol: inbounds.VLESS, Port: 4443, Network: "tcp", Security: "none"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	gOn := db.Group{Name: "on", AdultFilter: db.AdultOn, InboundIDs: "[]", Defaults: "{}", CreatedAt: now, UpdatedAt: now}
	gOff := db.Group{Name: "off", AdultFilter: db.AdultOff, InboundIDs: "[]", Defaults: "{}", CreatedAt: now, UpdatedAt: now}
	g.Create(&gOn)
	g.Create(&gOff)
	us := map[string]db.User{}
	mk := func(name string, grp *db.Group, mode string) {
		u := db.User{Username: name, Status: db.StatusActive, UUID: "8c5f8a2e-7a3c-4d5e-9f00-1122334455" + name[:2], Password: "pw-" + name, SubToken: "tok-" + name,
			AdultFilter: mode, CreatedAt: now, UpdatedAt: now}
		if grp != nil {
			u.GroupID = &grp.ID
		}
		if err := g.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		g.Create(&db.UserInbound{UserID: u.ID, InboundID: vl.ID})
		us[name] = u
	}
	mk("aa-plain", nil, "")
	mk("bb-gon", &gOn, "")
	mk("cc-gon-uoff", &gOn, db.AdultOff)
	mk("dd-goff-uon", &gOff, db.AdultOn)
	mk("ee-goff", &gOff, "")
	return g, dir, us
}

type adultCfg struct {
	Inbounds []map[string]any `json:"inbounds"`
	Routing  struct {
		Rules []map[string]any `json:"rules"`
	} `json:"routing"`
}

func adultBuild(t *testing.T, tx *gorm.DB, dir string) (adultCfg, *Input) {
	t.Helper()
	in, err := LoadInput(tx, dir, 31099)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	var c adultCfg
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return c, in
}

func adultRule(c adultCfg) map[string]any {
	for _, r := range c.Routing.Rules {
		if ds, ok := r["domain"].([]any); ok && len(ds) == 1 && ds[0] == AdultGeosite {
			return r
		}
	}
	return nil
}

func ruleUsers(r map[string]any) []string {
	var out []string
	for _, u := range r["user"].([]any) {
		out = append(out, u.(string))
	}
	return out
}

func TestAdultFilterPolicy(t *testing.T) {
	tx, dir, us := adultRig(t, true)
	set := func(on bool) {
		st := db.LoadSettings(tx)
		st.AdultBlock = on
		if err := db.SaveSettings(tx, st); err != nil {
			t.Fatal(err)
		}
	}
	e := func(n string) string { u := us[n]; return Email(&u) }
	// Global off: the "on" group member and the user turned on.
	c, _ := adultBuild(t, tx, dir)
	r := adultRule(c)
	if r == nil || r["outboundTag"] != TagBlocked {
		t.Fatalf("no rule %v", c.Routing.Rules)
	}
	if got, want := ruleUsers(r), []string{e("bb-gon"), e("dd-goff-uon")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("users %v want %v", got, want)
	}
	// Sniffing on, route only, for the inbound (it has filtered users).
	sn, _ := c.Inbounds[len(c.Inbounds)-1]["sniffing"].(map[string]any)
	for _, ib := range c.Inbounds {
		if ib["port"] == float64(4443) {
			sn, _ = ib["sniffing"].(map[string]any)
		}
	}
	if sn == nil || sn["enabled"] != true {
		t.Fatalf("sniffing %v", sn)
	}
	// Global on: everyone but the user turned off and the "off" group's
	// member who did not turn it on.
	set(true)
	c, _ = adultBuild(t, tx, dir)
	if got, want := ruleUsers(adultRule(c)), []string{e("aa-plain"), e("bb-gon"), e("dd-goff-uon")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("global on users %v want %v", got, want)
	}
	// Everyone on: one rule without a user list.
	tx.Model(&db.User{}).Where("1 = 1").Update("adult_filter", db.AdultOn)
	c, in := adultBuild(t, tx, dir)
	r = adultRule(c)
	if r == nil || r["user"] != nil || !in.Policy.AdultAll {
		t.Fatalf("all: %v", r)
	}
	// Everyone off: no rule, no forced sniffing change.
	tx.Model(&db.User{}).Where("1 = 1").Update("adult_filter", db.AdultOff)
	c, _ = adultBuild(t, tx, dir)
	if adultRule(c) != nil {
		t.Fatal("rule while everyone is off")
	}
}

// Without the category (or geosite.dat) nothing is blocked and a warning
// names the fix.
func TestAdultFilterNoGeosite(t *testing.T) {
	tx, dir, _ := adultRig(t, false)
	c, in := adultBuild(t, tx, dir)
	if adultRule(c) != nil {
		t.Fatal("rule without geosite.dat")
	}
	found := false
	for _, w := range in.Skipped {
		if w == "adult content filter: geosite.dat is missing (run: veilon geo update)" {
			found = true
		}
	}
	if !found {
		t.Fatalf("warnings %v", in.Skipped)
	}
}

func TestEnsureSniffingKeepsAdminChoice(t *testing.T) {
	x := obj{"sniffing": obj{"enabled": false, "destOverride": []string{"fakedns"}, "metadataOnly": true, "routeOnly": false}}
	ensureSniffing(x)
	sn := x["sniffing"].(obj)
	if sn["enabled"] != true || sn["metadataOnly"] != nil || sn["routeOnly"] != false ||
		!reflect.DeepEqual(sn["destOverride"], []string{"fakedns", "http", "tls", "quic"}) {
		t.Fatalf("%v", sn)
	}
	y := obj{}
	ensureSniffing(y)
	if s := y["sniffing"].(obj); s["routeOnly"] != true || s["enabled"] != true {
		t.Fatalf("%v", s)
	}
}
