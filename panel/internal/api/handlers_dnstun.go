package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/veilonhq/veilon/panel/internal/audit"
	"github.com/veilonhq/veilon/panel/internal/certs"
	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/dnstun"
	"github.com/veilonhq/veilon/panel/internal/inbounds"
)

// DNS tunnel setup helpers: the records to add, a live check through
// public resolvers, and the DNS port on this server.

type dnsRecordsResp struct {
	Domain  string          `json:"domain"`
	NSHost  string          `json:"ns_host"`
	IPv4    string          `json:"ipv4"`
	IPv6    string          `json:"ipv6"`
	Records []dnstun.Record `json:"records"`
	// Zone is the domain whose DNS the records are added in (the tunnel
	// domain's parent).
	Zone string `json:"zone"`
	// Others are the other DNS tunnel inbounds (inbound_id is left out).
	Others []dnsOther `json:"others"`
	// Conflict is the other inbound whose tunnel domain overlaps this one;
	// Suggest is then a short free subdomain to use instead (it needs its
	// own NS record pointing at the same NS host; the A record is shared).
	Conflict *dnsOther `json:"conflict,omitempty"`
	Suggest  string    `json:"suggest,omitempty"`
}

type dnsOther struct {
	ID     int64  `json:"id"`
	Remark string `json:"remark"`
	Domain string `json:"domain"`
	NSHost string `json:"ns_host"`
}

// dnsRecordsFor fills the records, the zone, the other DNS tunnels, a
// conflict with one of them and a free subdomain to suggest. Records the
// NS host already needs for another inbound are marked Shared.
func (s *Server) dnsRecordsFor(t *dnsRecordsResp, self int64) {
	t.Records = dnstun.Records(t.Domain, t.NSHost, t.IPv4, t.IPv6)
	t.Zone = inbounds.ParentDomain(t.Domain)
	t.Others = []dnsOther{}
	var rows []db.Inbound
	s.DB.Where("id <> ? AND protocol IN ?", self, []string{inbounds.DNSTT, inbounds.NoizDNS, inbounds.Slipstream, inbounds.VayDNS}).Order("id").Find(&rows)
	taken := []string{}
	for i := range rows {
		v := inbounds.FromModel(&rows[i])
		if v.Settings.Domain == "" {
			continue
		}
		o := dnsOther{ID: v.ID, Remark: v.Remark, Domain: v.Settings.Domain, NSHost: v.Settings.NSHost}
		t.Others = append(t.Others, o)
		taken = append(taken, o.Domain)
		if t.Conflict == nil && (inbounds.InDomain(t.Domain, o.Domain) || inbounds.InDomain(o.Domain, t.Domain)) {
			c := o
			t.Conflict = &c
		}
		if o.NSHost == t.NSHost {
			for j := range t.Records {
				if t.Records[j].Type != "NS" && t.Records[j].Shared == "" {
					t.Records[j].Shared = o.Remark
				}
			}
		}
	}
	if t.Conflict != nil {
		t.Suggest = inbounds.SuggestDNSDomain(t.Zone, taken, t.NSHost)
	}
}

// dnsTunnelTarget reads domain, ns_host, ipv4 and ipv6 from the query;
// the name-server host defaults to the suggestion and the addresses to
// the server's own public ones.
func (s *Server) dnsTunnelTarget(w http.ResponseWriter, r *http.Request) (*dnsRecordsResp, bool) {
	q := r.URL.Query()
	out, err := s.dnsTarget(r.Context(), q.Get("domain"), q.Get("ns_host"), q.Get("ipv4"), q.Get("ipv6"))
	if err != nil {
		writeErr(w, 400, "invalid", err.Error())
		return nil, false
	}
	return out, true
}

// dnsTarget normalizes a tunnel domain and its name-server host (default:
// the suggestion) and fills the addresses (default: the server's own
// public ones). The port check uses it too.
func (s *Server) dnsTarget(ctx context.Context, domain, nsHost, ipv4, ipv6 string) (*dnsRecordsResp, error) {
	d := inbounds.NormalizeDomain(domain)
	if d == "" || inbounds.ParentDomain(d) == "" {
		return nil, errors.New("domain must be a subdomain of a domain you own, e.g. t.example.com")
	}
	ns := inbounds.NormalizeDomain(nsHost)
	if ns == "" {
		ns = inbounds.SuggestNSHost(d)
	}
	if inbounds.InDomain(ns, d) {
		return nil, errors.New("ns_host must be outside the tunnel domain")
	}
	out := &dnsRecordsResp{Domain: d, NSHost: ns, IPv4: ipv4, IPv6: ipv6}
	for _, v := range []*string{&out.IPv4, &out.IPv6} {
		if *v != "" {
			if ip := net.ParseIP(*v); ip == nil {
				return nil, errors.New("ipv4/ipv6 must be IP addresses")
			} else {
				*v = ip.String()
			}
		}
	}
	if out.IPv4 == "" && out.IPv6 == "" {
		st := s.Settings()
		if ip := net.ParseIP(st.ServerAddress); ip != nil {
			if ip.To4() != nil {
				out.IPv4 = ip.String()
			} else {
				out.IPv6 = ip.String()
			}
		} else {
			c, cancel := context.WithTimeout(ctx, 10*time.Second)
			det := certs.DetectPublicIP(c)
			cancel()
			out.IPv4, out.IPv6 = det.IPv4, det.IPv6
		}
	}
	return out, nil
}

func (s *Server) dnsTunnelRecords(w http.ResponseWriter, r *http.Request, a *db.Admin) {
	t, ok := s.dnsTunnelTarget(w, r)
	if !ok {
		return
	}
	self, _ := strconv.ParseInt(r.URL.Query().Get("inbound_id"), 10, 64)
	s.dnsRecordsFor(t, self)
	writeJSON(w, 200, t)
}

func (s *Server) dnsTunnelCheck(w http.ResponseWriter, r *http.Request, a *db.Admin) {
	t, ok := s.dnsTunnelTarget(w, r)
	if !ok {
		return
	}
	in := dnstun.CheckInput{Domain: t.Domain, NSHost: t.NSHost, IPv4: t.IPv4, IPv6: t.IPv6}
	if s.DNSHub != nil {
		in.Seen = s.DNSHub.Seen
		in.Listening = s.dnsServes(t.Domain)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	res := dnstun.Check(ctx, in)
	ok = true
	for _, it := range res {
		ok = ok && it.OK
	}
	self, _ := strconv.ParseInt(r.URL.Query().Get("inbound_id"), 10, 64)
	s.dnsRecordsFor(t, self)
	writeJSON(w, 200, map[string]any{"domain": t.Domain, "ns_host": t.NSHost, "ipv4": t.IPv4, "ipv6": t.IPv6,
		"records": t.Records, "zone": t.Zone, "others": t.Others, "conflict": t.Conflict, "suggest": t.Suggest,
		"checks": res, "ok": ok})
}

// dnsServes reports whether an enabled DNS tunnel inbound serves the domain
// and the router listens on its port.
func (s *Server) dnsServes(domain string) bool {
	var rows []db.Inbound
	s.DB.Where("protocol IN ? AND enabled = ?", []string{inbounds.DNSTT, inbounds.NoizDNS, inbounds.Slipstream, inbounds.VayDNS}, true).Find(&rows)
	for i := range rows {
		v := inbounds.FromModel(&rows[i])
		if v.Settings.Domain == domain {
			return s.DNSHub.Listening(v.Port)
		}
	}
	return false
}

func (s *Server) dnsTunnelPort(w http.ResponseWriter, r *http.Request, a *db.Admin) {
	port := inbounds.DNSTunnelDefaultPort
	if p := r.URL.Query().Get("port"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			writeErr(w, 400, "invalid", "port must be 1-65535")
			return
		}
		port = n
	}
	veilon := s.DNSHub != nil && s.DNSHub.Listening(port)
	st := dnstun.Probe(port, veilon)
	resp := map[string]any{"port": st.Port, "state": st.State, "holders": st.Holders, "resolved": st.Resolved, "stub_off": st.StubOff,
		"can_switch": st.CanSwitch, "stub_command": st.StubCommand}
	if s.DNSHub != nil {
		for _, l := range s.DNSHub.Status() {
			if l.Port == port {
				resp["router"] = l
			}
		}
	}
	writeJSON(w, 200, resp)
}

func (s *Server) dnsTunnelStub(w http.ResponseWriter, r *http.Request, a *db.Admin) {
	var body struct {
		Action string `json:"action"` // disable | restore
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Action != "disable" && body.Action != "restore" {
		writeErr(w, 400, "invalid", "action must be disable or restore")
		return
	}
	if err := dnstun.CanSwitchStub(); err != nil {
		writeErr(w, 409, "needs_root", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	var err error
	switch body.Action {
	case "disable":
		err = dnstun.DisableStub(ctx)
	case "restore":
		err = dnstun.RestoreStub(ctx)
	default:
		writeErr(w, 400, "invalid", "action must be disable or restore")
		return
	}
	if errors.Is(err, dnstun.ErrNoResolved) {
		writeErr(w, 409, "no_resolved", err.Error())
		return
	}
	if err != nil {
		writeErr(w, 500, "stub_failed", err.Error())
		return
	}
	audit.Log(s.DB, a, "dns.stub."+body.Action, "", s.clientIP(r))
	// The router may now take the wildcard address.
	if s.OnCoreSettings != nil {
		s.OnCoreSettings()
	}
	s.dnsTunnelPort(w, r, a)
}
