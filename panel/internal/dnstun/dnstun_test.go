package dnstun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestParseProcAddr(t *testing.T) {
	ip, p, ok := parseProcAddr("3500007F:0035")
	if !ok || ip.String() != "127.0.0.53" || p != 53 {
		t.Fatal(ip, p, ok)
	}
	ip, p, ok = parseProcAddr("00000000000000000000000001000000:0035")
	if !ok || ip.String() != "::1" || p != 53 {
		t.Fatal(ip, p, ok)
	}
}

func TestProbeStub(t *testing.T) {
	d := t.TempDir()
	ProcNet, ProcDir = d, filepath.Join(d, "proc")
	defer func() { ProcNet, ProcDir = "/proc/net", "/proc" }()
	hdr := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	row := func(addr, st string) string {
		return "   1: " + addr + " 00000000:0000 " + st + " 00000000:00000000 00:00000000 00000000   991        0 12345 2\n"
	}
	_ = os.WriteFile(filepath.Join(d, "udp"), []byte(hdr+row("3500007F:0035", "07")+row("3600007F:0035", "07")), 0o644)
	_ = os.WriteFile(filepath.Join(d, "tcp"), []byte(hdr+row("3500007F:0035", "0A")+row("0100007F:1F90", "0A")), 0o644)
	if st := Probe(53, false); st.State != "stub" || len(st.Holders) != 3 {
		t.Fatalf("%+v", st)
	}
	_ = os.WriteFile(filepath.Join(d, "udp6"), []byte(hdr+row("00000000000000000000000000000000:0035", "07")), 0o644)
	if st := Probe(53, false); st.State != "busy" {
		t.Fatalf("%+v", st)
	}
	if st := Probe(53, true); st.State != "veilon" {
		t.Fatalf("%+v", st)
	}
}

func TestRecords(t *testing.T) {
	r := Records("t.example.com", "ns.example.com", "203.0.113.7", "")
	if len(r) != 2 || r[0].Type != "A" || !r[0].ProxyOff || r[1].Type != "NS" || r[1].Value != "ns.example.com" {
		t.Fatalf("%+v", r)
	}
}

// fakeDNS answers like the public resolvers and the parent zone's servers.
func fakeDNS(zone map[string][]string, referral map[string][]string) func(context.Context, string, []byte) ([]byte, error) {
	return func(_ context.Context, server string, q []byte) ([]byte, error) {
		var m dnsmessage.Message
		if err := m.Unpack(q); err != nil {
			return nil, err
		}
		qu := m.Questions[0]
		name := strings.TrimSuffix(qu.Name.String(), ".")
		m.Header.Response = true
		for _, v := range zone[qu.Type.String()+" "+name] {
			h := dnsmessage.ResourceHeader{Name: qu.Name, Type: qu.Type, Class: dnsmessage.ClassINET, TTL: 60}
			switch qu.Type {
			case dnsmessage.TypeA:
				var a [4]byte
				copy(a[:], parseV4(v))
				m.Answers = append(m.Answers, dnsmessage.Resource{Header: h, Body: &dnsmessage.AResource{A: a}})
			case dnsmessage.TypeNS:
				m.Answers = append(m.Answers, dnsmessage.Resource{Header: h, Body: &dnsmessage.NSResource{NS: dnsmessage.MustNewName(v + ".")}})
			}
		}
		if !m.Header.RecursionDesired {
			for _, v := range referral[name] {
				h := dnsmessage.ResourceHeader{Name: qu.Name, Type: dnsmessage.TypeNS, Class: dnsmessage.ClassINET, TTL: 60}
				m.Authorities = append(m.Authorities, dnsmessage.Resource{Header: h, Body: &dnsmessage.NSResource{NS: dnsmessage.MustNewName(v + ".")}})
			}
		}
		return m.Pack()
	}
}

func parseV4(s string) []byte {
	var b []byte
	for _, p := range strings.Split(s, ".") {
		n := 0
		for _, c := range p {
			n = n*10 + int(c-'0')
		}
		b = append(b, byte(n))
	}
	return b
}

func TestCheck(t *testing.T) {
	defer func() { Exchanger = exchange }()
	Exchanger = fakeDNS(map[string][]string{
		"TypeA ns.example.com":     {"203.0.113.7"},
		"TypeNS example.com":       {"a.iana-servers.net"},
		"TypeA a.iana-servers.net": {"192.0.2.1"},
	}, map[string][]string{"t.example.com": {"ns.example.com"}})
	var seen time.Time
	res := Check(context.Background(), CheckInput{Domain: "t.example.com", NSHost: "ns.example.com", IPv4: "203.0.113.7",
		Seen: func(string) time.Time { return seen }, Listening: true})
	got := map[string]CheckItem{}
	for _, r := range res {
		got[r.ID] = r
	}
	if !got["ns_a"].OK || !got["ns"].OK || got["reach"].OK || got["reach"].Note != "no_answer" {
		t.Fatalf("%+v", res)
	}
	seen = time.Now().Add(time.Hour)
	res = Check(context.Background(), CheckInput{Domain: "t.example.com", NSHost: "ns.other.com", IPv4: "198.51.100.1",
		Seen: func(string) time.Time { return seen }, Listening: true})
	for _, r := range res {
		got[r.ID] = r
	}
	if got["ns_a"].OK || got["ns_a"].Note != "missing" || got["ns"].OK || got["ns"].Note != "wrong_value" || !got["reach"].OK {
		t.Fatalf("%+v", res)
	}
	Exchanger = fakeDNS(map[string][]string{"TypeA ns.example.com": {"104.16.1.1"}}, nil)
	res = Check(context.Background(), CheckInput{Domain: "t.example.com", NSHost: "ns.example.com", IPv4: "203.0.113.7"})
	if res[0].Note != "proxied" || res[1].Note != "no_parent" || len(res) != 2 {
		t.Fatalf("%+v", res)
	}
}

func TestDisableStub(t *testing.T) {
	d := t.TempDir()
	DropInDir = filepath.Join(d, "resolved.conf.d")
	ResolvConf = filepath.Join(d, "resolv.conf")
	ResolvedStub = filepath.Join(d, "stub-resolv.conf")
	ResolvedUplnk = filepath.Join(d, "uplink-resolv.conf")
	_ = os.WriteFile(ResolvedStub, []byte("nameserver 127.0.0.53\n"), 0o644)
	_ = os.WriteFile(ResolvedUplnk, []byte("nameserver 10.0.0.2\n"), 0o644)
	_ = os.Symlink(ResolvedStub, ResolvConf)
	var cmds []string
	Command = func(_ context.Context, name string, args ...string) error {
		cmds = append(cmds, name+" "+strings.Join(args, " "))
		return nil
	}
	resolvedActiveFn = func() bool { return true }
	fail := false
	Resolves = func(context.Context) error {
		if fail {
			return errors.New("no")
		}
		return nil
	}
	if err := DisableStub(context.Background()); err != nil {
		t.Fatal(err)
	}
	if l, _ := os.Readlink(ResolvConf); l != ResolvedUplnk {
		t.Fatal("resolv.conf not repointed", l)
	}
	if b, _ := os.ReadFile(filepath.Join(DropInDir, DropInName)); !strings.Contains(string(b), "DNSStubListener=no") {
		t.Fatal("drop-in")
	}
	if err := RestoreStub(context.Background()); err != nil {
		t.Fatal(err)
	}
	if l, _ := os.Readlink(ResolvConf); l != ResolvedStub {
		t.Fatal("not restored", l)
	}
	if _, err := os.Stat(filepath.Join(DropInDir, DropInName)); err == nil {
		t.Fatal("drop-in left")
	}
	// Resolution fails afterwards: everything is put back.
	fail = true
	if err := DisableStub(context.Background()); err == nil {
		t.Fatal("no error")
	}
	if l, _ := os.Readlink(ResolvConf); l != ResolvedStub {
		t.Fatal("not rolled back", l)
	}
	if _, err := os.Stat(filepath.Join(DropInDir, DropInName)); err == nil {
		t.Fatal("drop-in left after rollback")
	}
	// No usable upstream list: refused before resolv.conf changes.
	fail = false
	_ = os.WriteFile(ResolvedUplnk, []byte("nameserver 127.0.0.53\n"), 0o644)
	if err := DisableStub(context.Background()); err == nil {
		t.Fatal("no error without upstreams")
	}
	if l, _ := os.Readlink(ResolvConf); l != ResolvedStub {
		t.Fatal("changed", l)
	}
	if len(cmds) == 0 || cmds[0] != "systemctl restart systemd-resolved" {
		t.Fatal(cmds)
	}
}

// TestRestoreStubWildcardHeld: when names stop resolving with the stub
// back (a DNS router holds port 53 on all addresses), the stub is switched
// off again and an error says why.
func TestRestoreStubWildcardHeld(t *testing.T) {
	d := t.TempDir()
	DropInDir = filepath.Join(d, "resolved.conf.d")
	ResolvConf = filepath.Join(d, "resolv.conf")
	ResolvedStub = filepath.Join(d, "stub-resolv.conf")
	ResolvedUplnk = filepath.Join(d, "uplink-resolv.conf")
	_ = os.WriteFile(ResolvedStub, []byte("nameserver 127.0.0.53\n"), 0o644)
	_ = os.WriteFile(ResolvedUplnk, []byte("nameserver 10.0.0.2\n"), 0o644)
	_ = os.Symlink(ResolvedStub, ResolvConf)
	Command = func(context.Context, string, ...string) error { return nil }
	resolvedActiveFn = func() bool { return true }
	// Resolution works only while resolv.conf points at the upstream list.
	Resolves = func(context.Context) error {
		if l, _ := os.Readlink(ResolvConf); l != ResolvedUplnk {
			return errors.New("stub not answering")
		}
		return nil
	}
	if err := DisableStub(context.Background()); err != nil {
		t.Fatal(err)
	}
	err := RestoreStub(context.Background())
	if err == nil || !strings.Contains(err.Error(), "switched off again") {
		t.Fatal(err)
	}
	if l, _ := os.Readlink(ResolvConf); l != ResolvedUplnk {
		t.Fatal("resolv.conf not back on the upstream list", l)
	}
	if _, err := os.Stat(filepath.Join(DropInDir, DropInName)); err != nil {
		t.Fatal("drop-in not back")
	}
}

func TestCanSwitchStubNotRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	if err := CanSwitchStub(); !errors.Is(err, ErrNeedsRoot) {
		t.Fatal(err)
	}
	st := Probe(65000, false)
	if st.CanSwitch || st.StubCommand != StubOffCommand {
		t.Fatalf("%+v", st)
	}
}
