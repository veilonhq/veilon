// Package tunnels keeps the panel's server-to-server tunnels: their
// settings, the ports they hold on each server (checked against inbounds
// both ways), the inbounds served through them, and what every server
// (the main server is server 0, a node its id) has to run (tunnel.Side).
package tunnels

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/inbounds"
	"github.com/veilonhq/veilon/panel/internal/tunnel"
)

// CapTunnel is the node agent capability for tunnels.
const CapTunnel = "tunnel"

// MaxForwards bounds a tunnel's forwarded ports.
const MaxForwards = 64

// View is a tunnel as the API shows it (no secrets).
type View struct {
	ID           int64            `json:"id"`
	Name         string           `json:"name"`
	Protocol     string           `json:"protocol"`
	EntryNodeID  int64            `json:"entry_node_id"`
	ExitNodeID   int64            `json:"exit_node_id"`
	EntryName    string           `json:"entry_name"`
	ExitName     string           `json:"exit_name"`
	EntryAddress string           `json:"entry_address"`
	ExitAddress  string           `json:"exit_address"`
	ControlPort  int              `json:"control_port"`
	ProbePort    int              `json:"probe_port"`
	Options      tunnel.Options   `json:"options"`
	Forwards     []tunnel.Forward `json:"forwards"`
	// Inbounds served through the tunnel (their forwards are added).
	Inbounds  []InboundRef `json:"inbounds"`
	Enabled   bool         `json:"enabled"`
	CreatedAt time.Time    `json:"created_at"`
	Status    Live         `json:"status"`
	// Holds are the ports the tunnel listens on, per server (for the
	// forms' live port checks).
	Holds []Hold `json:"holds"`
	// RealIP says whether the tunnel can pass the clients' real IP to
	// the inbounds served through it.
	RealIP RealIPInfo `json:"real_ip"`
	// Traffic is what the tunnel carried (counted on the entry server).
	Traffic TrafficTotals `json:"traffic"`
}

// Hold is a port a tunnel listens on.
type Hold struct {
	Server    int64 `json:"server"` // 0 = main
	Port      int   `json:"port"`
	InboundID int64 `json:"inbound_id,omitempty"`
}

// InboundRef is an inbound served through a tunnel.
type InboundRef struct {
	ID         int64  `json:"id"`
	Remark     string `json:"remark"`
	Port       int    `json:"port"`
	TunnelPort int    `json:"tunnel_port"`
	// RealIP: the inbound sees its clients' real IP through the tunnel
	// (PROXY protocol), so IP limits and the IP log work for it; else
	// RealIPWhy says why not (see realip.go).
	RealIP    bool   `json:"real_ip"`
	RealIPWhy string `json:"real_ip_why,omitempty"`
}

// Live is a tunnel's state from both ends.
type Live struct {
	// State: up | down | starting | needs_update | offline | disabled.
	State     string         `json:"state"`
	LatencyMS int64          `json:"latency_ms"`
	Error     string         `json:"error,omitempty"`
	CheckedAt string         `json:"checked_at,omitempty"`
	Entry     *tunnel.Status `json:"entry"`
	Exit      *tunnel.Status `json:"exit"`
	// NeedsUpdate names the servers whose agent has no tunnel support.
	NeedsUpdate []string `json:"needs_update,omitempty"`
}

// Input creates or changes a tunnel; nil fields keep their value.
type Input struct {
	Name         *string           `json:"name"`
	Protocol     *string           `json:"protocol"`
	EntryNodeID  *int64            `json:"entry_node_id"`
	ExitNodeID   *int64            `json:"exit_node_id"`
	EntryAddress *string           `json:"entry_address"`
	ExitAddress  *string           `json:"exit_address"`
	ControlPort  *int              `json:"control_port"`
	Forwards     *[]tunnel.Forward `json:"forwards"`
	Options      *OptionsInput     `json:"options"`
	Enabled      *bool             `json:"enabled"`
}

// OptionsInput are the settings an admin chooses (secrets are made by the
// panel and kept across edits).
type OptionsInput struct {
	Transport *string `json:"transport"`
	Mode      *string `json:"mode"`
	SNI       *string `json:"sni"`
	Pool      *int    `json:"pool"`
	MuxCon    *int    `json:"mux_con"`
	NoDelay   *bool   `json:"nodelay"`
}

// ValidationError is a 400.
type ValidationError struct {
	Field string
	Msg   string
}

func (e *ValidationError) Error() string { return e.Msg }

func verr(field, f string, a ...any) error {
	return &ValidationError{Field: field, Msg: fmt.Sprintf(f, a...)}
}

// InUseError: the tunnel serves inbounds (a 409).
type InUseError struct {
	Msg      string
	Inbounds []string
}

func (e *InUseError) Error() string { return e.Msg }

// ErrNotFound: no such tunnel.
var ErrNotFound = errors.New("tunnel not found")

// Service manages the tunnels.
type Service struct {
	DB *gorm.DB
	// ReservedPorts are the main server's own ports (panel, core APIs).
	ReservedPorts func() []int
	// MainAddress is the address other servers reach the main server on
	// ("" = unknown).
	MainAddress func() string
	// NodeCaps returns a node agent's capabilities (known false when the
	// node was never reached; nil = not checked).
	NodeCaps func(nodeID int64) (caps []string, known bool)
	// SideStatus returns the sides' states on one server (ok false while
	// the server's state is unknown, e.g. an offline node).
	SideStatus func(server int64) (sts []tunnel.Status, ok bool)
	// OnChange runs after any change (pushes the new sides).
	OnChange func()
}

func (s *Service) changed() {
	if s.OnChange != nil {
		s.OnChange()
	}
}

func loadOptions(t *db.Tunnel) tunnel.Options {
	var o tunnel.Options
	_ = json.Unmarshal([]byte(t.Options), &o)
	o.Defaults(t.Protocol)
	return o
}

func loadForwards(t *db.Tunnel) []tunnel.Forward {
	var f []tunnel.Forward
	_ = json.Unmarshal([]byte(t.Forwards), &f)
	if f == nil {
		f = []tunnel.Forward{}
	}
	return f
}

// serverName names a server for messages and the UI.
func (s *Service) serverName(id int64) string {
	if id == 0 {
		return "main"
	}
	var n db.Node
	if s.DB.Select("id", "name").First(&n, id).Error != nil {
		return fmt.Sprintf("#%d", id)
	}
	return n.Name
}

// L4 lists the transport layer protocols an inbound uses.
func L4(v *inbounds.View) []string {
	tcp, udp := inbounds.Transports(v)
	var out []string
	if tcp {
		out = append(out, "tcp")
	}
	if udp {
		out = append(out, "udp")
	}
	return out
}

// autoForwards are the forwards of the inbounds served through tunnel id.
func (s *Service) autoForwards(t *db.Tunnel) ([]tunnel.Forward, []InboundRef) {
	var rows []db.Inbound
	s.DB.Where("tunnel_id = ?", t.ID).Order("id").Find(&rows)
	var fs []tunnel.Forward
	refs := []InboundRef{}
	for i := range rows {
		v := inbounds.FromModel(&rows[i])
		ok, why := s.inboundRealIP(t, &v)
		refs = append(refs, InboundRef{ID: v.ID, Remark: v.Remark, Port: v.Port, TunnelPort: rows[i].TunnelPort, RealIP: ok, RealIPWhy: why})
		if !v.Enabled {
			continue
		}
		for _, l4 := range L4(&v) {
			fs = append(fs, tunnel.Forward{Listen: rows[i].TunnelPort, Target: "127.0.0.1", TargetPort: v.Port, Proto: l4, InboundID: v.ID, RealIP: ok && l4 == "tcp"})
		}
	}
	return fs, refs
}

func (s *Service) view(t *db.Tunnel) View {
	v := View{ID: t.ID, Name: t.Name, Protocol: t.Protocol, EntryNodeID: t.EntryNodeID, ExitNodeID: t.ExitNodeID,
		EntryName: s.serverName(t.EntryNodeID), ExitName: s.serverName(t.ExitNodeID),
		EntryAddress: t.EntryAddress, ExitAddress: t.ExitAddress, ControlPort: t.ControlPort, ProbePort: t.ProbePort,
		Options: loadOptions(t).Public(), Forwards: loadForwards(t), Enabled: t.Enabled, CreatedAt: t.CreatedAt}
	auto, refs := s.autoForwards(t)
	v.Forwards = append(v.Forwards, auto...)
	v.Inbounds = refs
	v.RealIP = s.realIPInfo(t)
	v.Status = s.live(t)
	v.Holds = []Hold{}
	v.Traffic = TrafficTotals{Forwards: []ForwardTraffic{}}
	for _, srv := range []int64{t.EntryNodeID, t.ExitNodeID} {
		for _, p := range s.Ports(srv) {
			if p.ID == t.ID {
				v.Holds = append(v.Holds, Hold{Server: srv, Port: p.Port, InboundID: p.InboundID})
			}
		}
	}
	return v
}

func (s *Service) live(t *db.Tunnel) Live {
	if !t.Enabled {
		return Live{State: "disabled"}
	}
	var l Live
	for _, srv := range []int64{t.EntryNodeID, t.ExitNodeID} {
		if srv != 0 && s.NodeCaps != nil {
			caps, known := s.NodeCaps(srv)
			if known && (!has(caps, CapTunnel) || tunnel.IsMore(t.Protocol) && !has(caps, tunnel.CapTunnelMore)) {
				l.NeedsUpdate = append(l.NeedsUpdate, s.serverName(srv))
			}
		}
	}
	if len(l.NeedsUpdate) > 0 {
		l.State = "needs_update"
		return l
	}
	find := func(srv int64, role string) (*tunnel.Status, bool) {
		if s.SideStatus == nil {
			return nil, false
		}
		sts, ok := s.SideStatus(srv)
		if !ok {
			return nil, false
		}
		for i := range sts {
			if sts[i].ID == t.ID && sts[i].Role == role {
				st := sts[i]
				return &st, true
			}
		}
		return nil, true
	}
	en, eok := find(t.EntryNodeID, tunnel.RoleEntry)
	ex, xok := find(t.ExitNodeID, tunnel.RoleExit)
	l.Entry, l.Exit = en, ex
	switch {
	case !eok || !xok:
		l.State = "offline"
		if !eok {
			l.Error = s.serverName(t.EntryNodeID) + " is not reachable"
		} else {
			l.Error = s.serverName(t.ExitNodeID) + " is not reachable"
		}
	case en == nil || ex == nil || en.CheckedAt == "":
		l.State = "starting"
	case en.Up:
		l.State, l.LatencyMS, l.CheckedAt = "up", en.LatencyMS, en.CheckedAt
	default:
		l.State, l.CheckedAt = "down", en.CheckedAt
		switch {
		case en.Error != "":
			l.Error = en.Error
		case ex.Error != "":
			l.Error = ex.Error
		default:
			l.Error = en.ProbeErr
		}
	}
	return l
}

func has(l []string, c string) bool {
	for _, x := range l {
		if x == c {
			return true
		}
	}
	return false
}

// List returns every tunnel.
func (s *Service) List() ([]View, error) {
	var ts []db.Tunnel
	if err := s.DB.Order("id").Find(&ts).Error; err != nil {
		return nil, err
	}
	tot := s.totalsAll()
	out := make([]View, 0, len(ts))
	for i := range ts {
		v := s.view(&ts[i])
		if t := tot[ts[i].ID]; t != nil {
			v.Traffic = *t
		}
		out = append(out, v)
	}
	return out, nil
}

// Get returns one tunnel.
func (s *Service) Get(id int64) (*View, error) {
	var t db.Tunnel
	if err := s.DB.First(&t, id).Error; err != nil {
		return nil, ErrNotFound
	}
	v := s.view(&t)
	v.Traffic = s.Totals(t.ID)
	return &v, nil
}

func validHost(h string) bool {
	if h == "" {
		return true
	}
	if len(h) > 253 || strings.ContainsAny(h, " \t\r\n\"'\\/=,;") {
		return false
	}
	if ip := net.ParseIP(strings.Trim(h, "[]")); ip != nil {
		return true
	}
	for _, l := range strings.Split(h, ".") {
		if l == "" || len(l) > 63 {
			return false
		}
		for _, c := range l {
			if !(c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
				return false
			}
		}
	}
	return true
}

func (s *Service) nodeExists(id int64) bool {
	if id == 0 {
		return true
	}
	var n int64
	s.DB.Model(&db.Node{}).Where("id = ?", id).Count(&n)
	return n > 0
}

// apply merges in into t and validates it; o are its options.
func (s *Service) apply(t *db.Tunnel, in Input, creating bool) (tunnel.Options, error) {
	o := loadOptions(t)
	if in.Name != nil {
		t.Name = strings.TrimSpace(*in.Name)
	}
	if t.Name == "" || len([]rune(t.Name)) > 64 {
		return o, verr("name", "name is required (at most 64 characters)")
	}
	if in.Protocol != nil {
		if !creating && *in.Protocol != t.Protocol {
			// A new protocol needs new secrets; keep it simple and clear.
			o = tunnel.Options{}
		}
		t.Protocol = *in.Protocol
	}
	known := false
	for _, p := range tunnel.Protocols {
		known = known || p == t.Protocol
	}
	if !known {
		return o, verr("protocol", "unknown protocol %q", t.Protocol)
	}
	if in.EntryNodeID != nil {
		t.EntryNodeID = *in.EntryNodeID
	}
	if in.ExitNodeID != nil {
		t.ExitNodeID = *in.ExitNodeID
	}
	if !s.nodeExists(t.EntryNodeID) {
		return o, verr("entry_node_id", "entry server not found")
	}
	if !s.nodeExists(t.ExitNodeID) {
		return o, verr("exit_node_id", "exit server not found")
	}
	if t.EntryNodeID == t.ExitNodeID {
		return o, verr("exit_node_id", "the entry and exit servers must be different")
	}
	if in.EntryAddress != nil {
		t.EntryAddress = strings.TrimSpace(*in.EntryAddress)
	}
	if in.ExitAddress != nil {
		t.ExitAddress = strings.TrimSpace(*in.ExitAddress)
	}
	if !validHost(t.EntryAddress) {
		return o, verr("entry_address", "entry address is not a valid host name or IP")
	}
	if !validHost(t.ExitAddress) {
		return o, verr("exit_address", "exit address is not a valid host name or IP")
	}
	if oi := in.Options; oi != nil {
		oldT, oldM := o.Transport, o.Mode
		if oi.Transport != nil {
			o.Transport = *oi.Transport
		}
		if oi.Mode != nil {
			o.Mode = *oi.Mode
		}
		if oi.SNI != nil {
			o.SNI = strings.TrimSpace(*oi.SNI)
		}
		if oi.Pool != nil {
			o.Pool = *oi.Pool
		}
		if oi.MuxCon != nil {
			o.MuxCon = *oi.MuxCon
		}
		if oi.NoDelay != nil {
			v := *oi.NoDelay
			o.NoDelay = &v
		}
		if o.Transport != oldT || o.Mode != oldM {
			// keys that belong to another transport are made again
			o.CertPEM, o.KeyPEM, o.CertSHA256 = "", "", ""
		}
	}
	o.Defaults(t.Protocol)
	okT := false
	for _, x := range tunnel.Transports(t.Protocol) {
		okT = okT || x == o.Transport
	}
	if !okT {
		return o, verr("transport", "transport %q is not available for %s (use one of %s)", o.Transport, t.Protocol, strings.Join(tunnel.Transports(t.Protocol), ", "))
	}
	if t.Protocol == tunnel.GOST && o.Mode != "relay" && o.Mode != "forward" {
		return o, verr("mode", "mode must be relay or forward")
	}
	if t.Protocol != tunnel.GOST {
		o.Mode = ""
	}
	if o.Pool < 1 || o.Pool > 64 || o.MuxCon < 1 || o.MuxCon > 64 {
		return o, verr("pool", "pool and mux concurrency must be between 1 and 64")
	}
	if !validHost(o.SNI) || strings.ContainsAny(o.SNI, ":[]") {
		return o, verr("sni", "SNI must be a host name")
	}
	if err := o.Secrets(t.Protocol); err != nil {
		return o, err
	}
	if in.Forwards != nil {
		var fs []tunnel.Forward
		for _, f := range *in.Forwards {
			if f.InboundID != 0 {
				continue // added by the panel for inbounds, never stored
			}
			f.Target = strings.TrimSpace(f.Target)
			if f.Target == "" {
				f.Target = "127.0.0.1"
			}
			if f.Proto == "" {
				f.Proto = "tcp"
			}
			f.RealIP = false // only the panel's inbound forwards carry it
			fs = append(fs, f)
		}
		if fs == nil {
			fs = []tunnel.Forward{}
		}
		b, _ := json.Marshal(fs)
		t.Forwards = string(b)
	}
	fs := loadForwards(t)
	if len(fs) > MaxForwards {
		return o, verr("forwards", "at most %d forwarded ports", MaxForwards)
	}
	seen := map[string]bool{}
	for _, f := range fs {
		if f.Listen < 1 || f.Listen > 65535 || f.TargetPort < 1 || f.TargetPort > 65535 {
			return o, verr("forwards", "ports must be between 1 and 65535")
		}
		if f.Proto != "tcp" && f.Proto != "udp" {
			return o, verr("forwards", "protocol must be tcp or udp")
		}
		if !tunnel.Supports(t.Protocol, o.Transport, f.Proto) {
			return o, verr("forwards", "%s over %s does not carry %s", t.Protocol, o.Transport, f.Proto)
		}
		if !validHost(f.Target) {
			return o, verr("forwards", "target %q is not a valid host name or IP", f.Target)
		}
		k := fmt.Sprintf("%d/%s", f.Listen, f.Proto)
		if seen[k] {
			return o, verr("forwards", "port %d/%s is listed twice", f.Listen, f.Proto)
		}
		seen[k] = true
	}
	// Inbounds served through the tunnel must still fit.
	var ibs []db.Inbound
	s.DB.Where("tunnel_id = ?", t.ID).Find(&ibs)
	if t.ID != 0 && len(ibs) > 0 {
		var prev db.Tunnel
		s.DB.First(&prev, t.ID)
		if prev.EntryNodeID != t.EntryNodeID || prev.ExitNodeID != t.ExitNodeID {
			return o, &InUseError{Msg: "the tunnel serves inbounds: remove them from the tunnel before changing its servers", Inbounds: remarks(ibs)}
		}
		for i := range ibs {
			v := inbounds.FromModel(&ibs[i])
			for _, l4 := range L4(&v) {
				if !tunnel.Supports(t.Protocol, o.Transport, l4) {
					return o, &InUseError{Msg: fmt.Sprintf("inbound %q needs %s, which %s over %s does not carry", v.Remark, l4, t.Protocol, o.Transport), Inbounds: remarks(ibs)}
				}
				if seen[fmt.Sprintf("%d/%s", ibs[i].TunnelPort, l4)] {
					return o, verr("forwards", "port %d is used by inbound %q through this tunnel", ibs[i].TunnelPort, v.Remark)
				}
			}
		}
	}
	if in.ControlPort != nil {
		t.ControlPort = *in.ControlPort
	}
	if in.Enabled != nil {
		t.Enabled = *in.Enabled
	}
	return o, nil
}

func remarks(ibs []db.Inbound) []string {
	out := make([]string, 0, len(ibs))
	for _, ib := range ibs {
		out = append(out, ib.Remark)
	}
	return out
}

// pickPort chooses a random port in [lo, hi] free on every server listed.
func (s *Service) pickPort(lo, hi int, servers []int64, self int64, extra map[int]bool) int {
	for i := 0; i < 400; i++ {
		p := lo + rand.IntN(hi-lo+1)
		if extra[p] {
			continue
		}
		ok := true
		for _, srv := range servers {
			if s.PortHolder(srv, p, self, 0) != nil {
				ok = false
				break
			}
		}
		if ok {
			return p
		}
	}
	return 0
}

// Create stores a new tunnel.
func (s *Service) Create(in Input) (*View, error) {
	t := db.Tunnel{Enabled: true, Forwards: "[]"}
	if in.Protocol == nil {
		return nil, verr("protocol", "protocol is required")
	}
	if in.ExitNodeID == nil && in.EntryNodeID == nil {
		return nil, verr("exit_node_id", "choose the entry and exit servers")
	}
	o, err := s.apply(&t, in, true)
	if err != nil {
		return nil, err
	}
	if err := s.finish(&t, &o); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	t.CreatedAt, t.UpdatedAt = now, now
	if err := s.DB.Create(&t).Error; err != nil {
		return nil, err
	}
	s.changed()
	return s.Get(t.ID)
}

// finish fills the automatic ports, checks every port against the servers
// and stores the options.
func (s *Service) finish(t *db.Tunnel, o *tunnel.Options) error {
	if err := s.checkName(t); err != nil {
		return err
	}
	ctrlOn := tunnel.ControlOn(t.Protocol, o.Mode)
	ctrlSrv := t.EntryNodeID
	if ctrlOn == tunnel.RoleExit {
		ctrlSrv = t.ExitNodeID
	}
	fwd := map[int]bool{}
	for _, f := range loadForwards(t) {
		fwd[f.Listen] = true
	}
	auto, _ := s.autoForwards(t)
	for _, f := range auto {
		fwd[f.Listen] = true
	}
	if ctrlOn == "" {
		t.ControlPort = 0
	} else if t.ControlPort == 0 {
		t.ControlPort = s.pickPort(20000, 39999, []int64{ctrlSrv}, t.ID, fwd)
	}
	if ctrlOn != "" && (t.ControlPort < 1 || t.ControlPort > 65535) {
		return verr("control_port", "tunnel port must be between 1 and 65535")
	}
	if t.ProbePort == 0 {
		ex := map[int]bool{t.ControlPort: true}
		for p := range fwd {
			ex[p] = true
		}
		t.ProbePort = s.pickPort(40000, 49999, []int64{t.EntryNodeID, t.ExitNodeID}, t.ID, ex)
		if t.ProbePort == 0 {
			return verr("probe_port", "no free port for the health check")
		}
	}
	if fwd[t.ControlPort] && ctrlSrv == t.EntryNodeID && t.ControlPort != 0 {
		return verr("control_port", "port %d is both the tunnel port and a forwarded port", t.ControlPort)
	}
	// Every port the tunnel listens on, on both servers.
	for _, side := range []struct {
		srv  int64
		role string
	}{{t.EntryNodeID, tunnel.RoleEntry}, {t.ExitNodeID, tunnel.RoleExit}} {
		// (the inbounds' entry ports were checked when they were saved)
		ports := tunnel.ListensOn(t.Protocol, side.role, o.Mode, t.ControlPort, t.ProbePort, loadForwards(t))
		for _, p := range uniq(ports) {
			if ce := s.PortHolder(side.srv, p, t.ID, 0); ce != nil {
				return ce
			}
		}
	}
	b, _ := json.Marshal(o)
	t.Options = string(b)
	return nil
}

func uniq(ps []int) []int {
	m := map[int]bool{}
	var out []int
	for _, p := range ps {
		if !m[p] {
			m[p] = true
			out = append(out, p)
		}
	}
	sort.Ints(out)
	return out
}

func (s *Service) checkName(t *db.Tunnel) error {
	var rows []db.Tunnel
	s.DB.Select("id", "name").Where("id <> ?", t.ID).Find(&rows)
	for _, o := range rows {
		if strings.EqualFold(strings.TrimSpace(o.Name), t.Name) {
			return &inbounds.ConflictError{Field: "name", Other: o.Name, Msg: fmt.Sprintf("name %q is already used by another tunnel", o.Name)}
		}
	}
	return nil
}

// Update changes a tunnel.
func (s *Service) Update(id int64, in Input) (*View, error) {
	var t db.Tunnel
	if err := s.DB.First(&t, id).Error; err != nil {
		return nil, ErrNotFound
	}
	prevProto, prevMode := t.Protocol, loadOptions(&t).Mode
	o, err := s.apply(&t, in, false)
	if err != nil {
		return nil, err
	}
	if t.Protocol != prevProto || o.Mode != prevMode {
		if in.ControlPort == nil {
			t.ControlPort = 0 // the tunnel port may move to the other server
		}
	}
	if err := s.finish(&t, &o); err != nil {
		return nil, err
	}
	t.UpdatedAt = time.Now().UTC()
	if err := s.DB.Save(&t).Error; err != nil {
		return nil, err
	}
	s.changed()
	return s.Get(id)
}

// Delete removes a tunnel; one that serves inbounds is refused.
func (s *Service) Delete(id int64) error {
	var t db.Tunnel
	if err := s.DB.First(&t, id).Error; err != nil {
		return ErrNotFound
	}
	var ibs []db.Inbound
	s.DB.Where("tunnel_id = ?", id).Find(&ibs)
	if len(ibs) > 0 {
		return &InUseError{Msg: fmt.Sprintf("the tunnel serves %d inbound(s); take them off the tunnel first", len(ibs)), Inbounds: remarks(ibs)}
	}
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&db.Tunnel{}, id).Error; err != nil {
			return err
		}
		return deleteTraffic(tx, id)
	})
	if err != nil {
		return err
	}
	s.changed()
	return nil
}

// Restart starts both ends of an enabled tunnel again (its processes and
// connections), for example after a network problem on one of the servers.
func (s *Service) Restart(id int64) (*View, error) {
	var t db.Tunnel
	if err := s.DB.First(&t, id).Error; err != nil {
		return nil, ErrNotFound
	}
	if !t.Enabled {
		return nil, verr("enabled", "the tunnel is off; turn it on instead")
	}
	o := loadOptions(&t)
	o.Restarts++
	b, err := json.Marshal(o)
	if err != nil {
		return nil, err
	}
	if err := s.DB.Model(&db.Tunnel{}).Where("id = ?", id).Updates(map[string]any{"options": string(b), "updated_at": time.Now().UTC()}).Error; err != nil {
		return nil, err
	}
	s.changed()
	return s.Get(id)
}

// NodeInUse rejects deleting a node that is an end of a tunnel.
func (s *Service) NodeInUse(nodeID int64) error {
	var ts []db.Tunnel
	s.DB.Where("entry_node_id = ? OR exit_node_id = ?", nodeID, nodeID).Order("id").Find(&ts)
	if len(ts) == 0 {
		return nil
	}
	names := make([]string, 0, len(ts))
	for _, t := range ts {
		names = append(names, t.Name)
	}
	return &InUseError{Msg: fmt.Sprintf("the node is an end of tunnel(s) %s; delete or move them first", strings.Join(names, ", "))}
}

// Address is how the other end reaches server srv of tunnel t.
func (s *Service) Address(t *db.Tunnel, srv int64) string {
	if srv == t.EntryNodeID && t.EntryAddress != "" {
		return t.EntryAddress
	}
	if srv == t.ExitNodeID && t.ExitAddress != "" {
		return t.ExitAddress
	}
	return s.ServerAddress(srv)
}

// ServerAddress is a server's public address ("" = unknown).
func (s *Service) ServerAddress(srv int64) string {
	if srv == 0 {
		if s.MainAddress != nil {
			return s.MainAddress()
		}
		return ""
	}
	var n db.Node
	if s.DB.Select("id", "address").First(&n, srv).Error != nil {
		return ""
	}
	return n.Address
}

// Sides returns what server srv runs (enabled tunnels with srv as an end;
// a disabled node runs none).
func (s *Service) Sides(srv int64) ([]tunnel.Side, error) {
	if srv != 0 {
		var n db.Node
		if err := s.DB.Select("id", "enabled").First(&n, srv).Error; err != nil || !n.Enabled {
			return []tunnel.Side{}, nil
		}
	}
	var ts []db.Tunnel
	if err := s.DB.Where("enabled = ? AND (entry_node_id = ? OR exit_node_id = ?)", true, srv, srv).Order("id").Find(&ts).Error; err != nil {
		return nil, err
	}
	out := []tunnel.Side{}
	// An agent that does not know a protocol would refuse the whole list.
	more := true
	if srv != 0 && s.NodeCaps != nil {
		caps, known := s.NodeCaps(srv)
		more = known && has(caps, tunnel.CapTunnelMore)
	}
	for i := range ts {
		t := &ts[i]
		if tunnel.IsMore(t.Protocol) && !more {
			continue
		}
		// Both ends must be usable, else neither runs.
		other := t.ExitNodeID
		if srv == t.ExitNodeID {
			other = t.EntryNodeID
		}
		if other != 0 {
			var n db.Node
			if s.DB.Select("id", "enabled").First(&n, other).Error != nil || !n.Enabled {
				continue
			}
		}
		fs := loadForwards(t)
		auto, _ := s.autoForwards(t)
		side := tunnel.Side{ID: t.ID, Name: t.Name, Protocol: t.Protocol, ControlPort: t.ControlPort, ProbePort: t.ProbePort,
			Forwards: append(fs, auto...), Options: loadOptions(t)}
		if srv == t.EntryNodeID {
			side.Role, side.Peer = tunnel.RoleEntry, s.Address(t, t.ExitNodeID)
		} else {
			side.Role, side.Peer = tunnel.RoleExit, s.Address(t, t.EntryNodeID)
		}
		side.Self = s.Address(t, srv)
		out = append(out, side)
	}
	return out, nil
}

// Port is one port a tunnel holds on a server.
type Port struct {
	Tunnel string
	ID     int64
	Port   int
	// InboundID: the port is the entry port of this inbound.
	InboundID int64
}

// Ports lists the ports tunnels hold on server srv (all tunnels, enabled or
// not, so switching one on never fails on a port).
func (s *Service) Ports(srv int64) []Port {
	var ts []db.Tunnel
	s.DB.Where("entry_node_id = ? OR exit_node_id = ?", srv, srv).Order("id").Find(&ts)
	var out []Port
	for i := range ts {
		t := &ts[i]
		role := tunnel.RoleExit
		if t.EntryNodeID == srv {
			role = tunnel.RoleEntry
		}
		o := loadOptions(t)
		auto, _ := s.autoForwards(t)
		byPort := map[int]int64{}
		for _, f := range auto {
			byPort[f.Listen] = f.InboundID
		}
		for _, p := range uniq(tunnel.ListensOn(t.Protocol, role, o.Mode, t.ControlPort, t.ProbePort, append(loadForwards(t), auto...))) {
			ib := int64(0)
			if role == tunnel.RoleEntry {
				ib = byPort[p]
			}
			out = append(out, Port{Tunnel: t.Name, ID: t.ID, Port: p, InboundID: ib})
		}
	}
	return out
}

// PortHolder returns the conflict when port is taken on server srv by
// anything but tunnel selfTunnel (and, for an inbound's entry port, the
// inbound selfInbound itself): reserved ports, a node's agent port,
// inbounds running there, other tunnels.
func (s *Service) PortHolder(srv int64, port int, selfTunnel, selfInbound int64) *inbounds.ConflictError {
	ce := func(other, kind string) *inbounds.ConflictError {
		e := &inbounds.ConflictError{Field: "port", Other: other, OtherKind: kind, Port: port}
		if srv == 0 {
			e.Server = "main"
			e.Msg = fmt.Sprintf("Port %d is already used on the main server", port)
		} else {
			e.Server, e.NodeID, e.NodeName = "node", srv, s.serverName(srv)
			e.Msg = fmt.Sprintf("Port %d is already used on node %s", port, e.NodeName)
		}
		if other != "" {
			e.Msg += fmt.Sprintf(" (%s %q)", kind, other)
		}
		return e
	}
	if srv == 0 && s.ReservedPorts != nil {
		for _, p := range s.ReservedPorts() {
			if p == port {
				return ce("", "")
			}
		}
	}
	if srv != 0 {
		var n db.Node
		if s.DB.Select("id", "api_port").First(&n, srv).Error == nil && n.APIPort == port {
			return ce("", "")
		}
	}
	var rows []db.Inbound
	s.DB.Select("id", "remark", "port", "protocol", "serve_main").Where("port = ? AND protocol <> ? AND id <> ?", port, inbounds.TUN, selfInbound).Order("id").Find(&rows)
	placed := inbounds.Placements(s.DB)
	for _, o := range rows {
		ns := placed[o.ID]
		on := false
		if srv == 0 {
			on = o.ServeMain || len(ns) == 0
		} else {
			for _, id := range ns {
				on = on || id == srv
			}
		}
		if on {
			return ce(o.Remark, "inbound")
		}
	}
	return s.TunnelHolder(srv, port, selfTunnel, selfInbound)
}

// TunnelHolder is PortHolder for the tunnels' ports only.
func (s *Service) TunnelHolder(srv int64, port int, selfTunnel, selfInbound int64) *inbounds.ConflictError {
	for _, p := range s.Ports(srv) {
		if p.Port != port {
			continue
		}
		if p.InboundID != 0 && p.InboundID == selfInbound {
			continue // the inbound's own entry port
		}
		if p.ID == selfTunnel && p.InboundID == 0 {
			continue // the tunnel's own ports, while it is edited
		}
		e := &inbounds.ConflictError{Field: "port", Port: port, Other: p.Tunnel, OtherKind: "tunnel"}
		if p.InboundID != 0 {
			var ib db.Inbound
			s.DB.Select("id", "remark").First(&ib, p.InboundID)
			e.Other, e.OtherKind = ib.Remark, "inbound"
		}
		if srv == 0 {
			e.Server = "main"
			e.Msg = fmt.Sprintf("Port %d is already used on the main server (%s %q)", port, e.OtherKind, e.Other)
		} else {
			e.Server, e.NodeID, e.NodeName = "node", srv, s.serverName(srv)
			e.Msg = fmt.Sprintf("Port %d is already used on node %s (%s %q)", port, e.NodeName, e.OtherKind, e.Other)
		}
		return e
	}
	return nil
}

// Info describes a tunnel for the inbound checks.
func (s *Service) Info(id int64) (inbounds.TunnelInfo, error) {
	var t db.Tunnel
	if err := s.DB.First(&t, id).Error; err != nil {
		return inbounds.TunnelInfo{}, ErrNotFound
	}
	o := loadOptions(&t)
	return inbounds.TunnelInfo{ID: t.ID, Name: t.Name, Entry: t.EntryNodeID, Exit: t.ExitNodeID,
		Carries:  func(l4 string) bool { return tunnel.Supports(t.Protocol, o.Transport, l4) },
		Protocol: t.Protocol, Transport: o.Transport}, nil
}

// CheckInboundPort is asked by the inbound service for an inbound's entry
// port through a tunnel.
func (s *Service) CheckInboundPort(tunnelID, inboundID int64, port int, l4 []string) error {
	var t db.Tunnel
	if err := s.DB.First(&t, tunnelID).Error; err != nil {
		return ErrNotFound
	}
	o := loadOptions(&t)
	if port == t.ProbePort || (port == t.ControlPort && tunnel.ControlOn(t.Protocol, o.Mode) == tunnel.RoleEntry) {
		return &inbounds.ConflictError{Field: "tunnel_port", Other: t.Name, OtherKind: "tunnel", Port: port,
			Msg: fmt.Sprintf("Port %d is the tunnel's own port", port), Server: serverKind(t.EntryNodeID), NodeID: t.EntryNodeID, NodeName: s.serverName(t.EntryNodeID)}
	}
	for _, f := range loadForwards(&t) {
		if f.Listen == port {
			return &inbounds.ConflictError{Field: "tunnel_port", Other: t.Name, OtherKind: "tunnel", Port: port,
				Msg: fmt.Sprintf("Port %d is already forwarded by tunnel %q", port, t.Name), Server: serverKind(t.EntryNodeID), NodeID: t.EntryNodeID, NodeName: s.serverName(t.EntryNodeID)}
		}
	}
	if ce := s.PortHolder(t.EntryNodeID, port, t.ID, inboundID); ce != nil {
		ce.Field = "tunnel_port"
		return ce
	}
	return nil
}

func serverKind(id int64) string {
	if id == 0 {
		return "main"
	}
	return "node"
}

// Targets are the client-facing addresses of the inbounds served through a
// tunnel: the entry server's address and the entry port.
func Targets(gdb *gorm.DB, ids []int64) map[int64]inbounds.TunnelTarget {
	out := map[int64]inbounds.TunnelTarget{}
	if len(ids) == 0 {
		return out
	}
	var rows []db.Inbound
	gdb.Select("id", "tunnel_id", "tunnel_port").Where("id IN ? AND tunnel_id <> 0", ids).Find(&rows)
	for _, r := range rows {
		var t db.Tunnel
		if gdb.First(&t, r.TunnelID).Error != nil {
			continue
		}
		tt := inbounds.TunnelTarget{Port: r.TunnelPort, Main: t.EntryNodeID == 0, Name: t.Name}
		if t.EntryNodeID != 0 {
			var n db.Node
			if gdb.Select("id", "address").First(&n, t.EntryNodeID).Error == nil {
				tt.Address = n.Address
			}
		}
		out[r.ID] = tt
	}
	return out
}

// Hook connects the inbound service to the tunnels: inbounds served
// through a tunnel, and the tunnels' ports in the inbounds' port checks.
func (s *Service) Hook(ib *inbounds.Service) {
	ib.Tunnel = s.Info
	ib.CheckTunnelPort = s.CheckInboundPort
	ib.TunnelPortHolder = func(server int64, port int, selfInbound int64) *inbounds.ConflictError {
		return s.TunnelHolder(server, port, 0, selfInbound)
	}
}
