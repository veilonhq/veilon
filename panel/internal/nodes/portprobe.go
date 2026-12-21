package nodes

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/portcheck"
)

// CapPortProbe: the agent probes a port of the main server from outside
// (POST /v1/portprobe) for the inbound port check. Older agents do not:
// the check then relies on the admin's browser or stays a local check.
const CapPortProbe = "portprobe"

// PortProbeRequest asks the agent to reach Host:Port over Proto ("tcp" or
// "udp") and send the probe line with Token. The master fills Host with
// its own public address, never with an address an admin typed.
type PortProbeRequest struct {
	Host  string `json:"host"`
	Port  int    `json:"port"`
	Proto string `json:"proto"`
	Token string `json:"token"`
}

// PortProbeReply: Connected (TCP connection made; for UDP always false),
// Answered (the port answered the probe line with the token), Error.
type PortProbeReply struct {
	Connected bool   `json:"connected"`
	Answered  bool   `json:"answered"`
	Error     string `json:"error,omitempty"`
}

var probeMu sync.Mutex

// postPortProbe runs one probe (one at a time, at most a few seconds).
func (a *Agent) postPortProbe(w http.ResponseWriter, r *http.Request) {
	var req PortProbeRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJ(w, 400, map[string]string{"error": "bad request"})
		return
	}
	if req.Port < 1 || req.Port > 65535 || req.Host == "" || len(req.Host) > 253 || len(req.Token) > 64 ||
		(req.Proto != "tcp" && req.Proto != "udp") || strings.ContainsAny(req.Host, "/ @") {
		writeJ(w, 400, map[string]string{"error": "bad request"})
		return
	}
	if !probeMu.TryLock() {
		writeJ(w, 409, map[string]string{"error": "a probe is already running"})
		return
	}
	defer probeMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	writeJ(w, 200, RunPortProbe(ctx, req))
}

// RunPortProbe reaches the port and sends the probe line.
func RunPortProbe(ctx context.Context, req PortProbeRequest) PortProbeReply {
	var out PortProbeReply
	addr := net.JoinHostPort(req.Host, strconv.Itoa(req.Port))
	line := portcheck.LinePrefix + req.Token
	want := portcheck.ReplyPrefix + req.Token
	d := net.Dialer{Timeout: 4 * time.Second}
	if req.Proto == "tcp" {
		c, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			out.Error = shortNetErr(err).Error()
			return out
		}
		defer c.Close()
		out.Connected = true
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := c.Write([]byte(line + "\n")); err != nil {
			return out
		}
		got, _ := bufio.NewReader(c).ReadString('\n')
		out.Answered = strings.TrimSpace(got) == want
		return out
	}
	c, err := d.DialContext(ctx, "udp", addr)
	if err != nil {
		out.Error = shortNetErr(err).Error()
		return out
	}
	defer c.Close()
	buf := make([]byte, 256)
	for i := 0; i < 3 && !out.Answered; i++ {
		_, _ = c.Write([]byte(line))
		_ = c.SetReadDeadline(time.Now().Add(time.Second))
		n, err := c.Read(buf)
		if err == nil && string(buf[:n]) == want {
			out.Answered = true
		}
		if ctx.Err() != nil {
			break
		}
	}
	if !out.Answered {
		out.Error = "no answer"
	}
	return out
}

// PortProbers returns the enabled nodes whose agents can probe ports.
func (m *Manager) PortProbers() []db.Node {
	var ns []db.Node
	m.DB.Where("enabled = ?", true).Order("id").Find(&ns)
	var out []db.Node
	for _, n := range ns {
		if caps, ok := m.Caps(n.ID); ok && hasCap(caps, CapPortProbe) {
			out = append(out, n)
		}
	}
	return out
}

// PortProbe asks a node's agent to probe the main server.
func (m *Manager) PortProbe(ctx context.Context, n *db.Node, req PortProbeRequest) (PortProbeReply, error) {
	m.init()
	var out PortProbeReply
	hc, err := m.client(n)
	if err != nil {
		return out, err
	}
	err = m.call(ctx, hc, http.MethodPost, baseURL(n)+"/v1/portprobe", req, &out)
	return out, err
}
