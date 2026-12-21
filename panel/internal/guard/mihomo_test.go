package guard

import "testing"

func TestParseMihomoLine(t *testing.T) {
	for _, c := range []struct {
		line string
		id   int64
		ip   string
		port int
		ok   bool
	}{
		{`time="2026-12-21T09:00:00Z" level=info msg="[TCP] 10.77.0.2:53192 --> example.com:443 match InUser(7.alice) using u-7"`, 7, "10.77.0.2", 53192, true},
		{`time="2026-12-21T09:00:00Z" level=info msg="[UDP] [fd77::2]:41666 --> 1.1.1.1:53 match InUser(12.bob) using u-12"`, 12, "fd77::2", 41666, true},
		{`time="2026-12-21T09:00:00Z" level=info msg="[TCP] ::ffff:10.77.0.9:4000 --> example.com:443 match InUser(7.alice) using u-7"`, 0, "", 0, false},
		// Rejected (blocked IP or unknown user): no route to a user proxy.
		{`level=info msg="[TCP] 10.77.0.2:53192 --> example.com:443 match AND((InUser(7.alice),SrcIPCIDR(10.77.0.2/32))) using REJECT"`, 0, "", 0, false},
		{`level=info msg="[TCP] 127.0.0.1:5000 --> example.com:443 match InUser(7.alice) using u-7"`, 0, "", 0, false},
		{`level=info msg="Mieru listener started at: [::]:2096"`, 0, "", 0, false},
		{`level=info msg="[TCP] 10.77.0.2:1 --> x:1 match InUser(a) using u-x"`, 0, "", 0, false},
		{`level=info msg="[TCP] 10.77.0.2:1 match InUser(a) using u-3"`, 0, "", 0, false},
	} {
		id, ip, port, ok := ParseMihomoLine(c.line)
		if c.ok != ok || (ok && (id != c.id || ip != c.ip || port != c.port)) {
			t.Errorf("%s: got %d %q %d %v", c.line, id, ip, port, ok)
		}
	}
}
