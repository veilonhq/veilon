package dnstun

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Holder is a socket that holds the port.
type Holder struct {
	Proto   string `json:"proto"` // udp | tcp
	Address string `json:"address"`
	Process string `json:"process,omitempty"`
}

// PortState describes the DNS port on this server.
type PortState struct {
	Port int `json:"port"`
	// State: "free" (nothing listens), "veilon" (Veilon's DNS router
	// listens), "stub" (only systemd-resolved's stub listener on
	// 127.0.0.53/127.0.0.54: Veilon binds the server's own addresses
	// instead, or the stub can be switched off) or "busy" (another program
	// listens on a public or wildcard address: the tunnel cannot start).
	State   string   `json:"state"`
	Holders []Holder `json:"holders"`
	// Resolved: systemd-resolved runs; StubOff: Veilon's drop-in that
	// switches its stub listener off is in place.
	Resolved bool `json:"resolved"`
	StubOff  bool `json:"stub_off"`
	// CanSwitch: this process may switch the stub listener off and back
	// (root with a writable /etc). The installer runs the panel as its own
	// user with a read-only /etc, so the admin runs StubCommand on the
	// server instead.
	CanSwitch   bool   `json:"can_switch"`
	StubCommand string `json:"stub_command"`
}

// ErrNeedsRoot: the panel may not change systemd-resolved itself.
var ErrNeedsRoot = errors.New("the panel runs without root (its own user, read-only /etc), so it cannot change systemd-resolved; run on the server: sudo veilon dns-stub off (sudo veilon dns-stub on to undo)")

// StubCommands are the shell commands that switch the stub off and back.
const (
	StubOffCommand = "sudo veilon dns-stub off"
	StubOnCommand  = "sudo veilon dns-stub on"
)

// CanSwitchStub reports whether this process may change systemd-resolved:
// root, and the drop-in directory (or /etc/systemd) and /etc writable.
var CanSwitchStub = func() error {
	if os.Geteuid() != 0 {
		return ErrNeedsRoot
	}
	dir := DropInDir
	if _, err := os.Stat(dir); err != nil {
		dir = filepath.Dir(dir)
	}
	for _, d := range []string{dir, filepath.Dir(ResolvConf)} {
		if err := syscall.Access(d, 2); err != nil {
			return ErrNeedsRoot
		}
	}
	return nil
}

// Paths the stub handling uses (tests point them elsewhere).
var (
	ProcNet       = "/proc/net"
	ProcDir       = "/proc"
	DropInDir     = "/etc/systemd/resolved.conf.d"
	ResolvConf    = "/etc/resolv.conf"
	ResolvedStub  = "/run/systemd/resolve/stub-resolv.conf"
	ResolvedUplnk = "/run/systemd/resolve/resolv.conf"
)

// DropInName is Veilon's systemd-resolved drop-in.
const DropInName = "veilon-dns-tunnel.conf"

const dropIn = "# Written by Veilon for DNS tunnel inbounds: frees port 53.\n# Remove this file and restart systemd-resolved to undo.\n[Resolve]\nDNSStubListener=no\n"

// stubAddr reports addresses systemd-resolved's stub listens on.
func stubAddr(ip net.IP) bool {
	return ip.Equal(net.IPv4(127, 0, 0, 53)) || ip.Equal(net.IPv4(127, 0, 0, 54))
}

// Probe reports who holds the port. veilon: Veilon's own router listens
// there (its sockets are reported but do not count as busy).
func Probe(port int, veilon bool) PortState {
	st := PortState{Port: port, Holders: []Holder{}}
	st.Resolved = resolvedActive()
	if _, err := os.Stat(filepath.Join(DropInDir, DropInName)); err == nil {
		st.StubOff = true
	}
	st.CanSwitch = CanSwitchStub() == nil
	st.StubCommand = StubOffCommand
	if st.StubOff {
		st.StubCommand = StubOnCommand
	}
	if h := holders(port); h != nil {
		st.Holders = h
	}
	if veilon {
		st.State = "veilon"
		return st
	}
	if len(st.Holders) == 0 {
		// /proc may be unreadable: try binding.
		if free(port) {
			st.State = "free"
		} else {
			st.State = "busy"
		}
		return st
	}
	st.State = "stub"
	for _, h := range st.Holders {
		host, _, _ := net.SplitHostPort(h.Address)
		if ip := net.ParseIP(host); ip == nil || !stubAddr(ip) {
			st.State = "busy"
		}
	}
	return st
}

// free reports whether the port can be bound (a permission error, as
// for a panel not running as root, says nothing about the port: free).
func free(port int) bool {
	pc, err := net.ListenPacket("udp", ":"+strconv.Itoa(port))
	if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
		return true
	}
	if err != nil {
		return false
	}
	pc.Close()
	l, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

// holders reads /proc/net/{udp,udp6,tcp,tcp6} for sockets bound to port
// (TCP: listening only) and names their processes when it can.
func holders(port int) []Holder {
	inodes := map[string][]int{}
	var out []Holder
	for _, f := range []string{"udp", "udp6", "tcp", "tcp6"} {
		fh, err := os.Open(filepath.Join(ProcNet, f))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(fh)
		sc.Scan() // header
		for sc.Scan() {
			fs := strings.Fields(sc.Text())
			if len(fs) < 10 {
				continue
			}
			ip, p, ok := parseProcAddr(fs[1])
			if !ok || p != port {
				continue
			}
			if strings.HasPrefix(f, "tcp") && fs[3] != "0A" {
				continue
			}
			out = append(out, Holder{Proto: strings.TrimSuffix(f, "6"), Address: net.JoinHostPort(ip.String(), strconv.Itoa(p))})
			inodes[fs[9]] = append(inodes[fs[9]], len(out)-1)
		}
		fh.Close()
	}
	if len(out) > 0 {
		for inode, name := range processes(inodes) {
			for _, i := range inodes[inode] {
				out[i].Process = name
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Proto != out[j].Proto {
			return out[i].Proto > out[j].Proto
		}
		return out[i].Address < out[j].Address
	})
	return out
}

// parseProcAddr decodes "0100007F:0035" (IPv4) or the 32-digit IPv6 form;
// each 32-bit word is in host (little-endian) order.
func parseProcAddr(s string) (net.IP, int, bool) {
	a, p, ok := strings.Cut(s, ":")
	if !ok {
		return nil, 0, false
	}
	port, err := strconv.ParseUint(p, 16, 16)
	if err != nil {
		return nil, 0, false
	}
	b, err := hex.DecodeString(a)
	if err != nil || (len(b) != 4 && len(b) != 16) {
		return nil, 0, false
	}
	ip := make(net.IP, len(b))
	for w := 0; w < len(b); w += 4 {
		ip[w], ip[w+1], ip[w+2], ip[w+3] = b[w+3], b[w+2], b[w+1], b[w]
	}
	return ip, int(port), true
}

// processes maps socket inodes to process names (needs root for other
// users' processes; unknown ones are left out).
func processes(inodes map[string][]int) map[string]string {
	out := map[string]string{}
	ents, err := os.ReadDir(ProcDir)
	if err != nil {
		return out
	}
	for _, e := range ents {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		fds, err := os.ReadDir(filepath.Join(ProcDir, e.Name(), "fd"))
		if err != nil {
			continue
		}
		for _, fd := range fds {
			l, err := os.Readlink(filepath.Join(ProcDir, e.Name(), "fd", fd.Name()))
			if err != nil || !strings.HasPrefix(l, "socket:[") {
				continue
			}
			ino := strings.TrimSuffix(strings.TrimPrefix(l, "socket:["), "]")
			if _, ok := inodes[ino]; ok {
				if b, err := os.ReadFile(filepath.Join(ProcDir, e.Name(), "comm")); err == nil {
					out[ino] = strings.TrimSpace(string(b))
				}
			}
		}
		if len(out) == len(inodes) {
			break
		}
	}
	return out
}

// resolvedActiveFn reports whether systemd-resolved runs (tests replace it).
var resolvedActiveFn = resolvedActiveSys

func resolvedActive() bool { return resolvedActiveFn() }

func resolvedActiveSys() bool {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", "systemd-resolved").Run() == nil
}

// Command runs a command (tests replace it).
var Command = func(ctx context.Context, name string, args ...string) error {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Resolves checks that the server can still resolve names (tests replace
// it): a fresh resolver reads /etc/resolv.conf again.
var Resolves = func(ctx context.Context) error {
	r := &net.Resolver{PreferGo: true}
	var last error
	for _, h := range []string{"github.com", "cloudflare.com", "google.com"} {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, err := r.LookupHost(c, h)
		cancel()
		if err == nil {
			return nil
		}
		last = err
	}
	return last
}

// ErrNoResolved: systemd-resolved is not running, so there is no stub
// listener to switch off.
var ErrNoResolved = errors.New("systemd-resolved is not running")

// DisableStub switches systemd-resolved's stub listener off with a
// drop-in. When /etc/resolv.conf points at the stub, it is pointed at
// systemd-resolved's list of real upstream resolvers instead (the server
// keeps the same resolvers). Then systemd-resolved restarts and name
// resolution is tested; on any failure everything is put back.
func DisableStub(ctx context.Context) error {
	if !resolvedActive() {
		return ErrNoResolved
	}
	if err := os.MkdirAll(DropInDir, 0o755); err != nil {
		return err
	}
	dropPath := filepath.Join(DropInDir, DropInName)
	oldLink, linkErr := os.Readlink(ResolvConf)
	repoint := linkErr == nil && filepath.Base(oldLink) == filepath.Base(ResolvedStub)
	undo := func() {
		_ = os.Remove(dropPath)
		if repoint {
			_ = replaceLink(oldLink, ResolvConf)
		}
		_ = Command(ctx, "systemctl", "restart", "systemd-resolved")
	}
	if err := os.WriteFile(dropPath, []byte(dropIn), 0o644); err != nil {
		return err
	}
	if err := Command(ctx, "systemctl", "restart", "systemd-resolved"); err != nil {
		undo()
		return err
	}
	if repoint {
		// The upstream list exists only while systemd-resolved runs.
		if err := waitFile(ResolvedUplnk, 5*time.Second); err != nil {
			undo()
			return fmt.Errorf("systemd-resolved has no upstream resolver list (%s): %w", ResolvedUplnk, err)
		}
		if !hasNameserver(ResolvedUplnk) {
			undo()
			return fmt.Errorf("%s lists no resolver; the stub listener was left on", ResolvedUplnk)
		}
		if err := replaceLink(ResolvedUplnk, ResolvConf); err != nil {
			undo()
			return err
		}
	}
	if err := Resolves(ctx); err != nil {
		undo()
		return fmt.Errorf("the server could not resolve names afterwards, so the change was undone: %w", err)
	}
	return nil
}

// RestoreStub removes the drop-in and points /etc/resolv.conf back at the
// stub when Veilon had pointed it at the upstream list.
func RestoreStub(ctx context.Context) error {
	dropPath := filepath.Join(DropInDir, DropInName)
	if _, err := os.Stat(dropPath); err != nil {
		return nil
	}
	if err := os.Remove(dropPath); err != nil {
		return err
	}
	if l, err := os.Readlink(ResolvConf); err == nil && filepath.Clean(l) == filepath.Clean(ResolvedUplnk) {
		if err := replaceLink(ResolvedStub, ResolvConf); err != nil {
			return err
		}
	}
	if !resolvedActive() {
		return nil
	}
	if err := Command(ctx, "systemctl", "restart", "systemd-resolved"); err != nil {
		return err
	}
	// The stub may not get 127.0.0.53 back while a DNS router holds the
	// wildcard address of port 53: then names would stop resolving, so the
	// stub is switched off again.
	if err := Resolves(ctx); err != nil {
		if derr := DisableStub(ctx); derr != nil {
			return fmt.Errorf("the server could not resolve names with the stub listener back (%v), and switching it off again failed: %w", err, derr)
		}
		return fmt.Errorf("the server could not resolve names with the stub listener back (port 53 is probably held on all addresses by a DNS tunnel inbound: switch those inbounds off, then try again), so it was switched off again: %w", err)
	}
	return nil
}

func replaceLink(target, link string) error {
	tmp := link + ".veilon-tmp"
	_ = os.Remove(tmp)
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, link)
}

func waitFile(p string, d time.Duration) error {
	end := time.Now().Add(d)
	for {
		_, err := os.Stat(p)
		if err == nil || time.Now().After(end) {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func hasNameserver(p string) bool {
	b, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) >= 2 && f[0] == "nameserver" {
			if ip := net.ParseIP(f[1]); ip != nil && !stubAddr(ip) {
				return true
			}
		}
	}
	return false
}
