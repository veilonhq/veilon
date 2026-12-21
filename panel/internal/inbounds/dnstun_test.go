package inbounds

import (
	"errors"
	"strings"
	"testing"

	"github.com/veilonhq/veilon/panel/internal/testutil"
)

func TestDNSTunnelNormalize(t *testing.T) {
	for _, p := range []string{DNSTT, NoizDNS, Slipstream, VayDNS} {
		v := View{Remark: "d", Protocol: p, Settings: Settings{Domain: " T.Example.COM. "}}
		if err := Normalize(&v); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		s := v.Settings
		if v.Port != 53 || v.Network != "udp" || v.Security != "none" || s.Domain != "t.example.com" || s.NSHost != "ns.example.com" {
			t.Fatalf("%s: %+v %+v", p, v, s)
		}
		if strings.Join(s.Resolvers, ",") != "8.8.8.8:53,1.1.1.1:53" {
			t.Fatalf("%s resolvers %v", p, s.Resolvers)
		}
		if DNSTunnelKeys(p) {
			if len(s.PrivateKey) != 64 || len(s.PublicKey) != 64 || s.MTU != 1232 {
				t.Fatalf("%s keys %+v", p, s)
			}
			pub, _ := NoisePublicKey(s.PrivateKey)
			if pub != s.PublicKey {
				t.Fatal("public key does not match")
			}
		} else if s.PrivateKey != "" || s.PublicKey != "" {
			t.Fatalf("%s should have no keys", p)
		}
		if (p == VayDNS) != (s.RecordType == "txt") {
			t.Fatalf("%s record type %q", p, s.RecordType)
		}
		tcp, udp := Transports(&v)
		if !tcp || !udp || !Bridged(p) || NodeCapable(p) || !IsDNSTunnel(p) {
			t.Fatalf("%s: transports/bridge/node", p)
		}
	}
	bad := []Settings{
		{},
		{Domain: "example.com"},
		{Domain: "t.example.com", NSHost: "ns.t.example.com"},
		{Domain: "t.example.com", NSHost: "bad_host"},
		{Domain: "t.example.com", PrivateKey: "abcd"},
		{Domain: "t.example.com", MTU: 100},
		{Domain: "t.example.com", Resolvers: []string{"dns.google"}},
		{Domain: "t.example.com", Resolvers: []string{"[2620:fe::fe]:53"}},
		{Domain: strings.Repeat("a", 60) + "." + strings.Repeat("b", 50) + ".com"},
	}
	for i, s := range bad {
		v := View{Remark: "d", Protocol: DNSTT, Settings: s}
		if err := Normalize(&v); err == nil {
			t.Errorf("bad %d accepted: %+v", i, s)
		}
	}
	v := View{Remark: "d", Protocol: VayDNS, Settings: Settings{Domain: "v.example.com", RecordType: "srv", Resolvers: []string{"9.9.9.9", "1.0.0.1:5353"}}}
	if err := Normalize(&v); err != nil || v.Settings.RecordType != "srv" || strings.Join(v.Settings.Resolvers, ",") != "9.9.9.9:53,1.0.0.1:5353" {
		t.Fatalf("%v %+v", err, v.Settings)
	}
	v = View{Remark: "d", Protocol: VayDNS, Settings: Settings{Domain: "v.example.com", RecordType: "hinfo"}}
	if err := Normalize(&v); err == nil {
		t.Fatal("bad record type accepted")
	}
	if SuggestNSHost("t.a.example.com") != "ns.a.example.com" || SuggestNSHost("example.com") != "" {
		t.Fatal("suggest")
	}
}

func TestDNSTunnelPortsAndDomains(t *testing.T) {
	s := &Service{DB: testutil.DB(t)}
	freeCalls := 0
	s.DNSPortFree = func(port int) error {
		freeCalls++
		if port == 5454 {
			return errors.New("held")
		}
		return nil
	}
	a, err := s.Create(&View{Remark: "a", Protocol: DNSTT, Enabled: true, Settings: Settings{Domain: "t.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	if freeCalls != 1 {
		t.Fatalf("port probe calls %d", freeCalls)
	}
	// Another DNS tunnel shares port 53 (no new probe).
	if _, err := s.Create(&View{Remark: "b", Protocol: Slipstream, Enabled: true, Settings: Settings{Domain: "s.example.com"}}); err != nil {
		t.Fatal(err)
	}
	if freeCalls != 1 {
		t.Fatalf("port probe calls %d", freeCalls)
	}
	var ce *ConflictError
	for _, d := range []string{"t.example.com", "x.t.example.com", "example.com.t.example.com"} {
		_, err := s.Create(&View{Remark: "c" + d, Protocol: VayDNS, Settings: Settings{Domain: d}})
		if !errors.As(err, &ce) || ce.Field != "domain" {
			t.Errorf("%s: %v", d, err)
		}
	}
	// A parent of an existing domain overlaps too.
	if _, err := s.Create(&View{Remark: "p", Protocol: NoizDNS, Settings: Settings{Domain: "a.t.example.com"}}); err == nil {
		t.Error("child domain accepted")
	}
	// Other protocols cannot take the DNS port.
	if _, err := s.Create(&View{Remark: "v", Protocol: VLESS, Port: 53}); !errors.As(err, &ce) {
		t.Errorf("vless on 53: %v", err)
	}
	if _, err := s.Create(&View{Remark: "busy", Protocol: DNSTT, Port: 5454, Settings: Settings{Domain: "b.example.org"}}); err == nil {
		t.Error("busy port accepted")
	}
	// Editing keeps the domain check off itself.
	a.Settings.MTU = 1000
	if _, err := s.Update(a); err != nil {
		t.Fatal(err)
	}
}

func TestSuggestDNSDomain(t *testing.T) {
	cases := []struct {
		parent, ns, want string
		taken            []string
	}{
		{"example.com", "ns.example.com", "t.example.com", nil},
		{"example.com", "ns.example.com", "n.example.com", []string{"t.example.com"}},
		{"example.com", "ns.example.com", "s.example.com", []string{"t.example.com", "n.example.com"}},
		{"example.com", "ns.example.com", "v.example.com", []string{"t.example.com", "n.example.com", "s.example.com"}},
		// A taken domain inside the candidate blocks it too.
		{"example.com", "ns.example.com", "n.example.com", []string{"x.t.example.com"}},
		// The NS host's own name is never suggested.
		{"example.com", "t.example.com", "n.example.com", nil},
		{"", "", "", nil},
	}
	for _, c := range cases {
		if got := SuggestDNSDomain(c.parent, c.taken, c.ns); got != c.want {
			t.Errorf("SuggestDNSDomain(%q, %v, %q) = %q, want %q", c.parent, c.taken, c.ns, got, c.want)
		}
	}
}
