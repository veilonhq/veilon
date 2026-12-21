package cores

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/veilonhq/veilon/panel/internal/certs"
	"github.com/veilonhq/veilon/panel/internal/guard"
	"github.com/veilonhq/veilon/panel/internal/inbounds"
	"github.com/veilonhq/veilon/panel/internal/userfw"
	"github.com/veilonhq/veilon/panel/internal/xray"
)

// SingboxVersion is the sing-box release Veilon is tested with.
const SingboxVersion = "1.14.10"

// Options configures an engine.
type Options struct {
	DB           *gorm.DB
	DataDir      string
	BinPath      string
	Version      string // release version or "latest"
	AutoDownload bool
	BridgePort   int // Xray loopback bridge port (sing-box)
	// OnLine receives every output line of the engine (sing-box: the
	// connection log feeds the connection guard).
	OnLine func(line string)
	// AWGPeers receives the AmneziaWG peers (interface, tunnel address,
	// user) after each plan, for per-user speed limits (AmneziaWG only).
	AWGPeers func([]guard.AWGPeer)
}

type obj = map[string]any

// SingboxConfig renders the sing-box server config for the TUIC, ShadowTLS,
// AnyTLS, NaiveProxy and Hysteria v1 inbounds.
// Authenticated traffic is handed to Xray's loopback bridge inbound
// (bridgePort) with the user's identity, so Xray applies the same routing
// rules and records exact per-user traffic. It returns nil when there is
// nothing to serve.
func SingboxConfig(in *xray.Input, bridgePort int) ([]byte, error) {
	var ibs, outs, rules []any
	outs = append(outs, obj{"type": "block", "tag": "block"})
	seenUser := map[int64]bool{}
	// Adult content filter: the users it applies to are sniffed (TLS SNI,
	// HTTP Host, QUIC) and rejected for the geosite category, the same
	// list Xray blocks behind the bridge (geosite.dat, refreshed by geo
	// updates), carried inline as a rule-set.
	adult := map[string]bool{}
	for _, e := range in.Policy.AdultUsers {
		adult[e] = true
	}
	adultSet := singboxAdultRuleSet(in)
	adultOn := func(name string) bool { return adultSet != nil && (in.Policy.AdultAll || adult[name]) }
	for i := range in.Inbounds {
		ib := &in.Inbounds[i]
		if inbounds.Engine(ib.Protocol) != inbounds.EngineSingbox {
			continue
		}
		if inbounds.TLSRequired(ib.Protocol) {
			if ib.TLS == nil || ib.TLS.CertID == nil {
				slog.Warn("skipping inbound without certificate", "inbound", ib.Remark)
				continue
			}
			cf, _ := certs.Paths(in.DataDir, *ib.TLS.CertID)
			if _, err := os.Stat(cf); err != nil {
				slog.Warn("skipping inbound: certificate files missing", "inbound", ib.Remark)
				continue
			}
		}
		listen := ib.Listen
		if listen == "" {
			listen = "::"
		}
		var users, ssUsers []any
		for _, u := range in.Users[ib.ID] {
			name := xray.Email(&u)
			switch ib.Protocol {
			case inbounds.TUIC:
				users = append(users, obj{"name": name, "uuid": u.UUID, "password": u.Password})
			case inbounds.Naive:
				users = append(users, obj{"username": name, "password": u.Password})
			case inbounds.Hysteria1:
				users = append(users, obj{"name": name, "auth_str": u.Password})
			case inbounds.ShadowTLS:
				users = append(users, obj{"name": name, "password": u.Password})
				ssUsers = append(ssUsers, obj{"name": name, "password": inbounds.SS2022UserKey(ib.SSMethod, u.Password)})
			default:
				users = append(users, obj{"name": name, "password": u.Password})
			}
			if !seenUser[u.ID] {
				seenUser[u.ID] = true
				tag := fmt.Sprintf("u-%d", u.ID)
				outs = append(outs, obj{"type": "socks", "tag": tag, "server": "127.0.0.1", "server_port": bridgePort,
					"version": "5", "username": name, "password": u.Password})
				if cidrs := blockedCIDRs(in.Policy.BlockedIPs[name]); len(cidrs) > 0 {
					rules = append(rules, obj{"auth_user": []string{name}, "source_ip_cidr": cidrs, "action": "reject"})
				}
				rules = append(rules, singboxFirewall(name, in.Policy.Firewall[name])...)
				if adultOn(name) {
					rules = append(rules,
						obj{"auth_user": []string{name}, "action": "sniff"},
						obj{"auth_user": []string{name}, "rule_set": []string{SingboxAdultTag}, "action": "reject"})
				}
				rules = append(rules, obj{"auth_user": []string{name}, "outbound": tag})
			}
		}
		if users == nil {
			users = []any{}
		}
		ibs = append(ibs, singboxInbound(ib, in.DataDir, listen, users, ssUsers)...)
	}
	if len(ibs) == 0 {
		return nil, nil
	}
	route := obj{"rules": rules, "final": "block"}
	if adultSet != nil && singboxUses(rules, SingboxAdultTag) {
		route["rule_set"] = []any{adultSet}
	}
	cfg := obj{
		"log":       obj{"level": "info", "timestamp": true},
		"inbounds":  ibs,
		"outbounds": outs,
		"route":     route,
	}
	return json.MarshalIndent(cfg, "", "  ")
}

// singboxInbound renders one inbound (ShadowTLS: the ShadowTLS listener
// plus its inner loopback Shadowsocks 2022 inbound, which identifies the
// user again: sing-box does not carry the ShadowTLS user through the
// detour). The certificate was checked by the caller.
func singboxInbound(ib *inbounds.View, dataDir, listen string, users, ssUsers []any) []any {
	tlsObj := func(alpn []string) obj {
		cf, kf := certs.Paths(dataDir, *ib.TLS.CertID)
		t := obj{"enabled": true, "certificate_path": cf, "key_path": kf}
		if len(alpn) > 0 {
			t["alpn"] = alpn
		}
		if ib.TLS.SNI != "" {
			t["server_name"] = ib.TLS.SNI
		}
		return t
	}
	base := obj{"tag": ib.Tag(), "listen": listen, "listen_port": ib.Port, "users": users}
	switch ib.Protocol {
	case inbounds.TUIC:
		base["type"] = "tuic"
		base["congestion_control"] = ib.Settings.Congestion
		base["tls"] = tlsObj([]string{"h3"})
		if a := ib.Advanced; a != nil && a.TUIC != nil {
			if a.TUIC.ZeroRTT {
				base["zero_rtt_handshake"] = true
			}
			if a.TUIC.Heartbeat > 0 {
				base["heartbeat"] = fmt.Sprintf("%ds", a.TUIC.Heartbeat)
			}
		}
	case inbounds.AnyTLS:
		base["type"] = "anytls"
		if len(ib.Settings.PaddingScheme) > 0 {
			base["padding_scheme"] = ib.Settings.PaddingScheme
		}
		base["tls"] = tlsObj(nil)
	case inbounds.Hysteria1:
		base["type"] = "hysteria"
		base["up_mbps"] = ib.Settings.UpMbps
		base["down_mbps"] = ib.Settings.DownMbps
		if ib.Settings.ObfsPassword != "" {
			base["obfs"] = ib.Settings.ObfsPassword
		}
		base["tls"] = tlsObj([]string{"hysteria"})
	case inbounds.Naive:
		base["type"] = "naive"
		base["network"] = "tcp"
		base["tls"] = tlsObj(ib.TLS.ALPN)
	case inbounds.ShadowTLS:
		inner := ib.Tag() + "-ss"
		if ssUsers == nil {
			ssUsers = []any{}
		}
		base["type"] = "shadowtls"
		base["version"] = 3
		base["strict_mode"] = true
		base["handshake"] = obj{"server": ib.Settings.HandshakeServer, "server_port": ib.Settings.HandshakePort}
		base["detour"] = inner
		return []any{base, obj{"type": "shadowsocks", "tag": inner, "listen": "127.0.0.1", "network": "tcp",
			"method": ib.SSMethod, "password": ib.SSServerKey, "users": ssUsers}}
	}
	return []any{base}
}

// SingboxAdultTag is the rule-set of the adult content filter.
const SingboxAdultTag = "geosite-category-porn"

// singboxAdultRuleSet renders geosite.dat's category-porn as an inline
// sing-box rule-set (nil when nobody has the filter, or the category is
// missing: Xray then reports it and nothing is blocked here either).
func singboxAdultRuleSet(in *xray.Input) obj {
	if !in.Policy.AdultAll && len(in.Policy.AdultUsers) == 0 {
		return nil
	}
	ds, err := xray.GeositeCategory(filepath.Join(in.AssetDir, "geosite.dat"), "category-porn")
	if err != nil || len(ds) == 0 {
		return nil
	}
	var full, suffix, keyword, regex []string
	for _, d := range ds {
		switch d.Type {
		case "full":
			full = append(full, d.Value)
		case "domain":
			// The name itself and its subdomains (not other names that
			// merely end the same way), as the user firewall does.
			full = append(full, d.Value)
			suffix = append(suffix, "."+d.Value)
		case "keyword":
			keyword = append(keyword, d.Value)
		case "regexp":
			regex = append(regex, d.Value)
		}
	}
	r := obj{}
	if len(full) > 0 {
		r["domain"] = full
	}
	if len(suffix) > 0 {
		r["domain_suffix"] = suffix
	}
	if len(keyword) > 0 {
		r["domain_keyword"] = keyword
	}
	if len(regex) > 0 {
		r["domain_regex"] = regex
	}
	return obj{"type": "inline", "tag": SingboxAdultTag, "rules": []any{r}}
}

// singboxUses reports whether a rule names the rule-set.
func singboxUses(rules []any, tag string) bool {
	for _, r := range rules {
		if m, ok := r.(obj); ok {
			if rs, ok := m["rule_set"].([]string); ok {
				for _, t := range rs {
					if t == tag {
						return true
					}
				}
			}
		}
	}
	return false
}

// singboxFirewall renders one user's own block list as reject rules ahead
// of the user's route to the Xray bridge (where Xray's rules check the
// same list again). For names, the user's connections are sniffed first
// (TLS SNI, HTTP Host, QUIC), so a client that dials an address still
// meets its name rules; users without a list are not sniffed.
func singboxFirewall(name string, r userfw.Rules) []any {
	var out []any
	if len(r.Suffix)+len(r.Exact)+len(r.Regex) > 0 {
		out = append(out, obj{"auth_user": []string{name}, "action": "sniff"})
		rule := obj{"auth_user": []string{name}, "action": "reject"}
		if len(r.Suffix) > 0 {
			rule["domain_suffix"] = r.Suffix
		}
		if len(r.Exact) > 0 {
			rule["domain"] = r.Exact
		}
		if len(r.Regex) > 0 {
			rule["domain_regex"] = r.Regex
		}
		out = append(out, rule)
	}
	if len(r.CIDRs) > 0 {
		out = append(out, obj{"auth_user": []string{name}, "ip_cidr": r.CIDRs, "action": "reject"})
	}
	return out
}

// blockedCIDRs turns blocked client IPs into host prefixes; invalid
// entries are skipped (a bad row must never break the config).
func blockedCIDRs(ips []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range ips {
		p := net.ParseIP(strings.TrimSpace(s))
		if p == nil {
			continue
		}
		c := p.String() + "/128"
		if v4 := p.To4(); v4 != nil {
			c = v4.String() + "/32"
		}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// safeLine hands a line to fn; a panic there must not kill the reader
// goroutine (and with it the panel).
func safeLine(fn func(string), line string) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("engine log hook panicked", "panic", r)
		}
	}()
	fn(line)
}

// Singbox is the sing-box engine. Its traffic is counted by Xray (bridge).
type Singbox struct {
	*Supervisor
	opt Options
}

// NewSingbox creates the sing-box engine.
func NewSingbox(opt Options) *Singbox {
	e := &Singbox{opt: opt}
	cfgPath := filepath.Join(opt.DataDir, "sing-box", "config.json")
	e.Supervisor = NewSupervisor(Spec{
		DB:         opt.DB,
		Name:       "sing-box",
		Protocols:  []string{inbounds.TUIC, inbounds.ShadowTLS, inbounds.AnyTLS, inbounds.Naive, inbounds.Hysteria1},
		Bin:        func() string { return opt.BinPath },
		Ensure:     e.ensure,
		Version:    func() string { return binVersion(opt.BinPath, "version", 2) },
		ConfigGlob: cfgPath,
		Plan: func() ([]Instance, error) {
			in, err := xray.LoadInput(opt.DB, opt.DataDir, 0)
			if err != nil {
				return nil, err
			}
			b, err := SingboxConfig(in, opt.BridgePort)
			if err != nil || b == nil {
				return nil, err
			}
			return []Instance{{Key: "main", Config: b, ConfigFile: cfgPath, Args: []string{"run", "-c", cfgPath}}}, nil
		},
		LineHook: func(_ string, _ uint64, line string) bool {
			if opt.OnLine != nil {
				safeLine(opt.OnLine, line)
			}
			return false
		},
	})
	return e
}

func (e *Singbox) ensure(ctx context.Context) error {
	if _, err := os.Stat(e.opt.BinPath); err == nil {
		if !e.stale() {
			return nil
		}
	} else if !e.opt.AutoDownload {
		return fmt.Errorf("sing-box binary not found at %s (auto-download disabled)", e.opt.BinPath)
	}
	if runtime.GOOS != "linux" {
		return fmt.Errorf("unsupported OS %s", runtime.GOOS)
	}
	ver := strings.TrimPrefix(e.opt.Version, "v")
	if ver == SingboxVersion {
		// The pinned release: SHA-256 checked (tunnel.Tools).
		return installPinned(ctx, e.opt, "sing-box")
	}
	arch, err := goArchName(runtime.GOARCH)
	if err != nil {
		return err
	}
	if ver == "" || ver == "latest" {
		tag, err := ResolveLatest(ctx, "SagerNet/sing-box")
		if err != nil {
			return err
		}
		ver = strings.TrimPrefix(tag, "v")
	}
	url := fmt.Sprintf("https://github.com/SagerNet/sing-box/releases/download/v%s/sing-box-%s-linux-%s.tar.gz", ver, ver, arch)
	return downloadTarBinary(ctx, url, "", "sing-box", e.opt.BinPath)
}

// stale reports whether the installed sing-box should be replaced: the
// panel downloaded it itself (it sits in the data dir), a fixed release
// is configured and the binary reports another version. So an update of
// Veilon brings the sing-box release it was tested with.
func (e *Singbox) stale() bool {
	want := strings.TrimPrefix(e.opt.Version, "v")
	if !e.opt.AutoDownload || want == "" || want == "latest" || !inDir(e.opt.DataDir, e.opt.BinPath) {
		return false
	}
	have := binVersion(e.opt.BinPath, "version", 2)
	if have == want {
		return false
	}
	slog.Info("sing-box upgrade", "from", have, "to", want)
	return true
}

// inDir reports whether path lies inside dir.
func inDir(dir, path string) bool {
	if dir == "" {
		return false
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// counter turns cumulative counters into deltas, resetting when the
// process generation changes or a counter goes backwards.
type counter map[string]struct {
	gen      uint64
	up, down int64
}

func (c counter) delta(key string, gen uint64, up, down int64) (int64, int64) {
	last, ok := c[key]
	c[key] = struct {
		gen      uint64
		up, down int64
	}{gen, up, down}
	if !ok || last.gen != gen || up < last.up || down < last.down {
		return up, down
	}
	return up - last.up, down - last.down
}

// binVersion runs "<bin> <arg>" and returns field idx of the first line.
func binVersion(bin, arg string, idx int) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, arg).CombinedOutput()
	if err != nil {
		return ""
	}
	line := strings.SplitN(string(out), "\n", 2)[0]
	f := strings.Fields(line)
	if idx < len(f) {
		return strings.TrimPrefix(f[idx], "v")
	}
	return ""
}
