package sub

import (
	"strings"
	"testing"

	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/inbounds"
)

// WireGuard and AmneziaWG configs of a user with the adult content filter
// get the family DNS (they have no server-side domain routing); others
// keep the inbound's DNS.
func TestAdultFamilyDNS(t *testing.T) {
	ibs, ex := extraFixtures(t)
	conf := func(ex Extras, proto string) string {
		for _, p := range BuildProxiesX(user(), ibs, db.Settings{ServerAddress: "srv.example.com"}, "h", ex) {
			if p.Protocol == proto {
				_, body, _ := ConfFile(&p)
				return body
			}
		}
		t.Fatalf("no %s", proto)
		return ""
	}
	for _, proto := range []string{inbounds.WireGuard, inbounds.AmneziaWG} {
		plain := conf(ex, proto)
		if strings.Contains(plain, "1.1.1.3") {
			t.Fatalf("%s: family DNS without the filter:\n%s", proto, plain)
		}
		ex.Adult = true
		body := conf(ex, proto)
		ex.Adult = false
		if !strings.Contains(body, "DNS = 1.1.1.3, 1.0.0.3") {
			t.Fatalf("%s: no family DNS:\n%s", proto, body)
		}
	}
	// The inbound's own DNS list is not changed in place.
	for _, ib := range ibs {
		for _, d := range ib.Settings.DNS {
			if d == "1.1.1.3" {
				t.Fatal("inbound DNS modified")
			}
		}
	}
}
