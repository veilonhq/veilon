package cores

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"

	"github.com/veilonhq/veilon/panel/internal/inbounds"
	"github.com/veilonhq/veilon/panel/internal/tunnel"
	"github.com/veilonhq/veilon/panel/internal/xray"
)

// MihomoVersion is the mihomo release Veilon pins (see tunnel.Tools).
var MihomoVersion = tunnel.Tools["mihomo"].Version

// MihomoConfig renders the mihomo server config for the Mieru and
// ShadowQUIC inbounds. mihomo is used as a server only: every user's
// connections are routed (IN-USER) to a SOCKS5 proxy on Xray's loopback
// bridge with the user's own login, so Xray applies the same routing rules
// and counts the traffic per user; anything else is rejected. It returns
// nil when there is nothing to serve.
func MihomoConfig(in *xray.Input, bridgePort int) ([]byte, error) {
	var listeners, proxies, rules []any
	seen := map[int64]bool{}
	for i := range in.Inbounds {
		ib := &in.Inbounds[i]
		if inbounds.Engine(ib.Protocol) != inbounds.EngineMihomo {
			continue
		}
		listen := ib.Listen
		if listen == "" {
			listen = "::"
		}
		l := obj{"name": ib.Tag(), "listen": listen, "port": ib.Port}
		switch ib.Protocol {
		case inbounds.Mieru:
			users := obj{}
			for _, u := range in.Users[ib.ID] {
				users[xray.Email(&u)] = u.Password
			}
			l["type"] = "mieru"
			l["transport"] = "TCP"
			l["users"] = users
		case inbounds.ShadowQUIC:
			users := []any{}
			for _, u := range in.Users[ib.ID] {
				users = append(users, obj{"username": xray.Email(&u), "password": u.Password})
			}
			l["type"] = "shadowquic"
			l["users"] = users
			l["jls-upstream"] = obj{"addr": ib.Settings.HandshakeServer + ":" + strconv.Itoa(ib.Settings.HandshakePort)}
			l["alpn"] = []string{"h3"}
			l["congestion-controller"] = ib.Settings.Congestion
		default:
			continue
		}
		listeners = append(listeners, l)
		for _, u := range in.Users[ib.ID] {
			if seen[u.ID] {
				continue
			}
			seen[u.ID] = true
			name := xray.Email(&u)
			tag := fmt.Sprintf("u-%d", u.ID)
			proxies = append(proxies, obj{"name": tag, "type": "socks5", "server": "127.0.0.1", "port": bridgePort,
				"username": name, "password": u.Password, "udp": true})
			for _, c := range blockedCIDRs(in.Policy.BlockedIPs[name]) {
				rules = append(rules, fmt.Sprintf("AND,((IN-USER,%s),(SRC-IP-CIDR,%s)),REJECT", name, c))
			}
			rules = append(rules, "IN-USER,"+name+","+tag)
		}
	}
	if len(listeners) == 0 {
		return nil, nil
	}
	rules = append(rules, "MATCH,REJECT")
	if proxies == nil {
		proxies = []any{}
	}
	cfg := obj{
		"log-level":         "info",
		"mode":              "rule",
		"ipv6":              true,
		"allow-lan":         false,
		"find-process-mode": "off",
		"geo-auto-update":   false,
		"profile":           obj{"store-selected": false, "store-fake-ip": false},
		"listeners":         listeners,
		"proxies":           proxies,
		"rules":             rules,
	}
	return json.MarshalIndent(cfg, "", "  ")
}

// Mihomo is the mihomo engine (Mieru, ShadowQUIC). Its traffic is counted
// by Xray (bridge).
type Mihomo struct {
	*Supervisor
	opt Options
}

// NewMihomo creates the mihomo engine.
func NewMihomo(opt Options) *Mihomo {
	e := &Mihomo{opt: opt}
	dir := filepath.Join(opt.DataDir, "mihomo")
	cfgPath := filepath.Join(dir, "config.yaml")
	e.Supervisor = NewSupervisor(Spec{
		DB:         opt.DB,
		Name:       "mihomo",
		Protocols:  []string{inbounds.Mieru, inbounds.ShadowQUIC},
		Bin:        func() string { return opt.BinPath },
		Ensure:     e.ensure,
		Version:    func() string { return binVersion(opt.BinPath, "-v", 2) },
		ConfigGlob: cfgPath,
		Plan: func() ([]Instance, error) {
			in, err := xray.LoadInput(opt.DB, opt.DataDir, 0)
			if err != nil {
				return nil, err
			}
			b, err := MihomoConfig(in, opt.BridgePort)
			if err != nil || b == nil {
				return nil, err
			}
			return []Instance{{Key: "main", Config: b, ConfigFile: cfgPath, Args: []string{"-d", dir, "-f", cfgPath}}}, nil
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

func (e *Mihomo) ensure(ctx context.Context) error {
	return ensurePinned(ctx, e.opt, "mihomo")
}

// ensurePinned installs a pinned tool (tunnel.Tools, SHA-256 checked) at
// opt.BinPath unless a binary is already there.
func ensurePinned(ctx context.Context, opt Options, tool string) error {
	if _, err := os.Stat(opt.BinPath); err == nil {
		return nil
	}
	if !opt.AutoDownload {
		return fmt.Errorf("%s binary not found at %s (auto-download disabled)", tool, opt.BinPath)
	}
	return installPinned(ctx, opt, tool)
}

// installPinned downloads a pinned tool (SHA-256 checked) and puts it at
// opt.BinPath, replacing what is there.
func installPinned(ctx context.Context, opt Options, tool string) error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("unsupported OS %s", runtime.GOOS)
	}
	b := &tunnel.Bins{Dir: filepath.Join(opt.DataDir, "engines")}
	p, err := b.Ensure(ctx, tool)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(opt.BinPath), 0o750); err != nil {
		return err
	}
	tmp := opt.BinPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o755); err != nil {
		return err
	}
	slog.Info("engine installed", "tool", tool, "version", tunnel.Tools[tool].Version)
	return os.Rename(tmp, opt.BinPath)
}
