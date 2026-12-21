package guard

import (
	"net"
	"strconv"
	"strings"
)

// mihomo (Mieru, ShadowQUIC) serves its users through Xray's loopback
// bridge too. Its own log at level "info" writes one line per connection
// with the client address and the per-user route it took:
//
//	time="..." level=info msg="[TCP] 10.77.0.2:53192 --> example.com:443 match InUser(7.alice) using u-7"
//	time="..." level=info msg="[UDP] [fd77::2]:41666 --> 1.1.1.1:53 match InUser(7.alice) using u-7"
//
// The "u-<id>" proxy names the user (the route Veilon renders for each
// user); connections of a blocked IP match a REJECT rule and are skipped.

// ParseMihomoLine returns the user id, client IP and port of a mihomo
// connection log line.
func ParseMihomoLine(line string) (id int64, ip string, port int, ok bool) {
	i := strings.Index(line, "[TCP] ")
	if i < 0 {
		i = strings.Index(line, "[UDP] ")
	}
	if i < 0 {
		return 0, "", 0, false
	}
	rest := line[i+6:]
	j := strings.Index(rest, " using u-")
	if j < 0 || !strings.Contains(rest[:j], " --> ") {
		return 0, "", 0, false
	}
	tail := rest[j+len(" using u-"):]
	k := 0
	for k < len(tail) && tail[k] >= '0' && tail[k] <= '9' {
		k++
	}
	n, err := strconv.ParseInt(tail[:k], 10, 64)
	if err != nil || n <= 0 {
		return 0, "", 0, false
	}
	src := strings.Fields(rest)
	if len(src) == 0 {
		return 0, "", 0, false
	}
	host, ps, err := net.SplitHostPort(src[0])
	if err != nil {
		return 0, "", 0, false
	}
	ip = clientIP(src[0])
	if ip == "" {
		_ = host
		return 0, "", 0, false
	}
	port, _ = strconv.Atoi(ps)
	return n, ip, port, true
}

// ObserveMihomoLine feeds a mihomo log line to the guard.
func (g *Guard) ObserveMihomoLine(line string) {
	if id, ip, port, ok := ParseMihomoLine(line); ok {
		g.ObserveUser(id, ip, port)
	}
}

// ObserveUser records a connection of user id from ip (port 0 = unknown:
// the IP log and IP limit see it, speed limits cannot mark it).
func (g *Guard) ObserveUser(id int64, ip string, port int) {
	if id <= 0 || ip == "" || g.Protected(ip) {
		return
	}
	g.Tracker.Observe(id, ip, g.now())
	g.observeConn(id, ip, port)
}
