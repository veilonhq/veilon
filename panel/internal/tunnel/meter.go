package tunnel

import (
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Traffic counter per tunnel forward.
//
// The entry server counts every forward's bytes in the kernel with
// nftables named counters (table inet veilon_tunnels): packets to the
// forward's port in the input hook are upload, packets from it in the
// output hook are download. This sits below every tool, so it works the
// same for each protocol and for Veilon's own relays, and the data path is
// untouched (the clients' real IP and the tools' own PROXY headers are not
// affected). The counts are IP packet bytes (headers included), like the
// interface counters. Each read is a "reset counters", which returns the
// bytes since the previous read and zeroes them in one step.

// MeterTable is the nftables table of the tunnel counters.
const MeterTable = "veilon_tunnels"

// Traffic is what one forward carried since the previous read.
type Traffic struct {
	ID     int64  `json:"id"`
	Listen int    `json:"listen"`
	Proto  string `json:"proto"`
	Up     int64  `json:"up"`
	Down   int64  `json:"down"`
}

// MeterKey names one counted forward.
type MeterKey struct {
	ID     int64
	Listen int
	Proto  string
}

func (k MeterKey) name(dir string) string {
	return fmt.Sprintf("t%d_%d_%s_%s", k.ID, k.Listen, k.Proto, dir)
}

// MeterRun runs nft with a script on stdin (or arguments) and returns its
// output; the same shape as guard.Runner.
type MeterRun func(stdin string, name string, args ...string) (string, error)

// Meter keeps the counters of this server's entry forwards.
type Meter struct {
	// Run runs nft (nil = exec).
	Run MeterRun

	mu      sync.Mutex
	keys    []MeterKey
	sig     string
	pending map[MeterKey][2]int64
	err     string
	started bool
}

func execRun(stdin string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (m *Meter) run(stdin string, args ...string) (string, error) {
	r := m.Run
	if r == nil {
		r = execRun
	}
	return r(stdin, "nft", args...)
}

// MeterKeys lists the forwards a server counts: every forward of its
// entry sides (the health probe is not counted).
func MeterKeys(sides []Side) []MeterKey {
	seen := map[MeterKey]bool{}
	var out []MeterKey
	for _, s := range sides {
		if s.Role != RoleEntry {
			continue
		}
		for _, f := range s.Forwards {
			k := MeterKey{ID: s.ID, Listen: f.Listen, Proto: f.Proto}
			if f.Proto != "tcp" && f.Proto != "udp" || seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, k)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		if a.Listen != b.Listen {
			return a.Listen < b.Listen
		}
		return a.Proto < b.Proto
	})
	return out
}

// MeterScript returns the nft script that (re)creates the counter table
// for keys (none: the table is only removed).
func MeterScript(keys []MeterKey) string {
	var b strings.Builder
	fmt.Fprintf(&b, "add table inet %s\ndelete table inet %s\n", MeterTable, MeterTable)
	if len(keys) == 0 {
		return b.String()
	}
	fmt.Fprintf(&b, "table inet %s {\n", MeterTable)
	for _, k := range keys {
		fmt.Fprintf(&b, "\tcounter %s { }\n\tcounter %s { }\n", k.name("up"), k.name("dn"))
	}
	// Priority 10: after the IP guard (-5) and the usual filter (0), so
	// dropped packets are not counted.
	b.WriteString("\tchain input {\n\t\ttype filter hook input priority 10; policy accept;\n")
	for _, k := range keys {
		fmt.Fprintf(&b, "\t\t%s dport %d counter name %q\n", k.Proto, k.Listen, k.name("up"))
	}
	b.WriteString("\t}\n\tchain output {\n\t\ttype filter hook output priority 10; policy accept;\n")
	for _, k := range keys {
		fmt.Fprintf(&b, "\t\t%s sport %d counter name %q\n", k.Proto, k.Listen, k.name("dn"))
	}
	b.WriteString("\t}\n}\n")
	return b.String()
}

var counterRe = regexp.MustCompile(`counter\s+(t(\d+)_(\d+)_(tcp|udp)_(up|dn))\s*\{\s*packets\s+\d+\s+bytes\s+(\d+)`)

// ParseCounters reads "nft reset counters" (or list) output: bytes per
// key, [up, down].
func ParseCounters(out string) map[MeterKey][2]int64 {
	res := map[MeterKey][2]int64{}
	for _, m := range counterRe.FindAllStringSubmatch(out, -1) {
		id, _ := strconv.ParseInt(m[2], 10, 64)
		port, _ := strconv.Atoi(m[3])
		n, _ := strconv.ParseInt(m[6], 10, 64)
		k := MeterKey{ID: id, Listen: port, Proto: m[4]}
		v := res[k]
		if m[5] == "up" {
			v[0] += n
		} else {
			v[1] += n
		}
		res[k] = v
	}
	return res
}

// Sync makes the counters match keys; the bytes counted so far are kept.
func (m *Meter) Sync(keys []MeterKey) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sig := fmt.Sprint(keys)
	if sig == m.sig && m.err == "" {
		return
	}
	if !m.started {
		// A table left by the previous run (a restart): its bytes are
		// taken, not lost.
		m.started = true
		m.readLocked(false)
	} else if len(m.keys) > 0 {
		m.readLocked(true)
	}
	out, err := m.run(MeterScript(keys), "-f", "-")
	if err != nil {
		m.err = shortMeterErr(err, out)
		m.keys, m.sig = nil, ""
		return
	}
	m.err = ""
	m.keys, m.sig = keys, sig
}

// readLocked moves the kernel's counts into pending (report: a failure is
// the meter's error).
func (m *Meter) readLocked(report bool) {
	out, err := m.run("", "reset", "counters", "table", "inet", MeterTable)
	if err != nil {
		if report {
			m.err = shortMeterErr(err, out)
		}
		return
	}
	if m.pending == nil {
		m.pending = map[MeterKey][2]int64{}
	}
	for k, v := range ParseCounters(out) {
		if v[0] == 0 && v[1] == 0 {
			continue
		}
		p := m.pending[k]
		m.pending[k] = [2]int64{p[0] + v[0], p[1] + v[1]}
	}
}

// Take returns the bytes counted since the previous Take.
func (m *Meter) Take() []Traffic {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.keys) > 0 {
		m.readLocked(true)
	}
	if len(m.pending) == 0 {
		return nil
	}
	out := make([]Traffic, 0, len(m.pending))
	for k, v := range m.pending {
		out = append(out, Traffic{ID: k.ID, Listen: k.Listen, Proto: k.Proto, Up: v[0], Down: v[1]})
	}
	m.pending = nil
	sort.Slice(out, func(i, j int) bool {
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		if out[i].Listen != out[j].Listen {
			return out[i].Listen < out[j].Listen
		}
		return out[i].Proto < out[j].Proto
	})
	return out
}

// Err is why the counters do not work here ("" = they do).
func (m *Meter) Err() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.err
}

// Close removes the counter table (the bytes not taken yet are lost).
func (m *Meter) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.keys) > 0 {
		_, _ = m.run(MeterScript(nil), "-f", "-")
	}
	m.keys, m.sig = nil, ""
}

func shortMeterErr(err error, out string) string {
	s := strings.TrimSpace(out)
	if s == "" {
		s = err.Error()
	}
	if strings.Contains(s, "executable file not found") {
		s = "nft is not installed"
	}
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return "traffic counter: " + s
}

// MergeTraffic adds b into a (same forward = summed).
func MergeTraffic(a, b []Traffic) []Traffic {
	if len(b) == 0 {
		return a
	}
	idx := map[MeterKey]int{}
	for i, t := range a {
		idx[MeterKey{t.ID, t.Listen, t.Proto}] = i
	}
	for _, t := range b {
		k := MeterKey{t.ID, t.Listen, t.Proto}
		if i, ok := idx[k]; ok {
			a[i].Up += t.Up
			a[i].Down += t.Down
			continue
		}
		idx[k] = len(a)
		a = append(a, t)
	}
	return a
}
