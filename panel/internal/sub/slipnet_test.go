package sub

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/veilonhq/veilon/panel/internal/inbounds"
)

func TestSlipNetLink(t *testing.T) {
	p := &Proxy{Name: "DNS | one", Protocol: inbounds.VayDNS, Domain: "v.example.com", PublicKey: "ab", Username: "1.alice", Password: "pw",
		Resolvers: []string{"9.9.9.9:53", "1.0.0.1:5353"}, RecordType: "srv"}
	l := URI(p)
	if !strings.HasPrefix(l, "slipnet://") {
		t.Fatal(l)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(l, "slipnet://"))
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Split(string(raw), "|")
	if len(f) != 60 || f[0] != "22" || f[1] != "vaydns" || f[2] != "DNS   one" || f[3] != "v.example.com" ||
		f[4] != "9.9.9.9:53:0,1.0.0.1:5353:0" || f[11] != "ab" || f[12] != "1.alice" || f[13] != "pw" ||
		f[22] != "udp" || f[42] != "srv" || f[45] != "10" || f[46] != "2" || f[49] != "2" {
		t.Fatalf("%d %q", len(f), f)
	}
	for proto, typ := range map[string]string{inbounds.DNSTT: "dnstt", inbounds.NoizDNS: "sayedns", inbounds.Slipstream: "ss"} {
		p.Protocol = proto
		raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(URI(p), "slipnet://"))
		if f := strings.Split(string(raw), "|"); f[1] != typ || f[42] != "txt" {
			t.Errorf("%s: %q", proto, f[:2])
		}
	}
	p.Protocol = inbounds.DNSTT
	if ClashSupported(p) || SingboxSupported(p) || XraySupported(p) {
		t.Fatal("DNS tunnels have no Clash, sing-box or Xray client")
	}
}
