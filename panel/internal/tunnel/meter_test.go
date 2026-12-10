package tunnel

import (
	"errors"
	"strings"
	"testing"
)

// fakeNft keeps counters like the kernel: "reset counters" prints and
// zeroes them; a script recreates the table.
type fakeNft struct {
	scripts []string
	bytes   map[string]int64
	fail    error
	resets  int
}

func (f *fakeNft) run(stdin, name string, args ...string) (string, error) {
	if f.fail != nil {
		return "Error: Could not process rule: Operation not permitted", f.fail
	}
	if name != "nft" {
		return "", errors.New("not nft")
	}
	if len(args) > 0 && args[0] == "-f" {
		f.scripts = append(f.scripts, stdin)
		f.bytes = map[string]int64{}
		for _, l := range strings.Split(stdin, "\n") {
			l = strings.TrimSpace(l)
			if strings.HasPrefix(l, "counter t") {
				f.bytes[strings.Fields(l)[1]] = 0
			}
		}
		return "", nil
	}
	if strings.Join(args, " ") != "reset counters table inet veilon_tunnels" {
		return "", errors.New("unexpected " + strings.Join(args, " "))
	}
	f.resets++
	if f.bytes == nil {
		return "Error: No such file or directory", errors.New("exit 1")
	}
	var b strings.Builder
	b.WriteString("table inet veilon_tunnels {\n")
	for k, v := range f.bytes {
		b.WriteString("\tcounter " + k + " {\n\t\tpackets 3 bytes " + itoa(v) + "\n\t}\n")
		f.bytes[k] = 0
	}
	b.WriteString("}\n")
	return b.String(), nil
}

func itoa(v int64) string {
	s := ""
	if v == 0 {
		return "0"
	}
	for v > 0 {
		s = string(rune('0'+v%10)) + s
		v /= 10
	}
	return s
}

func TestMeterScriptAndParse(t *testing.T) {
	sides := []Side{
		{ID: 7, Role: RoleEntry, Forwards: []Forward{{Listen: 443, Proto: "tcp"}, {Listen: 443, Proto: "udp"}, {Listen: 80, Proto: "tcp"}}},
		{ID: 9, Role: RoleExit, Forwards: []Forward{{Listen: 8443, Proto: "tcp"}}}, // exit: not counted
	}
	keys := MeterKeys(sides)
	if len(keys) != 3 || keys[0].Listen != 80 || keys[1].Proto != "tcp" || keys[2].Proto != "udp" {
		t.Fatalf("keys %+v", keys)
	}
	sc := MeterScript(keys)
	for _, want := range []string{
		"add table inet veilon_tunnels\ndelete table inet veilon_tunnels\n",
		"counter t7_443_udp_up { }",
		"type filter hook input priority 10; policy accept;",
		"tcp dport 443 counter name \"t7_443_tcp_up\"",
		"udp sport 443 counter name \"t7_443_udp_dn\"",
		"type filter hook output priority 10; policy accept;",
	} {
		if !strings.Contains(sc, want) {
			t.Fatalf("script lacks %q:\n%s", want, sc)
		}
	}
	if strings.Contains(sc, "8443") {
		t.Fatal("exit forward counted")
	}
	if s := MeterScript(nil); strings.Contains(s, "chain") {
		t.Fatalf("empty: %s", s)
	}
	out := `table inet veilon_tunnels {
	counter t7_443_tcp_up {
		packets 10 bytes 1500
	}
	counter t7_443_tcp_dn {
		packets 20 bytes 3000000
	}
	counter t12_80_udp_up {
		packets 1 bytes 60
	}
}`
	got := ParseCounters(out)
	if v := got[MeterKey{7, 443, "tcp"}]; v != [2]int64{1500, 3000000} {
		t.Fatalf("7: %v", v)
	}
	if v := got[MeterKey{12, 80, "udp"}]; v != [2]int64{60, 0} {
		t.Fatalf("12: %v", v)
	}
}

func TestMeterKeepsBytesAcrossChanges(t *testing.T) {
	f := &fakeNft{}
	m := &Meter{Run: f.run}
	k1 := []MeterKey{{1, 443, "tcp"}}
	m.Sync(k1)
	if m.Err() != "" || len(f.scripts) != 1 {
		t.Fatalf("sync: %q %d", m.Err(), len(f.scripts))
	}
	f.bytes["t1_443_tcp_up"], f.bytes["t1_443_tcp_dn"] = 100, 5000
	got := m.Take()
	if len(got) != 1 || got[0].Up != 100 || got[0].Down != 5000 {
		t.Fatalf("take %+v", got)
	}
	if got := m.Take(); len(got) != 0 {
		t.Fatalf("second take %+v", got)
	}
	// unchanged keys: no rebuild
	m.Sync(k1)
	if len(f.scripts) != 1 {
		t.Fatal("rebuilt without a change")
	}
	// a change reads the counters before the table is made again
	f.bytes["t1_443_tcp_dn"] = 700
	m.Sync([]MeterKey{{1, 443, "tcp"}, {2, 53, "udp"}})
	if len(f.scripts) != 2 {
		t.Fatal("not rebuilt")
	}
	f.bytes["t2_53_udp_up"] = 9
	got = m.Take()
	if len(got) != 2 || got[0].Down != 700 || got[1].Up != 9 {
		t.Fatalf("after change %+v", got)
	}
	// all gone: the table is removed
	m.Sync(nil)
	if s := f.scripts[len(f.scripts)-1]; strings.Contains(s, "chain") {
		t.Fatalf("not removed: %s", s)
	}
}

func TestMeterRestartTakesLeftoverAndReportsErrors(t *testing.T) {
	f := &fakeNft{bytes: map[string]int64{"t3_80_tcp_dn": 42}} // left by the previous run
	m := &Meter{Run: f.run}
	m.Sync([]MeterKey{{3, 80, "tcp"}})
	if got := m.Take(); len(got) != 1 || got[0].Down != 42 {
		t.Fatalf("leftover %+v", got)
	}
	bad := &Meter{Run: (&fakeNft{fail: errors.New("exit 1")}).run}
	bad.Sync([]MeterKey{{3, 80, "tcp"}})
	if !strings.Contains(bad.Err(), "Operation not permitted") {
		t.Fatalf("err %q", bad.Err())
	}
	if got := bad.Take(); got != nil {
		t.Fatalf("take on a broken meter %+v", got)
	}
}

func TestMergeTraffic(t *testing.T) {
	a := []Traffic{{ID: 1, Listen: 443, Proto: "tcp", Up: 1, Down: 2}}
	a = MergeTraffic(a, []Traffic{{ID: 1, Listen: 443, Proto: "tcp", Up: 10, Down: 20}, {ID: 2, Listen: 53, Proto: "udp", Up: 5}})
	if len(a) != 2 || a[0].Up != 11 || a[0].Down != 22 || a[1].Up != 5 {
		t.Fatalf("%+v", a)
	}
}
