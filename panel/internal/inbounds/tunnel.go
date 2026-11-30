package inbounds

import "fmt"

// TunnelInfo describes a tunnel for an inbound served through it.
type TunnelInfo struct {
	ID          int64
	Name        string
	Entry, Exit int64 // servers: 0 = main, else a node id
	Protocol    string
	Transport   string
	// Carries reports whether the tunnel carries tcp / udp.
	Carries func(l4 string) bool
}

// TunnelTarget is where clients connect for an inbound served through a
// tunnel: the entry server (Main, or Address of a node) on Port.
type TunnelTarget struct {
	Main    bool
	Address string
	Port    int
	Name    string
}

// applyTunnel places an inbound served through a tunnel on the tunnel's
// exit server and checks that the tunnel can carry it.
func (s *Service) applyTunnel(v *View) error {
	if v.TunnelID == 0 {
		v.TunnelPort = 0
		return nil
	}
	if s.Tunnel == nil {
		return verr("tunnels are not available")
	}
	t, err := s.Tunnel(v.TunnelID)
	if err != nil {
		return &ValidationError{Msg: "tunnel not found"}
	}
	if v.Protocol == TUN {
		return verr("a TUN inbound cannot be served through a tunnel")
	}
	if t.Exit == 0 {
		v.NodeIDs, v.ServeMain = []int64{}, true
	} else {
		v.NodeIDs, v.ServeMain = []int64{t.Exit}, false
	}
	if v.TunnelPort == 0 {
		v.TunnelPort = v.Port
	}
	if v.TunnelPort < 1 || v.TunnelPort > 65535 {
		return verr("tunnel_port must be between 1 and 65535")
	}
	tcp, udp := Transports(v)
	for _, c := range []struct {
		on bool
		l4 string
	}{{tcp, "tcp"}, {udp, "udp"}} {
		if c.on && t.Carries != nil && !t.Carries(c.l4) {
			return &ValidationError{Msg: fmt.Sprintf("tunnel %q (%s, %s) does not carry %s, which this inbound needs", t.Name, t.Protocol, t.Transport, c.l4)}
		}
	}
	v.TunnelName = t.Name
	return nil
}

// checkTunnelPort checks the inbound's entry port on the tunnel's entry
// server.
func (s *Service) checkTunnelPort(v *View) error {
	if v.TunnelID == 0 || s.CheckTunnelPort == nil {
		return nil
	}
	tcp, udp := Transports(v)
	var l4 []string
	if tcp {
		l4 = append(l4, "tcp")
	}
	if udp {
		l4 = append(l4, "udp")
	}
	return s.CheckTunnelPort(v.TunnelID, v.ID, v.TunnelPort, l4)
}
