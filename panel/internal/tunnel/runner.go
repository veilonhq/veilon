package tunnel

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Runner runs this server's sides of its tunnels.
type Runner struct {
	// Dir holds one directory per tunnel (t<id>) and the tools (bin).
	Dir string
	// Bins downloads the tools (nil = Bins under Dir/bin).
	Bins *Bins
	// Xray returns the Xray-core binary used for Xray reverse tunnels.
	Xray func() string
	// ProbeEvery is the health probe interval (default 10s).
	ProbeEvery time.Duration
	// Meter counts the entry forwards' traffic (nil = not counted).
	Meter *Meter

	meterKeys []MeterKey

	once  sync.Once
	ctx   context.Context
	stop  context.CancelFunc
	mu    sync.Mutex
	sides map[int64]*live
}

type live struct {
	side   Side
	key    string
	cancel context.CancelFunc
	done   chan struct{}
	st     Status
	log    []string
	plan   Plan
	// hot is the side's current forwards for hot forwards (hot.go).
	hot *hotSet
}

func (r *Runner) init() {
	r.once.Do(func() {
		r.ctx, r.stop = context.WithCancel(context.Background())
		r.sides = map[int64]*live{}
		if r.Bins == nil {
			r.Bins = &Bins{Dir: filepath.Join(r.Dir, "bin")}
		}
		if r.ProbeEvery == 0 {
			r.ProbeEvery = 10 * time.Second
		}
	})
}

// Hash is the hash both the master and the agent use for a side list.
func Hash(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func sideKey(s Side) string {
	b, _ := json.Marshal(s)
	return Hash(b)
}

// Apply replaces the sides this server runs: removed or changed sides stop,
// new or changed ones start. Unchanged sides keep running untouched, and so
// do sides of a protocol with hot forwards whose only change is in their
// TCP forwards: those get the new forwards without a restart (hot.go).
func (r *Runner) Apply(sides []Side) error {
	r.init()
	want := map[int64]Side{}
	for _, s := range sides {
		if err := s.Validate(); err != nil {
			return err
		}
		if _, dup := want[s.ID]; dup {
			return fmt.Errorf("tunnel %d listed twice", s.ID)
		}
		want[s.ID] = s
	}
	r.mu.Lock()
	var stop []*live
	var hot []*live
	for id, l := range r.sides {
		s, ok := want[id]
		switch {
		case ok && sideKey(s) == l.key:
		case ok && l.side.Protocol == s.Protocol && hotCapable(s.Protocol) && hotKey(s) == hotKey(l.side):
			// l.side stays the side it was started with (the goroutines
			// read it); the new forwards go to l.hot.
			l.key = sideKey(s)
			l.hot.update(s)
			hot = append(hot, l)
		default:
			stop = append(stop, l)
			delete(r.sides, id)
		}
	}
	r.mu.Unlock()
	for _, l := range hot {
		slog.Info("tunnel forwards changed without a restart", "tunnel", l.side.ID, "role", l.side.Role)
	}
	for _, l := range stop {
		l.cancel()
		<-l.done
	}
	for id, s := range want {
		r.mu.Lock()
		_, running := r.sides[id]
		r.mu.Unlock()
		if running {
			continue
		}
		ctx, cancel := context.WithCancel(r.ctx)
		l := &live{side: s, key: sideKey(s), cancel: cancel, done: make(chan struct{}), st: Status{ID: s.ID, Role: s.Role}, hot: newHotSet(s)}
		r.mu.Lock()
		r.sides[id] = l
		r.mu.Unlock()
		go r.runSide(ctx, l)
	}
	r.removeStale(want)
	if r.Meter != nil {
		keys := MeterKeys(sides)
		r.mu.Lock()
		r.meterKeys = keys
		r.mu.Unlock()
		r.Meter.Sync(keys)
	}
	return nil
}

// TakeTraffic returns what the entry forwards carried since the previous
// call (nil without a meter).
func (r *Runner) TakeTraffic() []Traffic {
	r.init()
	if r.Meter == nil {
		return nil
	}
	if r.Meter.Err() != "" {
		// nft failed before (e.g. not there yet): try again
		r.mu.Lock()
		keys := r.meterKeys
		r.mu.Unlock()
		r.Meter.Sync(keys)
	}
	return r.Meter.Take()
}

// removeStale deletes the directories of tunnels this server no longer has.
func (r *Runner) removeStale(want map[int64]Side) {
	ents, _ := os.ReadDir(r.Dir)
	for _, e := range ents {
		n := e.Name()
		if !e.IsDir() || !strings.HasPrefix(n, "t") {
			continue
		}
		id, err := strconv.ParseInt(n[1:], 10, 64)
		if err != nil {
			continue
		}
		if _, ok := want[id]; !ok {
			_ = os.RemoveAll(filepath.Join(r.Dir, n))
		}
	}
}

// Statuses returns the state of every side, by tunnel id.
func (r *Runner) Statuses() []Status {
	r.init()
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Status, 0, len(r.sides))
	merr := ""
	if r.Meter != nil {
		merr = r.Meter.Err()
	}
	for _, l := range r.sides {
		st := l.st
		if l.side.Role == RoleEntry {
			st.Counted = r.Meter != nil && merr == ""
			st.CountErr = merr
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Logs returns a side's recent output.
func (r *Runner) Logs(id int64) []string {
	r.init()
	r.mu.Lock()
	defer r.mu.Unlock()
	if l := r.sides[id]; l != nil {
		return append([]string{}, l.log...)
	}
	return nil
}

// Run probes the entry sides until ctx ends, then stops everything.
func (r *Runner) Run(ctx context.Context) {
	r.init()
	t := time.NewTicker(r.ProbeEvery)
	defer t.Stop()
	first := time.After(2 * time.Second)
	for {
		select {
		case <-ctx.Done():
			r.Stop()
			return
		case <-first:
			r.probeAll(ctx)
		case <-t.C:
			r.probeAll(ctx)
		}
	}
}

// Stop ends every side.
func (r *Runner) Stop() {
	r.init()
	r.mu.Lock()
	ls := make([]*live, 0, len(r.sides))
	for _, l := range r.sides {
		ls = append(ls, l)
	}
	r.sides = map[int64]*live{}
	r.mu.Unlock()
	for _, l := range ls {
		l.cancel()
		<-l.done
	}
}

// ProbeNow probes every entry side once (tests and the panel's "check").
func (r *Runner) ProbeNow(ctx context.Context) { r.init(); r.probeAll(ctx) }

func (r *Runner) probeAll(ctx context.Context) {
	r.mu.Lock()
	var ls []*live
	for _, l := range r.sides {
		if l.side.Role == RoleEntry && l.plan.ProbeAddr != "" {
			ls = append(ls, l)
		}
	}
	r.mu.Unlock()
	var wg sync.WaitGroup
	for _, l := range ls {
		wg.Add(1)
		go func(l *live) {
			defer wg.Done()
			rtt, err := Probe(ctx, l.plan.ProbeAddr, l.plan.ProbeL4, l.side.Options.ProbeSecret)
			r.mu.Lock()
			defer r.mu.Unlock()
			l.st.CheckedAt = time.Now().UTC().Format(time.RFC3339)
			if err != nil {
				l.st.Up, l.st.LatencyMS, l.st.ProbeErr = false, 0, shortErr(err)
				return
			}
			l.st.Up, l.st.ProbeErr = true, ""
			l.st.LatencyMS = rtt.Milliseconds()
			if l.st.LatencyMS == 0 {
				l.st.LatencyMS = 1
			}
		}(l)
	}
	wg.Wait()
}

func shortErr(err error) string {
	s := err.Error()
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

func (r *Runner) set(l *live, f func(st *Status)) {
	r.mu.Lock()
	f(&l.st)
	r.mu.Unlock()
}

func (r *Runner) addLog(l *live, line string) {
	if t := l.side.Options.Token; t != "" && len(t) >= 6 {
		line = strings.ReplaceAll(line, t, "***")
	}
	r.mu.Lock()
	l.log = append(l.log, line)
	if len(l.log) > 40 {
		l.log = l.log[len(l.log)-40:]
	}
	r.mu.Unlock()
}

func (r *Runner) runSide(ctx context.Context, l *live) {
	defer close(l.done)
	dir := filepath.Join(r.Dir, fmt.Sprintf("t%d", l.side.ID))
	plan, err := Render(l.side, dir)
	if err != nil {
		r.set(l, func(st *Status) { st.Error = err.Error() })
		return
	}
	r.mu.Lock()
	l.plan = plan
	r.mu.Unlock()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		r.set(l, func(st *Status) { st.Error = err.Error() })
		return
	}
	procs := []Proc{}
	if plan.Proc.Tool != "" {
		procs = append(procs, plan.Proc)
	}
	procs = append(procs, plan.Extra...)
	for _, pr := range procs {
		for name, b := range pr.Files {
			if err := writeFile(filepath.Join(dir, name), b); err != nil {
				r.set(l, func(st *Status) { st.Error = err.Error() })
				return
			}
		}
	}
	idle := len(procs) == 0 && plan.Builtin == nil
	if plan.EchoAddr != "" {
		// The probe answer; retried while its port is busy.
		go func() {
			for {
				e, err := StartEcho(plan.EchoAddr, plan.ProbeL4, l.side.Options.ProbeSecret)
				if err == nil {
					if idle {
						r.set(l, func(st *Status) { st.Running, st.Error = true, "" })
					}
					<-ctx.Done()
					e.Close()
					return
				}
				r.set(l, func(st *Status) { st.Error = "probe answer: " + err.Error() })
				select {
				case <-ctx.Done():
					return
				case <-time.After(5 * time.Second):
				}
			}
		}()
	}
	var shims sync.WaitGroup
	defer shims.Wait()
	for _, sh := range plan.Shims {
		shims.Add(1)
		go func(sh Shim) {
			defer shims.Done()
			runShim(ctx, sh, func(msg string) {
				if msg != "" {
					r.set(l, func(st *Status) { st.Error = msg })
					r.addLog(l, "[veilon] "+msg)
				}
			})
		}(sh)
	}
	if plan.Hot != nil {
		shims.Add(1)
		go func() {
			defer shims.Done()
			r.runHot(ctx, l, plan.Hot)
		}()
	}
	if idle {
		<-ctx.Done()
		return
	}
	var wg sync.WaitGroup
	for i, pr := range procs {
		wg.Add(1)
		go func(i int, pr Proc) {
			defer wg.Done()
			r.loop(ctx, l, func() error {
				bin, ver, err := r.tool(ctx, pr.Tool)
				if err != nil {
					return err
				}
				if i == 0 {
					r.set(l, func(st *Status) { st.Version = ver })
				}
				return r.runProc(ctx, l, bin, pr.Args, dir)
			})
		}(i, pr)
	}
	if plan.Builtin != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.loop(ctx, l, func() error {
				return plan.Builtin(ctx, func(line string) { r.addLog(l, line) }, func() {
					r.set(l, func(st *Status) { st.Running, st.Error = true, "" })
				})
			})
		}()
	}
	wg.Wait()
	r.set(l, func(st *Status) { st.Running = false })
}

// loop runs one process (or Veilon's own tunnel) until ctx ends, restarting
// it with a growing pause when it stops.
func (r *Runner) loop(ctx context.Context, l *live, run func() error) {
	fails := 0
	for ctx.Err() == nil {
		err := run()
		if ctx.Err() != nil {
			break
		}
		fails++
		d := time.Duration(min(fails*3, 30)) * time.Second
		msg := "stopped"
		if err != nil {
			msg = err.Error()
		}
		r.set(l, func(st *Status) { st.Running, st.Error = false, msg })
		r.addLog(l, fmt.Sprintf("[veilon] %s; restarting in %s", msg, d))
		select {
		case <-ctx.Done():
		case <-time.After(d):
		}
	}
}

func (r *Runner) tool(ctx context.Context, name string) (bin, version string, err error) {
	if name == "xray" {
		if r.Xray == nil || r.Xray() == "" {
			return "", "", fmt.Errorf("xray-core is not installed on this server")
		}
		b := r.Xray()
		if _, err := os.Stat(b); err != nil {
			return "", "", fmt.Errorf("xray-core is not installed on this server")
		}
		return b, "", nil
	}
	dctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	b, err := r.Bins.Ensure(dctx, name)
	return b, Tools[name].Version, err
}

func (r *Runner) runProc(ctx context.Context, l *live, bin string, args []string, dir string) error {
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.SysProcAttr = sysProcAttr()
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		pw.Close()
		return err
	}
	slog.Info("tunnel started", "tunnel", l.side.ID, "role", l.side.Role, "tool", filepath.Base(bin), "pid", cmd.Process.Pid)
	r.set(l, func(st *Status) { st.Running, st.Error = true, "" })
	var last string
	var lmu sync.Mutex
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			line := stripANSI(sc.Text())
			if strings.TrimSpace(line) == "" {
				continue
			}
			lmu.Lock()
			last = line
			lmu.Unlock()
			r.addLog(l, line)
		}
	}()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait(); pw.Close() }()
	select {
	case err := <-done:
		lmu.Lock()
		defer lmu.Unlock()
		if err == nil {
			err = fmt.Errorf("exited")
		}
		if last != "" {
			l2 := last
			if t := l.side.Options.Token; t != "" && len(t) >= 6 {
				l2 = strings.ReplaceAll(l2, t, "***")
			}
			err = fmt.Errorf("%v (%s)", err, l2)
		}
		return err
	case <-ctx.Done():
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
		slog.Info("tunnel stopped", "tunnel", l.side.ID, "role", l.side.Role)
		return nil
	}
}

func writeFile(p string, b []byte) error {
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// stripANSI removes terminal color escapes.
func stripANSI(s string) string {
	if !strings.Contains(s, "\x1b[") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			i = j
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
