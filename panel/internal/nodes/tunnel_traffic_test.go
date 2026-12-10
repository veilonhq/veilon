package nodes

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/tunnel"
)

// kernel stand-in: one counter value per name, zeroed by reset.
type nftCounters struct {
	mu sync.Mutex
	b  map[string]int64
}

func (f *nftCounters) run(stdin, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(args) > 0 && args[0] == "-f" {
		return "", nil
	}
	var sb strings.Builder
	for k, v := range f.b {
		fmt.Fprintf(&sb, "counter %s {\n packets 1 bytes %d\n}\n", k, v)
		f.b[k] = 0
	}
	return sb.String(), nil
}

// A node's tunnel entry counts its forwards; the bytes travel with the
// stats batch and are stored once for the tunnel (not for a tunnel the
// node is not the entry of).
func TestNodeTunnelTrafficStored(t *testing.T) {
	r := newRig(t)
	n := r.addNode(t, "ir", 1)
	now := time.Now().UTC()
	mine := db.Tunnel{Name: "a", Protocol: tunnel.Rathole, EntryNodeID: n.ID, ExitNodeID: 0, Forwards: "[]", Options: "{}", Enabled: true, CreatedAt: now, UpdatedAt: now}
	other := db.Tunnel{Name: "b", Protocol: tunnel.Rathole, EntryNodeID: 0, ExitNodeID: n.ID, Forwards: "[]", Options: "{}", Enabled: true, CreatedAt: now, UpdatedAt: now}
	r.gdb.Create(&mine)
	r.gdb.Create(&other)
	k := &nftCounters{b: map[string]int64{}}
	r.agentHook = func(a *Agent) {
		a.Tunnels = &tunnel.Runner{Dir: t.TempDir(), Meter: &tunnel.Meter{Run: k.run}}
	}
	a, _ := startAgent(t, r, n)
	a.Tunnels.Meter.Sync([]tunnel.MeterKey{{ID: mine.ID, Listen: 443, Proto: "tcp"}, {ID: other.ID, Listen: 80, Proto: "tcp"}})
	k.mu.Lock()
	k.b[fmt.Sprintf("t%d_443_tcp_up", mine.ID)] = 1234
	k.b[fmt.Sprintf("t%d_443_tcp_dn", mine.ID)] = 3_000_000
	k.b[fmt.Sprintf("t%d_80_tcp_dn", other.ID)] = 99
	k.mu.Unlock()
	ctx := context.Background()
	a.collect(ctx) // the Xray core is not running: tunnels are still read
	for i := 0; i < 3; i++ {
		r.m.SyncNode(ctx, reload(t, r.gdb, n.ID))
	}
	var tot []db.TunnelTotal
	r.gdb.Order("tunnel_id").Find(&tot)
	if len(tot) != 1 || tot[0].TunnelID != mine.ID || tot[0].Up != 1234 || tot[0].Down != 3_000_000 {
		t.Fatalf("totals %+v", tot)
	}
}
