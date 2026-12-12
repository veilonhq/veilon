package nodes

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/veilonhq/veilon/panel/internal/db"
)

// A sync running while the node is being deleted pushes nothing after the
// mark (it used to push the full config back after the reset, so the
// deleted node kept serving) and leaves no state behind; a refused delete
// lifts the mark again.
func TestSyncDuringDeleteDoesNotUndoReset(t *testing.T) {
	r := newRig(t)
	n := r.addNode(t, "n1", 1, 2)
	_, core := startAgent(t, r, n)
	ctx := context.Background()
	r.m.SyncNode(ctx, reload(t, r.gdb, n.ID))
	if core.applies() != 1 {
		t.Fatalf("first sync applies=%d", core.applies())
	}
	// the inbounds change, then the delete starts while a sync runs
	r.gdb.Exec("DELETE FROM node_inbounds WHERE node_id = ? AND inbound_id = 2", n.ID)
	r.m.BeginDelete(n.ID)
	r.m.SyncNode(ctx, reload(t, r.gdb, n.ID))
	if core.applies() != 1 {
		t.Fatalf("sync pushed to a node being deleted: applies=%d", core.applies())
	}
	if err := r.m.Reset(ctx, reload(t, r.gdb, n.ID)); err != nil {
		t.Fatal(err)
	}
	if core.applies() != 2 {
		t.Fatalf("reset not pushed: applies=%d", core.applies())
	}
	if want, _, _ := fakeBuild(nil, "", nil, DefaultAPIPort); string(core.last()) != string(want) {
		t.Fatalf("reset pushed %s", core.last())
	}
	// a late sync stores no state for it either
	r.m.Forget(n.ID)
	r.m.SyncNode(ctx, reload(t, r.gdb, n.ID))
	r.m.mu.Lock()
	_, has := r.m.states[n.ID]
	r.m.mu.Unlock()
	if has || core.applies() != 2 {
		t.Fatalf("late sync: state=%v applies=%d", has, core.applies())
	}
	// a delete that did not happen: syncs work again
	r.m.EndDelete(n.ID)
	r.m.SyncNode(ctx, reload(t, r.gdb, n.ID))
	if core.applies() != 3 {
		t.Fatalf("sync after EndDelete applies=%d", core.applies())
	}
}

// Deleting a node through the service: the node and its assignments are
// gone and a second delete answers not found (the web and the bot treat
// that as already deleted).
func TestServiceDeleteTwice(t *testing.T) {
	r := newRig(t)
	n := r.addNode(t, "n1", 1)
	_, core := startAgent(t, r, n)
	r.m.SyncNode(context.Background(), reload(t, r.gdb, n.ID))
	if err := r.svc.Delete(n.ID); err != nil {
		t.Fatal(err)
	}
	// the node is gone at once; its agent is reset in the background
	var left int64
	r.gdb.Model(&db.Node{}).Where("id = ?", n.ID).Count(&left)
	if left != 0 {
		t.Fatal("node still stored")
	}
	r.svc.WaitResets()
	if want, _, _ := fakeBuild(nil, "", nil, DefaultAPIPort); string(core.last()) != string(want) {
		t.Fatalf("last push %s", core.last())
	}
	if err := r.svc.Delete(n.ID); err != ErrNotFound {
		t.Fatalf("second delete: %v", err)
	}
}

// Deleting a node does not wait for its agent: an agent that accepts the
// connection but never answers used to hold the delete for its timeout.
func TestDeleteDoesNotWaitForAgent(t *testing.T) {
	r := newRig(t)
	ln := hangListener(t)
	n := r.addNode(t, "hang", 1)
	r.gdb.Model(&db.Node{}).Where("id = ?", n.ID).Update("api_port", ln)
	t0 := time.Now()
	if err := r.svc.Delete(n.ID); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(t0); d > time.Second {
		t.Fatalf("delete took %v", d)
	}
}

// hangListener accepts connections and never answers; it returns its port.
func hangListener(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		mu.Lock()
		for _, c := range conns {
			c.Close()
		}
		mu.Unlock()
	})
	return ln.Addr().(*net.TCPAddr).Port
}

// last returns the config applied last (nil when none).
func (f *fakeCore) last() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.applied) == 0 {
		return nil
	}
	return f.applied[len(f.applied)-1]
}
