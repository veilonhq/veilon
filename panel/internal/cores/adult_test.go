package cores

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func pbField(field int, b []byte) []byte {
	out := pbVar(uint64(field<<3 | 2))
	out = append(out, pbVar(uint64(len(b)))...)
	return append(out, b...)
}

func pbVar(v uint64) []byte {
	var out []byte
	for v >= 0x80 {
		out = append(out, byte(v)|0x80)
		v >>= 7
	}
	return append(out, byte(v))
}

// writeAdultGeosite writes a geosite.dat whose category-porn has one entry
// of each type (0 keyword, 1 regexp, 2 domain, 3 full).
func writeAdultGeosite(t *testing.T, dir string) {
	t.Helper()
	site := pbField(1, []byte("CATEGORY-PORN"))
	for _, d := range []struct {
		typ uint64
		v   string
	}{{2, "adult.example"}, {3, "www.only.example"}, {1, `^porn\d+\.`}, {0, "xxxkw"}} {
		dom := append(pbVar(1<<3), pbVar(d.typ)...)
		site = append(site, pbField(2, append(dom, pbField(2, []byte(d.v))...))...)
	}
	_ = os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "geosite.dat"), pbField(1, site), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The adult content filter gives the users it applies to a sniff and a
// reject by the inline category rule-set ahead of their bridge route;
// others are untouched and no rule-set is carried when nobody has it.
func TestSingboxAdultFilter(t *testing.T) {
	in := input(t)
	in.AssetDir = filepath.Join(in.DataDir, "xray")
	b0, _ := SingboxConfig(in, 30555)
	writeAdultGeosite(t, in.AssetDir)
	if b, _ := SingboxConfig(in, 30555); string(b) != string(b0) {
		t.Fatal("config changed without anyone filtered")
	}
	in.Policy.AdultUsers = []string{"7.alice"}
	b, err := SingboxConfig(in, 30555)
	if err != nil || b == nil {
		t.Fatal(err)
	}
	var cfg struct {
		Route struct {
			Rules   []map[string]any `json:"rules"`
			RuleSet []map[string]any `json:"rule_set"`
		} `json:"route"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	rs := cfg.Route.Rules
	user := func(r map[string]any) string { return r["auth_user"].([]any)[0].(string) }
	if len(rs) != 4 || user(rs[0]) != "7.alice" || rs[0]["action"] != "sniff" ||
		rs[1]["action"] != "reject" || !reflect.DeepEqual(rs[1]["rule_set"], []any{SingboxAdultTag}) ||
		rs[2]["outbound"] != "u-7" || user(rs[3]) != "8.bob" || rs[3]["outbound"] != "u-8" {
		t.Fatalf("rules %v", rs)
	}
	if len(cfg.Route.RuleSet) != 1 {
		t.Fatalf("rule_set %v", cfg.Route.RuleSet)
	}
	set := cfg.Route.RuleSet[0]
	r := set["rules"].([]any)[0].(map[string]any)
	if set["type"] != "inline" || set["tag"] != SingboxAdultTag ||
		!reflect.DeepEqual(r["domain"], []any{"adult.example", "www.only.example"}) ||
		!reflect.DeepEqual(r["domain_suffix"], []any{".adult.example"}) ||
		!reflect.DeepEqual(r["domain_regex"], []any{`^porn\d+\.`}) ||
		!reflect.DeepEqual(r["domain_keyword"], []any{"xxxkw"}) {
		t.Fatalf("rule-set %v", set)
	}
	if bin := os.Getenv("VEILON_TEST_SINGBOX"); bin != "" {
		f := filepath.Join(t.TempDir(), "sb.json")
		_ = os.WriteFile(f, b, 0o600)
		if out, err := exec.Command(bin, "check", "-c", f).CombinedOutput(); err != nil {
			t.Fatalf("sing-box check: %v\n%s", err, out)
		}
		t.Log("sing-box check: OK")
	}
	// Everyone: both users get it.
	in.Policy.AdultUsers, in.Policy.AdultAll = nil, true
	b, _ = SingboxConfig(in, 30555)
	cfg.Route.Rules = nil
	_ = json.Unmarshal(b, &cfg)
	n := 0
	for _, r := range cfg.Route.Rules {
		if r["rule_set"] != nil {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("all users: %v", cfg.Route.Rules)
	}
}
