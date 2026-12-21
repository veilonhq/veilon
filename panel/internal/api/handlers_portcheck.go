package api

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/veilonhq/veilon/panel/internal/certs"
	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/dnstun"
	"github.com/veilonhq/veilon/panel/internal/inbounds"
	"github.com/veilonhq/veilon/panel/internal/nodes"
	"github.com/veilonhq/veilon/panel/internal/portcheck"
)

// Inbound port check (POST /inbounds/port-check): is the port free on the
// server for the inbound's transports, and can it be reached from the
// internet? The request names only a port and an inbound draft; the panel
// never probes another host, so the endpoint cannot scan anything but the
// panel's own server.
//
//   - Local: the same conflict check saving runs (reserved ports, other
//     inbounds, tunnels, node agent ports), then the sockets of the port
//     (/proc; the program is named when the panel may see it) and a bind
//     test.
//   - Outside, TCP/UDP: while the port is free the panel listens on it for
//     a few seconds (package portcheck). A node agent with the portprobe
//     capability connects to the main server's public address and proves
//     it with a token (TCP and UDP). The web UI can also let the admin's
//     browser try the port (TCP only, GET /inbounds/port-check?id=).
//   - Outside, DNS tunnels: the DNS router answers a random name under the
//     tunnel domain for a few seconds and public resolvers are asked for
//     it, which proves the delegation and UDP 53 from the internet.

type pcLocal struct {
	// State: free, own (the edited inbound's own port), dns_shared (Veilon's
	// DNS router already listens: DNS tunnels share it), stub
	// (systemd-resolved's stub on 127.0.0.53 only: fine), privileged (the
	// panel may not bind it: no test listener), nodes_only (the inbound
	// runs only on nodes: nothing to look at here), tunneled (reached
	// through a tunnel) — and the busy ones: inbound, reserved, tunnel,
	// node_port, process, domain_taken.
	State    string          `json:"state"`
	Other    string          `json:"other,omitempty"`
	Server   string          `json:"server,omitempty"`
	NodeName string          `json:"node_name,omitempty"`
	Process  string          `json:"process,omitempty"`
	Proto    string          `json:"proto,omitempty"`
	Holders  []dnstun.Holder `json:"holders"`
	Detail   string          `json:"detail,omitempty"`
}

type pcNode struct {
	Name  string `json:"name"`
	TCP   string `json:"tcp,omitempty"`
	UDP   string `json:"udp,omitempty"`
	Error string `json:"error,omitempty"`
}

type pcExternal struct {
	// TCP/UDP: open, closed, untested, pending (the browser is trying) or
	// "" (the inbound does not use it).
	TCP     string   `json:"tcp"`
	UDP     string   `json:"udp"`
	Methods []string `json:"methods"`
	Nodes   []pcNode `json:"nodes"`
	// Browser: pending, reached, not_reached or "" (not asked).
	Browser string `json:"browser,omitempty"`
	// Host is the address the node probers dialed.
	Host string `json:"host,omitempty"`
}

type pcDNS struct {
	Domain string `json:"domain"`
	NSHost string `json:"ns_host"`
	// Result: open (a public resolver got the server's answer over UDP:
	// delegation and UDP 53 work), tcp_only (answered only after a resolver
	// fell back to TCP: UDP 53 is blocked, TCP 53 works), records (the records are wrong), blocked (records
	// right, but no query reached the server: UDP 53 is closed), answer_lost
	// (queries arrived, answers did not get back), not_53 (resolvers only
	// use port 53), no_domain, unavailable or error.
	Result    string                  `json:"result"`
	RecordsOK bool                    `json:"records_ok"`
	Records   []dnstun.CheckItem      `json:"records"`
	Resolvers []dnstun.ResolverAnswer `json:"resolvers"`
	// Arrived counts the probe queries that reached this server, ArrivedUDP
	// and ArrivedTCP by transport (resolvers retry over TCP when UDP gets
	// no answer).
	Arrived    int    `json:"arrived"`
	ArrivedUDP int    `json:"arrived_udp"`
	ArrivedTCP int    `json:"arrived_tcp"`
	Error      string `json:"error,omitempty"`
}

type pcProbe struct {
	ID    string `json:"id"`
	Token string `json:"token"`
	Port  int    `json:"port"`
	// Path is what the browser fetches on the port (any host name of the
	// panel): /veilon-port-check/<token>.
	Path    string `json:"path"`
	Expires int    `json:"expires_in"`
}

type portCheckResp struct {
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
	TCP      bool   `json:"tcp"`
	UDP      bool   `json:"udp"`
	// Status: open (green), partial (some transport reachable, the rest
	// not verifiable), local_only (free here, nothing could test it from
	// outside), pending (the browser test is running), busy or blocked
	// (red).
	Status   string     `json:"status"`
	Local    pcLocal    `json:"local"`
	External pcExternal `json:"external"`
	DNS      *pcDNS     `json:"dns,omitempty"`
	Probe    *pcProbe   `json:"probe,omitempty"`
	// Hints are codes the UI explains: free_port, firewall, ufw,
	// browser_network, udp_unverified, no_prober, own_port, privileged,
	// dns_domain, dns_records, dns_port, dns_stub, dns_stub_ok, nodes_only,
	// tunneled.
	Hints []string `json:"hints"`
}

type portCheckReq struct {
	inbounds.View
	// InboundID is the inbound being edited (its own port is fine).
	InboundID int64 `json:"inbound_id"`
	// Browser: the caller will let the admin's browser try the port and
	// then read the result with GET /inbounds/port-check?id=.
	Browser bool `json:"browser"`
}

// portChecks holds the probe registry and the checks waiting for the
// browser.
type portChecks struct {
	reg     portcheck.Registry
	mu      sync.Mutex
	pending map[string]*pendingCheck
	// main address cache (detected public IP).
	hostAt time.Time
	host   string
}

type pendingCheck struct {
	resp  *portCheckResp
	probe *portcheck.Probe
}

var busyStates = map[string]bool{"inbound": true, "reserved": true, "tunnel": true, "node_port": true, "process": true, "domain_taken": true}

// DNSResolverPort is the only port public resolvers send queries to (tests
// change it).
var DNSResolverPort = 53

// PortCheckTTL is how long a probe listener waits for the browser.
var PortCheckTTL = 20 * time.Second

func (s *Server) pcs() *portChecks {
	s.pcOnce.Do(func() { s.pc = &portChecks{pending: map[string]*pendingCheck{}} })
	return s.pc
}

func (s *Server) portCheck(w http.ResponseWriter, r *http.Request, a *db.Admin) {
	var req portCheckReq
	if !decode(w, r, &req) {
		return
	}
	v := req.View
	v.ID = req.InboundID
	v.Protocol = strings.TrimSpace(v.Protocol)
	if !inbounds.HasPort(v.Protocol) {
		writeErr(w, 400, "invalid", "this protocol has no port")
		return
	}
	if v.Port < 1 || v.Port > 65535 {
		writeErr(w, 400, "invalid", "port must be 1-65535")
		return
	}
	if v.ID > 0 {
		var n int64
		s.DB.Model(&db.Inbound{}).Where("id = ?", v.ID).Count(&n)
		if n == 0 {
			writeErr(w, 404, "not_found", "inbound not found")
			return
		}
	}
	pc := s.pcs()
	if err := pc.reg.Allow(a.ID); err != nil {
		writeErr(w, 429, "rate_limited", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	resp := s.runPortCheck(ctx, &v, a, s.clientIP(r), req.Browser)
	writeJSON(w, 200, resp)
}

// portCheckResult finishes a check that waited for the browser.
func (s *Server) portCheckResult(w http.ResponseWriter, r *http.Request, a *db.Admin) {
	id := r.URL.Query().Get("id")
	pc := s.pcs()
	pc.mu.Lock()
	pend := pc.pending[id]
	if pend != nil && pend.probe.AdminID != a.ID {
		pend = nil
	}
	if pend != nil {
		delete(pc.pending, id)
	}
	pc.mu.Unlock()
	if pend == nil {
		writeErr(w, 404, "not_found", "no such port check (it ends after a few seconds)")
		return
	}
	p := pend.probe
	pc.reg.Take(id, a.ID)
	// The browser's request may still be on its way.
	end := time.Now().Add(1500 * time.Millisecond)
	for !p.Reached("tcp", true) && time.Now().Before(end) && !p.Closed() {
		time.Sleep(50 * time.Millisecond)
	}
	reached := p.Reached("tcp", true)
	p.Close()
	resp := pend.resp
	resp.Probe = nil
	if reached {
		resp.External.Browser = "reached"
		resp.External.TCP = "open"
	} else {
		resp.External.Browser = "not_reached"
		resp.External.TCP = "closed"
		resp.Hints = appendHint(resp.Hints, "browser_network")
	}
	finishPortCheck(resp)
	writeJSON(w, 200, resp)
}

func appendHint(h []string, add ...string) []string {
	for _, a := range add {
		dup := false
		for _, x := range h {
			if x == a {
				dup = true
			}
		}
		if !dup {
			h = append(h, a)
		}
	}
	return h
}

func (s *Server) runPortCheck(ctx context.Context, v *inbounds.View, a *db.Admin, adminIP string, browser bool) *portCheckResp {
	tcp, udp := inbounds.Transports(v)
	resp := &portCheckResp{Port: v.Port, Protocol: v.Protocol, TCP: tcp, UDP: udp, Hints: []string{},
		Local: pcLocal{Holders: []dnstun.Holder{}}, External: pcExternal{Methods: []string{}, Nodes: []pcNode{}}}
	if tcp {
		resp.External.TCP = "untested"
	}
	if udp {
		resp.External.UDP = "untested"
	}
	defer finishPortCheck(resp)
	dns := inbounds.IsDNSTunnel(v.Protocol)

	// 1. What saving would refuse.
	if s.Inbounds != nil {
		var ce *inbounds.ConflictError
		if err := s.Inbounds.PortConflict(v); errors.As(err, &ce) {
			resp.Local.Other, resp.Local.Server, resp.Local.NodeName = ce.Other, ce.Server, ce.NodeName
			switch {
			case ce.OtherKind == "tunnel":
				resp.Local.State = "tunnel"
			case ce.Other != "":
				resp.Local.State = "inbound"
			case ce.Server == "node":
				resp.Local.State = "node_port"
			default:
				resp.Local.State = "reserved"
			}
			resp.Hints = appendHint(resp.Hints, "free_port")
			return resp
		}
	}
	if v.TunnelID > 0 {
		resp.Local.State = "tunneled"
		resp.Hints = appendHint(resp.Hints, "tunneled")
		return resp
	}
	if !inbounds.OnMainServer(v.ServeMain, v.NodeIDs) {
		resp.Local.State = "nodes_only"
		resp.Hints = appendHint(resp.Hints, "nodes_only")
		return resp
	}
	own := false
	if v.ID > 0 {
		var prev db.Inbound
		if s.DB.First(&prev, v.ID).Error == nil && prev.Port == v.Port {
			own = prev.Enabled && inbounds.OnMainServer(prev.ServeMain, inbounds.Placements(s.DB)[prev.ID])
		}
	}
	if dns {
		s.dnsPortCheck(ctx, v, resp, own)
		return resp
	}

	// 2. The sockets on this server.
	if own {
		resp.Local.State = "own"
		resp.Hints = appendHint(resp.Hints, "own_port")
		resp.Local.Holders = portHolders(v.Port, tcp, udp)
		s.nodeProbe(ctx, resp, nil, tcp, false)
		return resp
	}
	resp.Local.Holders = portHolders(v.Port, tcp, udp)
	probe, err := s.pcs().reg.Open(v.Port, portcheck.Options{TCP: tcp, UDP: udp, AdminID: a.ID, AdminIP: adminIP,
		TLS: s.panelTLS(), Listen: listenHost(v.Listen)})
	var be *portcheck.BindError
	switch {
	case errors.As(err, &be) && be.Denied():
		resp.Local.State, resp.Local.Proto = "privileged", be.Proto
		resp.Hints = appendHint(resp.Hints, "privileged")
		if len(resp.Local.Holders) > 0 {
			markProcess(resp, be.Proto)
		}
		return resp
	case errors.As(err, &be):
		markProcess(resp, be.Proto)
		if resp.Local.Detail == "" {
			resp.Local.Detail = be.Err.Error()
		}
		return resp
	case err != nil:
		resp.Local.State = "free"
		resp.Local.Detail = err.Error() // too many checks at once: local result only
		resp.Hints = appendHint(resp.Hints, "no_prober")
		return resp
	}
	resp.Local.State = "free"
	keep := false
	defer func() {
		if !keep {
			probe.Close()
			s.pcs().reg.Take(probe.ID, a.ID)
		}
	}()
	s.nodeProbe(ctx, resp, probe, tcp, udp)
	if browser && tcp && resp.External.TCP != "open" {
		keep = true
		resp.External.TCP, resp.External.Browser = "pending", "pending"
		resp.External.Methods = append(resp.External.Methods, "browser")
		resp.Probe = &pcProbe{ID: probe.ID, Token: probe.Token, Port: v.Port, Path: "/veilon-port-check/" + probe.Token,
			Expires: int(PortCheckTTL / time.Second)}
		pc := s.pcs()
		pc.mu.Lock()
		for id, pend := range pc.pending {
			if pend.probe.Closed() {
				delete(pc.pending, id)
			}
		}
		pc.pending[probe.ID] = &pendingCheck{resp: resp, probe: probe}
		pc.mu.Unlock()
		time.AfterFunc(PortCheckTTL, probe.Close)
	}
	return resp
}

func listenHost(l string) string {
	l = strings.TrimSpace(l)
	if ip := net.ParseIP(l); ip != nil && !ip.IsUnspecified() {
		return ip.String()
	}
	return ""
}

// portHolders lists the sockets on port for the transports in use.
func portHolders(port int, tcp, udp bool) []dnstun.Holder {
	out := []dnstun.Holder{}
	for _, h := range dnstun.Holders(port) {
		if h.Proto == "tcp" && tcp || h.Proto == "udp" && udp {
			out = append(out, h)
		}
	}
	return out
}

// markProcess: another program holds the port.
func markProcess(resp *portCheckResp, proto string) {
	resp.Local.State, resp.Local.Proto = "process", proto
	for _, h := range resp.Local.Holders {
		if h.Process != "" && (proto == "" || h.Proto == proto) {
			resp.Local.Process = h.Process
			break
		}
	}
	resp.Hints = appendHint(resp.Hints, "free_port")
}

// panelTLS is the panel's own certificate for the browser probe (nil when
// the panel serves plain HTTP).
func (s *Server) panelTLS() *tls.Config {
	st := s.Settings()
	if st.PanelCertID == nil || s.Certs == nil {
		return nil
	}
	id := *st.PanelCertID
	if _, err := s.Certs.Certificate(id); err != nil {
		return nil
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		return s.Certs.Certificate(id)
	}}
}

// mainHost is the main server's public address for node probers: the
// server address setting, else the panel domain, else the detected public
// IP (kept for 10 minutes).
func (s *Server) mainHost(ctx context.Context) string {
	st := s.Settings()
	if st.ServerAddress != "" {
		return st.ServerAddress
	}
	if st.PanelDomain != "" {
		return st.PanelDomain
	}
	pc := s.pcs()
	pc.mu.Lock()
	if pc.host != "" && time.Since(pc.hostAt) < 10*time.Minute {
		h := pc.host
		pc.mu.Unlock()
		return h
	}
	pc.mu.Unlock()
	c, cancel := context.WithTimeout(ctx, 8*time.Second)
	det := certs.DetectPublicIP(c)
	cancel()
	h := det.IPv4
	if h == "" {
		h = det.IPv6
	}
	if h != "" {
		pc.mu.Lock()
		pc.host, pc.hostAt = h, time.Now()
		pc.mu.Unlock()
	}
	return h
}

// NodePortProber probes the main server from nodes (tests replace it).
type NodePortProber interface {
	PortProbers() []db.Node
	PortProbe(ctx context.Context, n *db.Node, req nodes.PortProbeRequest) (nodes.PortProbeReply, error)
}

func (s *Server) prober() NodePortProber {
	if s.PortProber != nil {
		return s.PortProber
	}
	if s.Nodes != nil && s.Nodes.Manager != nil {
		return s.Nodes.Manager
	}
	return nil
}

// nodeProbe lets up to two nodes reach the port. With a probe listener a
// node proves it with the token; on the inbound's own port (no listener)
// a TCP connection is the proof and UDP stays unverified.
func (s *Server) nodeProbe(ctx context.Context, resp *portCheckResp, probe *portcheck.Probe, tcp, udp bool) {
	pr := s.prober()
	if pr == nil {
		resp.Hints = appendHint(resp.Hints, "no_prober")
		return
	}
	ns := pr.PortProbers()
	if len(ns) > 2 {
		ns = ns[:2]
	}
	if len(ns) == 0 {
		resp.Hints = appendHint(resp.Hints, "no_prober")
		return
	}
	host := s.mainHost(ctx)
	if host == "" {
		resp.Hints = appendHint(resp.Hints, "no_prober")
		return
	}
	resp.External.Host = host
	resp.External.Methods = append(resp.External.Methods, "node")
	token := "-"
	if probe != nil {
		token = probe.Token
	}
	results := make([]pcNode, len(ns))
	var wg sync.WaitGroup
	for i := range ns {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			n := ns[i]
			out := pcNode{Name: n.Name}
			for _, proto := range []string{"tcp", "udp"} {
				if proto == "tcp" && !tcp || proto == "udp" && !udp {
					continue
				}
				c, cancel := context.WithTimeout(ctx, 10*time.Second)
				rep, err := pr.PortProbe(c, &n, nodes.PortProbeRequest{Host: host, Port: resp.Port, Proto: proto, Token: token})
				cancel()
				res := "closed"
				switch {
				case err != nil:
					res, out.Error = "untested", err.Error()
				case probe != nil && (rep.Answered || probe.WaitReached(proto, 500*time.Millisecond)):
					res = "open"
				case probe == nil && proto == "tcp" && rep.Connected:
					res = "open" // the inbound itself accepted the connection
				case probe == nil && proto == "udp":
					res = "untested" // nothing on the inbound answers a probe datagram
				}
				if proto == "tcp" {
					out.TCP = res
				} else {
					out.UDP = res
				}
			}
			results[i] = out
		}(i)
	}
	wg.Wait()
	resp.External.Nodes = results
	merge := func(cur string, get func(pcNode) string) string {
		if cur == "" {
			return ""
		}
		seen := map[string]bool{}
		for _, r := range results {
			seen[get(r)] = true
		}
		switch {
		case seen["open"]:
			return "open"
		case seen["closed"]:
			return "closed"
		}
		return cur
	}
	resp.External.TCP = merge(resp.External.TCP, func(r pcNode) string { return r.TCP })
	resp.External.UDP = merge(resp.External.UDP, func(r pcNode) string { return r.UDP })
}

// dnsPortCheck: the DNS router's port and the end-to-end resolver test.
func (s *Server) dnsPortCheck(ctx context.Context, v *inbounds.View, resp *portCheckResp, own bool) {
	listening := s.DNSHub != nil && s.DNSHub.Listening(v.Port)
	st := dnstun.Probe(v.Port, listening)
	resp.Local.Holders = st.Holders
	d := &pcDNS{Records: []dnstun.CheckItem{}, Resolvers: []dnstun.ResolverAnswer{}}
	resp.DNS = d
	switch st.State {
	case "veilon":
		resp.Local.State = "dns_shared"
		if own {
			resp.Local.State = "own"
		}
	case "stub":
		resp.Local.State = "stub"
		resp.Hints = appendHint(resp.Hints, "dns_stub_ok")
	case "busy":
		markProcess(resp, "")
		for _, h := range st.Holders {
			if strings.HasPrefix(h.Process, "systemd-resolve") {
				resp.Hints = appendHint(resp.Hints, "dns_stub")
			}
		}
	default:
		resp.Local.State = "free"
	}
	domain := v.Settings.Domain
	if strings.TrimSpace(domain) == "" {
		d.Result = "no_domain"
		resp.Hints = appendHint(resp.Hints, "dns_domain")
		return
	}
	t, err := s.dnsTarget(ctx, domain, v.Settings.NSHost, "", "")
	if err != nil {
		d.Result, d.Error = "error", err.Error()
		return
	}
	d.Domain, d.NSHost = t.Domain, t.NSHost
	s.dnsRecordsFor(t, v.ID)
	if t.Conflict != nil && !busyStates[resp.Local.State] {
		resp.Local.State, resp.Local.Other = "domain_taken", t.Conflict.Remark
		resp.Hints = appendHint(resp.Hints, "free_port")
	}
	if busyStates[resp.Local.State] {
		return
	}
	if v.Port != DNSResolverPort {
		d.Result = "not_53"
		resp.Hints = appendHint(resp.Hints, "dns_port")
		return
	}
	if s.DNSHub == nil {
		d.Result = "unavailable"
		return
	}
	name, token := dnstun.ProbeName(t.Domain)
	stop, hits, err := s.DNSHub.StartProbe(v.Port, name, dnstun.ProbeTXTPrefix+token)
	if err != nil {
		d.Result, d.Error = "error", err.Error()
		markProcess(resp, "udp")
		resp.Local.Detail = err.Error()
		return
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		d.Records = dnstun.Check(ctx, dnstun.CheckInput{Domain: t.Domain, NSHost: t.NSHost, IPv4: t.IPv4, IPv6: t.IPv6})
	}()
	d.Resolvers = dnstun.ProbeResolvers(ctx, name, token)
	wg.Wait()
	d.ArrivedUDP, d.ArrivedTCP = hits()
	d.Arrived = d.ArrivedUDP + d.ArrivedTCP
	stop()
	d.RecordsOK = len(d.Records) > 0
	for _, it := range d.Records {
		d.RecordsOK = d.RecordsOK && it.OK
	}
	resp.External.Methods = append(resp.External.Methods, "dns")
	classifyDNS(resp)
}

// classifyDNS reads the resolver test: a resolver that got the token
// proves delegation and UDP 53; otherwise wrong records explain it when no
// query arrived, and right records with no query arriving mean the port is
// blocked on the way in.
func classifyDNS(resp *portCheckResp) {
	d := resp.DNS
	ok := false
	for _, r := range d.Resolvers {
		ok = ok || r.OK
	}
	switch {
	case ok && d.ArrivedUDP > 0:
		d.Result = "open"
		resp.External.UDP = "open"
	case ok:
		// Answered only after the resolver fell back to TCP: UDP 53 does
		// not get through, TCP 53 does.
		d.Result = "tcp_only"
		resp.External.UDP, resp.External.TCP = "closed", "open"
		resp.Hints = appendHint(resp.Hints, "firewall", "ufw")
	case !d.RecordsOK && d.Arrived == 0:
		d.Result = "records"
		resp.Hints = appendHint(resp.Hints, "dns_records")
	case d.Arrived == 0:
		d.Result = "blocked"
		resp.External.UDP = "closed"
		resp.Hints = appendHint(resp.Hints, "firewall", "ufw")
	default:
		d.Result = "answer_lost"
		resp.External.UDP = "closed"
		resp.Hints = appendHint(resp.Hints, "firewall")
	}
}

// finishPortCheck sets the overall status (and the firewall hints).
func finishPortCheck(r *portCheckResp) {
	if busyStates[r.Local.State] {
		r.Status = "busy"
		return
	}
	if r.DNS != nil {
		switch r.DNS.Result {
		case "open":
			r.Status = "open"
		case "tcp_only":
			r.Status = "partial"
		case "records", "blocked", "answer_lost":
			r.Status = "blocked"
		default:
			r.Status = "local_only"
		}
		return
	}
	var vals []string
	if r.TCP {
		vals = append(vals, r.External.TCP)
	}
	if r.UDP {
		vals = append(vals, r.External.UDP)
	}
	has := map[string]bool{}
	for _, v := range vals {
		has[v] = true
	}
	switch {
	case has["closed"]:
		r.Status = "blocked"
		r.Hints = appendHint(r.Hints, "firewall", "ufw")
	case has["pending"]:
		r.Status = "pending"
	case has["open"] && !has["untested"]:
		r.Status = "open"
	case has["open"]:
		r.Status = "partial"
	default:
		r.Status = "local_only"
	}
	if r.UDP && r.External.UDP == "untested" && !busyStates[r.Local.State] {
		r.Hints = appendHint(r.Hints, "udp_unverified")
	}
	if r.Status == "open" {
		// Reached from outside: "no node to test with" is no longer news.
		r.Hints = dropHint(r.Hints, "no_prober")
	}
}

func dropHint(h []string, x string) []string {
	out := h[:0]
	for _, v := range h {
		if v != x {
			out = append(out, v)
		}
	}
	return out
}
