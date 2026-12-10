package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/veilonhq/veilon/panel/internal/audit"
	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/tunnel"
	"github.com/veilonhq/veilon/panel/internal/tunnels"
	"github.com/veilonhq/veilon/panel/internal/users"
)

func (s *Server) tunnelsOK(w http.ResponseWriter) bool {
	if s.Tunnels == nil {
		writeErr(w, http.StatusNotImplemented, "unsupported", "tunnels are not available")
		return false
	}
	return true
}

func writeTunnelErr(w http.ResponseWriter, err error) {
	var ve *tunnels.ValidationError
	var ue *tunnels.InUseError
	switch {
	case errors.Is(err, tunnels.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not_found", err.Error())
	case errors.As(err, &ve):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"code": "validation_error", "message": ve.Msg, "field": ve.Field}})
	case errors.As(err, &ue):
		writeJSON(w, http.StatusConflict, map[string]any{"error": map[string]any{"code": "in_use", "message": ue.Msg, "inbounds": ue.Inbounds}})
	default:
		writeServiceErr(w, err)
	}
}

type tunnelMeta struct {
	Protocols []tunnelProto `json:"protocols"`
}

type tunnelProto struct {
	ID         string          `json:"id"`
	Transports []string        `json:"transports"`
	Version    string          `json:"version"`
	Carries    map[string]bool `json:"-"`
	// UDP lists the transports that carry udp, TCP those that carry tcp.
	TCP []string `json:"tcp"`
	UDP []string `json:"udp"`
	// ControlOn: which server listens on the tunnel port (entry | exit;
	// "" for GOST forward).
	ControlOn map[string]string `json:"control_on"`
}

func (s *Server) tunnelMeta(w http.ResponseWriter, r *http.Request, a *db.Admin) {
	out := tunnelMeta{}
	for _, p := range tunnel.Protocols {
		tp := tunnelProto{ID: p, Transports: tunnel.Transports(p), TCP: []string{}, UDP: []string{}, ControlOn: map[string]string{}}
		if ts := tunnel.ProtocolTools[p]; len(ts) > 0 {
			tp.Version = tunnel.Tools[ts[0]].Version
		}
		for _, tr := range tp.Transports {
			if tunnel.Supports(p, tr, "tcp") {
				tp.TCP = append(tp.TCP, tr)
			}
			if tunnel.Supports(p, tr, "udp") {
				tp.UDP = append(tp.UDP, tr)
			}
		}
		if p == tunnel.GOST {
			tp.ControlOn["relay"] = tunnel.ControlOn(p, "relay")
			tp.ControlOn["forward"] = ""
		} else {
			tp.ControlOn[""] = tunnel.ControlOn(p, "")
		}
		out.Protocols = append(out.Protocols, tp)
	}
	writeJSON(w, 200, out)
}

func (s *Server) listTunnels(w http.ResponseWriter, r *http.Request, a *db.Admin) {
	if !s.tunnelsOK(w) {
		return
	}
	vs, err := s.Tunnels.List()
	if err != nil {
		writeTunnelErr(w, err)
		return
	}
	writeJSON(w, 200, vs)
}

func (s *Server) getTunnel(w http.ResponseWriter, r *http.Request, a *db.Admin) {
	if !s.tunnelsOK(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	v, err := s.Tunnels.Get(id)
	if err != nil {
		writeTunnelErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) createTunnel(w http.ResponseWriter, r *http.Request, a *db.Admin) {
	if !s.tunnelsOK(w) {
		return
	}
	var in tunnels.Input
	if !decode(w, r, &in) {
		return
	}
	v, err := s.Tunnels.Create(in)
	if err != nil {
		writeTunnelErr(w, err)
		return
	}
	audit.Log(s.DB, a, "tunnel.create", v.Name, s.clientIP(r))
	writeJSON(w, 201, v)
}

func (s *Server) updateTunnel(w http.ResponseWriter, r *http.Request, a *db.Admin) {
	if !s.tunnelsOK(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in tunnels.Input
	if !decode(w, r, &in) {
		return
	}
	v, err := s.Tunnels.Update(id, in)
	if err != nil {
		writeTunnelErr(w, err)
		return
	}
	audit.Log(s.DB, a, "tunnel.update", v.Name, s.clientIP(r))
	writeJSON(w, 200, v)
}

func (s *Server) deleteTunnel(w http.ResponseWriter, r *http.Request, a *db.Admin) {
	if !s.tunnelsOK(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	v, err := s.Tunnels.Get(id)
	if err != nil {
		writeTunnelErr(w, err)
		return
	}
	if err := s.Tunnels.Delete(id); err != nil {
		writeTunnelErr(w, err)
		return
	}
	audit.Log(s.DB, a, "tunnel.delete", v.Name, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// restartTunnel is POST /tunnels/{id}/restart: both ends start again.
func (s *Server) restartTunnel(w http.ResponseWriter, r *http.Request, a *db.Admin) {
	if !s.tunnelsOK(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	v, err := s.Tunnels.Restart(id)
	if err != nil {
		writeTunnelErr(w, err)
		return
	}
	audit.Log(s.DB, a, "tunnel.restart", v.Name, s.clientIP(r))
	writeJSON(w, 200, v)
}

// tunnelTraffic is GET /tunnels/{id}/traffic?days=30: the tunnel's traffic
// per day (per hour for days <= 2) in the panel's timezone, counted on its
// entry server.
func (s *Server) tunnelTraffic(w http.ResponseWriter, r *http.Request, a *db.Admin) {
	if !s.tunnelsOK(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	days := 30
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			writeTunnelErr(w, &tunnels.ValidationError{Field: "days", Msg: "days must be a number"})
			return
		}
		days = n
	}
	h, err := s.Tunnels.History(id, days, time.Now(), users.LoadLocation(s.Settings().Timezone))
	if err != nil {
		writeTunnelErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"days": days, "bucket": h.Bucket, "points": h.Points, "up": h.Up, "down": h.Down,
		"forwards": h.Forwards, "total": s.Tunnels.Totals(id)})
}
