package tunnels

import (
	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/inbounds"
	"github.com/veilonhq/veilon/panel/internal/tunnel"
)

// CapTunnelRealIP is the node agent capability for passing the clients'
// real IP through tunnels (Forward.RealIP and the PROXY protocol header).
const CapTunnelRealIP = "tunnel_real_ip"

// Why an inbound served through a tunnel does not see the clients' real IP
// (InboundRef.RealIPWhy). Without it the inbound sees the tunnel's address,
// which the IP guard never counts or bans, so IP limits and the IP log are
// off for it.
const (
	// WhyGOSTForward: GOST forward mode reaches the inbound on the exit's
	// public port, where a PROXY header could be forged by anyone.
	WhyGOSTForward = "gost_forward"
	// WhyUDP: the inbound has no TCP (PROXY protocol is for TCP here).
	WhyUDP = "udp"
	// WhyEngine: the inbound does not run on Xray-core (sing-box,
	// AmneziaWG, MTProto), which is where the header is read.
	WhyEngine = "engine"
	// WhyNoUsers: the inbound has no users (nothing to limit).
	WhyNoUsers = "no_users"
	// WhyAgent: a node at an end of the tunnel runs an agent without
	// real-IP support (or was not reached yet).
	WhyAgent = "agent"
)

// RealIPInfo is a tunnel's real-IP support for the forms.
type RealIPInfo struct {
	// Capable: the protocol (and GOST mode) can pass the real IP.
	Capable bool `json:"capable"`
	// Ready: both ends can (main server, or agents with the capability).
	Ready bool `json:"ready"`
	// NeedsUpdate names the servers whose agent has to be updated first.
	NeedsUpdate []string `json:"needs_update,omitempty"`
}

// serverRealIP reports whether a server (0 = main) can run real-IP
// forwards; known is false while a node was never reached.
func (s *Service) serverRealIP(srv int64) bool {
	if srv == 0 {
		return true
	}
	if s.NodeCaps == nil {
		return false
	}
	caps, known := s.NodeCaps(srv)
	return known && has(caps, CapTunnelRealIP)
}

func (s *Service) realIPInfo(t *db.Tunnel) RealIPInfo {
	o := loadOptions(t)
	info := RealIPInfo{Capable: tunnel.RealIPCapable(t.Protocol, o.Mode)}
	for _, srv := range []int64{t.EntryNodeID, t.ExitNodeID} {
		if !s.serverRealIP(srv) {
			info.NeedsUpdate = append(info.NeedsUpdate, s.serverName(srv))
		}
	}
	info.Ready = info.Capable && len(info.NeedsUpdate) == 0
	return info
}

// InboundRealIP reports whether an inbound served through a tunnel gets
// its clients' real IP, and why not when it does not. The same answer
// decides the entry's forward (Forward.RealIP) and the inbound's
// acceptProxyProtocol on the exit, so the two always match.
func InboundRealIP(protocol, mode string, v *inbounds.View, entryOK, exitOK bool) (bool, string) {
	switch {
	case !tunnel.RealIPCapable(protocol, mode):
		return false, WhyGOSTForward
	case inbounds.Engine(v.Protocol) != inbounds.EngineXray:
		return false, WhyEngine
	case !inbounds.HasUsers(v.Protocol):
		return false, WhyNoUsers
	}
	if tcp, _ := inbounds.Transports(v); !tcp {
		return false, WhyUDP
	}
	if !entryOK || !exitOK {
		return false, WhyAgent
	}
	return true, ""
}

func (s *Service) inboundRealIP(t *db.Tunnel, v *inbounds.View) (bool, string) {
	o := loadOptions(t)
	return InboundRealIP(t.Protocol, o.Mode, v, s.serverRealIP(t.EntryNodeID), s.serverRealIP(t.ExitNodeID))
}

// RealIPInbounds returns the enabled inbounds that get their clients' real
// IP through a tunnel: the exit's Xray accepts the PROXY header on them
// and listens on 127.0.0.1 only (they are reached through the tunnel).
func (s *Service) RealIPInbounds() map[int64]bool {
	out := map[int64]bool{}
	var ts []db.Tunnel
	if err := s.DB.Where("enabled = ?", true).Find(&ts).Error; err != nil {
		return out
	}
	for i := range ts {
		t := &ts[i]
		// A tunnel with a disabled node end does not run.
		if (t.EntryNodeID != 0 && !s.nodeEnabled(t.EntryNodeID)) || (t.ExitNodeID != 0 && !s.nodeEnabled(t.ExitNodeID)) {
			continue
		}
		fs, _ := s.autoForwards(t)
		for _, f := range fs {
			if f.RealIP {
				out[f.InboundID] = true
			}
		}
	}
	return out
}

func (s *Service) nodeEnabled(id int64) bool {
	var n db.Node
	return s.DB.Select("id", "enabled").First(&n, id).Error == nil && n.Enabled
}

// EntryPorts returns the entry ports of inbounds served through tunnels
// that start on server srv (0 = main): the IP guard drops banned client IPs
// there too, since that is where those clients' packets arrive.
func (s *Service) EntryPorts(srv int64) []int {
	var ts []db.Tunnel
	if err := s.DB.Where("enabled = ? AND entry_node_id = ?", true, srv).Find(&ts).Error; err != nil {
		return nil
	}
	var out []int
	for i := range ts {
		fs, _ := s.autoForwards(&ts[i])
		for _, f := range fs {
			if f.RealIP {
				out = append(out, f.Listen)
			}
		}
	}
	return uniq(out)
}

// ServerAddresses lists the addresses of the panel's servers as the
// tunnels know them (main server, nodes, the tunnels' own end addresses):
// host names or IPs, for the IP guard's never-ban list.
func (s *Service) ServerAddresses() []string {
	var out []string
	if s.MainAddress != nil {
		if a := s.MainAddress(); a != "" {
			out = append(out, a)
		}
	}
	var ns []db.Node
	s.DB.Select("id", "address").Find(&ns)
	for _, n := range ns {
		if n.Address != "" {
			out = append(out, n.Address)
		}
	}
	var ts []db.Tunnel
	s.DB.Select("id", "entry_address", "exit_address").Find(&ts)
	for _, t := range ts {
		for _, a := range []string{t.EntryAddress, t.ExitAddress} {
			if a != "" {
				out = append(out, a)
			}
		}
	}
	return out
}
