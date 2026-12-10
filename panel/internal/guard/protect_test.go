package guard

import (
	"testing"
	"time"
)

// The tunnel's and the servers' own addresses are never counted for an IP
// limit or banned; loopback never is.
func TestProtectedNeverBanned(t *testing.T) {
	g := New(nil, "")
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	g.Now = func() time.Time { return now }
	g.Limit(7, 1, 0, 0)
	g.SetProtected([]string{"198.51.100.1", "2001:db8::1"})
	for _, ip := range []string{"127.0.0.1", "::1", "198.51.100.1", "2001:db8::1", "203.0.113.5", "203.0.113.6"} {
		g.ObserveEmail("7.alice", ip)
	}
	g.ObserveRemote([]SeenIP{{UserID: 7, IP: "127.0.0.1", First: now, Last: now}, {UserID: 7, IP: "198.51.100.1", First: now, Last: now}}, 0)
	live := g.Tracker.Live(7, now)
	if len(live) != 2 {
		t.Fatalf("live %v (server addresses counted)", live)
	}
	bans, _ := g.Plan()
	for _, b := range bans {
		if g.Protected(b) {
			t.Fatalf("protected %s planned for a ban", b)
		}
	}
	if len(bans) != 1 {
		t.Fatalf("bans %v", bans)
	}
	// applyBans skips them even when asked directly
	var scripts []string
	g.Run = func(stdin, name string, args ...string) (string, error) {
		scripts = append(scripts, stdin)
		return "", nil
	}
	g.LookPath = func(string) (string, error) { return "/usr/sbin/nft", nil }
	g.applyBans([]string{"127.0.0.1", "198.51.100.1"})
	for _, s := range scripts {
		if contains(s, "198.51.100.1") || contains(s, "127.0.0.1") {
			t.Fatalf("protected address banned: %s", s)
		}
	}
	f := &NodeFirewall{Run: g.Run, LookPath: g.LookPath}
	scripts = nil
	_ = f.Apply([]Ban{{IP: "127.0.0.1", TTL: 100}, {IP: "203.0.113.9", TTL: 100}})
	for _, s := range scripts {
		if contains(s, "127.0.0.1") {
			t.Fatalf("node banned loopback: %s", s)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
