package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/veilonhq/veilon/panel/internal/dnstun"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/veilonhq/veilon/panel/internal/api"
	"github.com/veilonhq/veilon/panel/internal/auth"
	"github.com/veilonhq/veilon/panel/internal/backup"
	"github.com/veilonhq/veilon/panel/internal/certs"
	"github.com/veilonhq/veilon/panel/internal/config"
	"github.com/veilonhq/veilon/panel/internal/cores"
	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/guard"
	"github.com/veilonhq/veilon/panel/internal/inbounds"
	"github.com/veilonhq/veilon/panel/internal/jobs"
	"github.com/veilonhq/veilon/panel/internal/logbuf"
	"github.com/veilonhq/veilon/panel/internal/nodes"
	"github.com/veilonhq/veilon/panel/internal/porthop"
	"github.com/veilonhq/veilon/panel/internal/presence"
	"github.com/veilonhq/veilon/panel/internal/selfupdate"
	"github.com/veilonhq/veilon/panel/internal/stats"
	"github.com/veilonhq/veilon/panel/internal/sub"
	"github.com/veilonhq/veilon/panel/internal/tgbot"
	"github.com/veilonhq/veilon/panel/internal/tunnel"
	"github.com/veilonhq/veilon/panel/internal/tunnels"
	usagemeter "github.com/veilonhq/veilon/panel/internal/usage"
	"github.com/veilonhq/veilon/panel/internal/users"
	"github.com/veilonhq/veilon/panel/internal/util"
	"github.com/veilonhq/veilon/panel/internal/version"
	"github.com/veilonhq/veilon/panel/internal/xray"
)

func cmdServe(args []string) error {
	panelLogs := logbuf.New("panel", 2000)
	slog.SetDefault(slog.New(&logbuf.Handler{Next: slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}), Ring: panelLogs}))
	// A restore staged by the previous run (backup.Service.Restore) goes in
	// place before the database is opened.
	if c, err := config.Load(); err == nil {
		applied, err := backup.ApplyPending(c.DBDriver, c.DBDSN, c.DataDir)
		switch {
		case err != nil:
			slog.Error("database restore failed; starting with the current database", "err", err)
		case applied:
			slog.Warn("database restored from a backup")
		}
	}
	cfg, gdb, err := openDB()
	if err != nil {
		return err
	}
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	slog.Info("veilon starting", "version", version.Version, "db", cfg.DBDriver, "data_dir", cfg.DataDir)

	var admins int64
	gdb.Model(&db.Admin{}).Count(&admins)
	if admins == 0 {
		if cfg.InitAdminUser != "" && cfg.InitAdminPass != "" {
			if _, err := auth.CreateAdmin(gdb, cfg.InitAdminUser, cfg.InitAdminPass, true); err != nil {
				return fmt.Errorf("create initial admin: %w", err)
			}
			slog.Info("initial admin created", "username", cfg.InitAdminUser)
		} else {
			slog.Warn("no admin exists; create one with: veilon admin create --username admin")
		}
	}

	authSvc, err := auth.NewService(gdb, cfg.JWTTTL)
	if err != nil {
		return err
	}
	apiPort, _ := strconv.Atoi(db.GetSetting(gdb, db.KeyXrayAPIPort))

	sbPort, _ := strconv.Atoi(db.GetSetting(gdb, db.KeySingboxAPIPort))
	if sbPort == 0 {
		sbPort = randPort(30001, 39999, apiPort)
		_ = db.SetSetting(gdb, db.KeySingboxAPIPort, strconv.Itoa(sbPort))
	}
	connGuard := guard.New(gdb, filepath.Join(filepath.Dir(cfg.XrayBin), "geoip.dat"))
	// Hysteria 2 port hopping: the ranges of the inbounds Xray serves here
	// are redirected to their ports (nftables), removed when Xray stops.
	hopper := &porthop.Applier{}
	xcore := xray.NewManager(xray.Options{
		DB: gdb, DataDir: cfg.DataDir, BinPath: cfg.XrayBin, APIPort: apiPort, BridgePort: sbPort,
		AutoDownload: cfg.XrayAutoDownload, Version: cfg.XrayVersion, OnLine: connGuard.ObserveLine,
		Hop: func(ibs []inbounds.View) { _ = hopper.Apply(porthop.FromViews(ibs)) },
	})
	self, _ := os.Executable()
	dnsHub := cores.NewDNSHub(sbPort)
	dnsOpt := func(bin string) cores.Options {
		return cores.Options{DB: gdb, DataDir: cfg.DataDir, BinPath: bin, AutoDownload: cfg.XrayAutoDownload, BridgePort: sbPort}
	}
	core := &cores.Set{Engines: []cores.Engine{
		xcore,
		cores.NewSingbox(cores.Options{DB: gdb, DataDir: cfg.DataDir, BinPath: cfg.SingboxBin, Version: cfg.SingboxVersion, AutoDownload: cfg.XrayAutoDownload, BridgePort: sbPort,
			OnLine: connGuard.ObserveSingboxLine}),
		cores.NewMTG(cores.Options{DB: gdb, DataDir: cfg.DataDir, BinPath: cfg.MTGBin, Version: cfg.MTGVersion, AutoDownload: cfg.XrayAutoDownload}),
		cores.NewMihomo(cores.Options{DB: gdb, DataDir: cfg.DataDir, BinPath: cfg.MihomoBin, AutoDownload: cfg.XrayAutoDownload, BridgePort: sbPort,
			OnLine: connGuard.ObserveMihomoLine}),
		cores.NewTrustTunnel(cores.Options{DB: gdb, DataDir: cfg.DataDir, BinPath: cfg.TrustTunnelBin, AutoDownload: cfg.XrayAutoDownload, BridgePort: sbPort},
			func(id int64, ip string) { connGuard.ObserveUser(id, ip, 0) }),
		cores.NewAWG(cores.Options{DB: gdb, DataDir: cfg.DataDir, AWGPeers: connGuard.SetAWGPeers}, self),
		cores.NewDNSTunnel(inbounds.EngineDNSTT, dnsOpt(cfg.DNSTTBin), dnsHub),
		cores.NewDNSTunnel(inbounds.EngineSlipstream, dnsOpt(cfg.SlipstreamBin), dnsHub),
		cores.NewDNSTunnel(inbounds.EngineVayDNS, dnsOpt(cfg.VayDNSBin), dnsHub),
	}}
	// Remote nodes get every change too (their config is rendered from the
	// same users, inbounds and template).
	nodeMgr := &nodes.Manager{DB: gdb, DataDir: cfg.DataDir, PKI: &nodes.PKI{Dir: filepath.Join(cfg.DataDir, "nodes")},
		OnIPs: connGuard.ObserveRemote, Bans: connGuard.Bans, Shapes: connGuard.Shapes, Limits: connGuard.SpeedLimits, UserFirewalls: connGuard.UserFirewalls, Version: version.Version}
	reloadAll := func() { core.RequestReload(); nodeMgr.Kick() }
	inbounds.NodeLacksCap = func(id int64, c string) bool {
		caps, known := nodeMgr.Caps(id)
		if !known {
			return false
		}
		for _, x := range caps {
			if x == c {
				return false
			}
		}
		return true
	}
	certSvc := &certs.Service{DB: gdb, DataDir: cfg.DataDir, ACMEDirectory: cfg.ACMEDirectory, OnChange: reloadAll,
		AllowNonPublicIPs: cfg.ACMEAllowPrivateIPs}
	if cfg.ACMECAFile != "" {
		hc, err := acmeHTTPClient(cfg.ACMECAFile)
		if err != nil {
			return err
		}
		certSvc.ACMEHTTPClient = hc
		slog.Warn("using extra ACME CA roots (testing only)", "file", cfg.ACMECAFile)
	}
	if err := certSvc.SyncFiles(); err != nil {
		slog.Warn("certificate file sync failed", "err", err)
	}
	restartListener := make(chan struct{}, 1)
	var srv *api.Server
	userSvc := &users.Service{
		DB:       gdb,
		OnChange: func() { reloadAll(); connGuard.Refresh() },
		SubURL:   func(token, host string) string { return sub.SubURL(srv.Settings(), token, host) },
	}
	inbSvc := &inbounds.Service{
		DB:         gdb,
		OnChange:   func() { reloadAll(); connGuard.Refresh() },
		SelfSigned: certSvc.SelfSigned,
		ReservedPorts: func() []int {
			return []int{srv.Settings().PanelPort, apiPort, sbPort}
		},
		NodeCaps: nodeMgr.Caps,
		// A DNS tunnel needs the DNS port: refused while another program
		// listens there on a public or wildcard address (only
		// systemd-resolved's stub listener on 127.0.0.53 is fine).
		DNSPortFree: func(port int) error {
			if dnsHub.Listening(port) {
				return nil
			}
			st := dnstun.Probe(port, false)
			if st.State != "busy" {
				return nil
			}
			who := ""
			for _, h := range st.Holders {
				if h.Process != "" {
					who = " by " + h.Process
					break
				}
			}
			return &inbounds.ConflictError{Field: "port", Port: port, Server: "main",
				Msg: fmt.Sprintf("Port %d is held%s on this server; free it first (see the DNS port check)", port, who)}
		},
		XrayVersion: func(nodeID int64) string {
			if nodeID == 0 {
				return xcore.Status().Version
			}
			return nodeMgr.XrayVersion(nodeID)
		},
	}
	// Tunnels: the main server runs its own ends in process; nodes get
	// theirs with every sync round.
	var mainAddr atomic.Value
	mainAddr.Store("")
	tunSvc := &tunnels.Service{DB: gdb,
		ReservedPorts: func() []int { return []int{srv.Settings().PanelPort, apiPort, sbPort} },
		MainAddress: func() string {
			st := srv.Settings()
			if st.ServerAddress != "" {
				return st.ServerAddress
			}
			if st.PanelDomain != "" {
				return st.PanelDomain
			}
			return mainAddr.Load().(string)
		},
		NodeCaps: nodeMgr.Caps,
	}
	tunRunner := &tunnel.Runner{Dir: filepath.Join(cfg.DataDir, "tunnels"), Xray: func() string { return cfg.XrayBin }, Meter: &tunnel.Meter{}}
	tunSvc.SideStatus = func(server int64) ([]tunnel.Status, bool) {
		if server == 0 {
			return tunRunner.Statuses(), true
		}
		return nodeMgr.TunnelStatus(server)
	}
	tunKick := make(chan struct{}, 1)
	tunSvc.OnChange = func() {
		nodeMgr.Kick()
		select {
		case tunKick <- struct{}{}:
		default:
		}
	}
	nodeMgr.BuildTunnels = tunSvc.Sides
	// Real client IP through tunnels: the exit's Xray accepts the PROXY
	// header on those inbounds, the IP guard drops banned clients on the
	// entry ports here and never counts or bans a server's own address.
	xray.TunnelRealIP = tunSvc.RealIPInbounds
	connGuard.ExtraPorts = func() []int { return tunSvc.EntryPorts(0) }
	connGuard.ProtectedIPs = func() []string { return resolveAll(append(guard.LocalIPs(), tunSvc.ServerAddresses()...)) }
	tunSvc.Hook(inbSvc)
	prevInbChange := inbSvc.OnChange
	inbSvc.OnChange = func() { prevInbChange(); tunSvc.OnChange() }
	// VLESS Encryption keys come from the installed Xray-core when it is there.
	inbounds.XrayBinary = cfg.XrayBin
	sampler := &stats.Sampler{DiskPath: cfg.DataDir}
	// Loopback health URL of this panel, for the updater's health check.
	var healthURL atomic.Value
	healthURL.Store("")
	updates := &selfupdate.Service{
		Checker: &selfupdate.Checker{Current: version.Version, FirstDelay: time.Minute, Interval: 6 * time.Hour,
			CacheFile: filepath.Join(selfupdate.Dir(cfg.DataDir), "latest.json")},
		DataDir: cfg.DataDir, Current: version.Version, Self: self,
		HealthURL: func() string { return healthURL.Load().(string) },
	}
	if d, err := time.ParseDuration(os.Getenv("VEILON_UPDATE_FIRST_CHECK")); err == nil {
		updates.Checker.FirstDelay = d
	}
	// Telegram admin bot: acts through the API in process; Reload after
	// the settings page saves.
	// Backups: a restore stops the panel (exit RestartCode) so it is
	// applied at the next start.
	var restoreExit atomic.Bool
	var stopServe atomic.Value
	backups := &backup.Service{DB: gdb, Driver: cfg.DBDriver, DSN: cfg.DBDSN, DataDir: cfg.DataDir, Version: version.Version,
		Exit: func() {
			restoreExit.Store(true)
			if f, ok := stopServe.Load().(context.CancelFunc); ok {
				f()
			}
		}}
	tgBot := &tgbot.Bot{DB: gdb, Version: version.Version, Backups: backups}
	srv = api.New(&api.Server{
		DB: gdb, Auth: authSvc, Users: userSvc, Inbounds: inbSvc, Certs: certSvc,
		Sub: &sub.Service{DB: gdb}, Core: core, Sampler: sampler, TrustProxy: cfg.TrustProxy, PanelLogs: panelLogs, Update: updates,
		Nodes:    &nodes.Service{DB: gdb, PKI: nodeMgr.PKI, Manager: nodeMgr, CheckMoveToMain: inbSvc.CheckMoveToMain, InUse: tunSvc.NodeInUse},
		Tunnels:  tunSvc,
		Live:     func(id int64) []string { return connGuard.Tracker.Live(id, time.Now().UTC()) },
		Telegram: tgBot,
		DNSHub:   dnsHub,
		// Ad/torrent/adult blocking toggles: re-render main and nodes now.
		OnCoreSettings: func() { reloadAll(); connGuard.Refresh() },
		OnListenerChange: func() {
			select {
			case restartListener <- struct{}{}:
			default:
			}
		},
	})
	// The panel answers ACME http-01 itself when it listens with plain HTTP
	// on the challenge port.
	var plainPanelPort atomic.Int64
	certSvc.PanelServesHTTP01 = func(port int) bool { return int64(port) == plainPanelPort.Load() }
	runner := &jobs.Runner{
		DB: gdb, TakeServers: usagemeter.TakeAll, RestoreServers: usagemeter.RestoreAll,
		OnUsersChanged: reloadAll,
		RenewCerts:     certSvc.RenewDue,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	stopServe.Store(context.CancelFunc(stop))
	coreDone := make(chan struct{})
	go func() { util.Supervise(ctx, "cores", core.Run); close(coreDone) }()
	go util.Supervise(ctx, "system stats", func(ctx context.Context) { sampler.Run(ctx, 3*time.Second) })
	go util.Supervise(ctx, "update check", updates.Checker.Run)
	go util.Supervise(ctx, "nodes", nodeMgr.Run)
	go util.Supervise(ctx, "tunnels", func(ctx context.Context) {
		runMainTunnels(ctx, tunSvc, tunRunner, tunKick, func() { core.RequestReload(); connGuard.Refresh() })
	})
	go util.Safe("public address", func() {
		dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		r := certs.DetectPublicIP(dctx)
		if r.IPv4 != "" {
			mainAddr.Store(r.IPv4)
		} else if r.IPv6 != "" {
			mainAddr.Store(r.IPv6)
		}
	})
	go util.Supervise(ctx, "port hopping", func(ctx context.Context) { hopper.Keep(ctx, time.Minute) })
	tgBot.API = srv
	go util.Supervise(ctx, "telegram", tgBot.Run)
	// Online status lives in memory; last_online_at is stored on changes
	// and at most once a minute while a user stays online.
	go util.Supervise(ctx, "online status", func(ctx context.Context) { presence.Default.Run(ctx, gdb, 5*time.Second) })
	guardDone := make(chan struct{})
	go func() { util.Supervise(ctx, "connection guard", connGuard.RunLoop); close(guardDone) }()
	// The jobs runner stops only after the cores: their final counter reads
	// land in the users' totals, and the runner's last flush must store them
	// in the traffic history too.
	jobsCtx, stopJobs := context.WithCancel(context.Background())
	defer stopJobs()
	jobsDone := make(chan struct{})
	go func() { util.Supervise(jobsCtx, "jobs", runner.Run); close(jobsDone) }()
	finish := func() {
		stop()
		<-coreDone
		stopJobs()
		<-jobsDone
	}
	ctl := &ctlServer{certs: certSvc, api: srv, updateGeo: func(ctx context.Context) error {
		if err := updateGeoFiles(ctx, filepath.Dir(cfg.XrayBin)); err != nil {
			return err
		}
		xcore.Restart()
		return nil
	}}
	go util.Safe("control socket", func() { serveCtl(ctx, ctlSocketPath(cfg.DataDir), ctl.handler()) })
	// Ad blocking needs geosite.dat (geosite:category-ads-all); fetch the
	// geo files once when an older install lacks them.
	if _, err := os.Stat(filepath.Join(filepath.Dir(cfg.XrayBin), "geosite.dat")); err != nil {
		go util.Safe("geo files download", func() {
			if err := updateGeoFiles(ctx, filepath.Dir(cfg.XrayBin)); err != nil {
				slog.Warn("geo files download failed", "err", err)
				return
			}
			xcore.Restart()
		})
	}

	for {
		st := srv.Settings()
		addr := net.JoinHostPort(cfg.Listen, strconv.Itoa(st.PanelPort))
		hs := &http.Server{
			Addr: addr, Handler: srv,
			ReadHeaderTimeout: 15 * time.Second, ReadTimeout: 5 * time.Minute, WriteTimeout: 5 * time.Minute, IdleTimeout: 2 * time.Minute,
		}
		useTLS := false
		if st.PanelCertID != nil {
			id := *st.PanelCertID
			if _, err := certSvc.Certificate(id); err != nil {
				slog.Warn("panel certificate unavailable, serving plain HTTP", "cert_id", id, "err", err)
			} else {
				useTLS = true
				hs.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
					return certSvc.Certificate(id)
				}}
			}
		}
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			finish()
			return fmt.Errorf("listen %s: %w", addr, err)
		}
		errCh := make(chan error, 1)
		go func() {
			if useTLS {
				errCh <- hs.ServeTLS(ln, "", "")
			} else {
				errCh <- hs.Serve(ln)
			}
		}()
		scheme := "http"
		if useTLS {
			scheme = "https"
			plainPanelPort.Store(0)
		} else {
			plainPanelPort.Store(int64(st.PanelPort))
		}
		host := cfg.Listen
		if host == "" || host == "0.0.0.0" || host == "::" {
			host = "127.0.0.1"
		}
		healthURL.Store(fmt.Sprintf("%s://%s/%s/api/v1/health", scheme, net.JoinHostPort(host, strconv.Itoa(st.PanelPort)), st.PanelPath))
		slog.Info("panel listening", "addr", addr, "url", fmt.Sprintf("%s://%s/%s/", scheme, addr, st.PanelPath))

		select {
		case <-ctx.Done():
			shut(hs)
			finish()
			<-guardDone
			if restoreExit.Load() {
				slog.Warn("veilon stopped to apply a database restore")
				return errRestartForRestore
			}
			slog.Info("veilon stopped")
			return nil
		case <-restartListener:
			slog.Info("restarting panel listener")
			shut(hs)
			srv.ReloadSettings()
		case err := <-errCh:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				finish()
				return err
			}
		}
	}
}

// errRestartForRestore ends "serve" with backup.RestartCode: systemd
// (Restart=on-failure) starts the panel again, which applies the restore.
var errRestartForRestore = errors.New("restarting to apply a database restore")

func shut(hs *http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = hs.Shutdown(ctx)
}

// acmeHTTPClient trusts the system roots plus the PEM roots in file
// (VEILON_ACME_CA_FILE, for testing against a private ACME CA).
func acmeHTTPClient(file string) (*http.Client, error) {
	pemData, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("VEILON_ACME_CA_FILE: %w", err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pemData) {
		return nil, fmt.Errorf("VEILON_ACME_CA_FILE: no certificates in %s", file)
	}
	return &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
	}}, nil
}

// realIPSig is a stable text form of a real-IP inbound set.
func realIPSig(m map[int64]bool) string {
	ids := make([]int64, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return fmt.Sprint(ids)
}

// resolveAll turns host names into their IPs (IPs are kept as they are),
// each lookup bounded by a short timeout.
func resolveAll(hosts []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, h := range hosts {
		h = strings.Trim(strings.TrimSpace(h), "[]")
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		if net.ParseIP(h) != nil {
			out = append(out, h)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		ips, err := net.DefaultResolver.LookupHost(ctx, h)
		cancel()
		if err == nil {
			out = append(out, ips...)
		}
	}
	return out
}

// runMainTunnels keeps the main server's tunnel ends in line with the
// panel: at once after a change, and every 10 s (inbounds served through a
// tunnel, node addresses).
func runMainTunnels(ctx context.Context, svc *tunnels.Service, r *tunnel.Runner, kick <-chan struct{}, realIPChanged func()) {
	go r.Run(ctx)
	last := ""
	lastRealIP := realIPSig(svc.RealIPInbounds())
	apply := func() {
		// The inbounds that take the real IP change when a node's agent
		// gains the capability (or a tunnel changes): this server's Xray
		// and IP guard follow.
		if sig := realIPSig(svc.RealIPInbounds()); sig != lastRealIP {
			lastRealIP = sig
			realIPChanged()
		}
		sides, err := svc.Sides(0)
		if err != nil {
			slog.Warn("tunnels: render failed", "err", err)
			return
		}
		b, _ := json.Marshal(sides)
		h := tunnel.Hash(b)
		if h == last {
			return
		}
		if err := r.Apply(sides); err != nil {
			slog.Warn("tunnels: apply failed", "err", err)
			return
		}
		last = h
	}
	// This server's entry forwards' traffic, stored every minute.
	store := func() {
		if err := svc.StoreTraffic(r.TakeTraffic(), time.Now()); err != nil {
			slog.Warn("tunnels: store traffic failed", "err", err)
		}
	}
	apply()
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	tt := time.NewTicker(time.Minute)
	defer tt.Stop()
	for {
		select {
		case <-ctx.Done():
			store()
			return
		case <-kick:
			time.Sleep(500 * time.Millisecond)
			apply()
		case <-t.C:
			apply()
		case <-tt.C:
			store()
		}
	}
}
