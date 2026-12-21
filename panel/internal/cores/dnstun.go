package cores

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/veilonhq/veilon/panel/internal/inbounds"
	"github.com/veilonhq/veilon/panel/internal/tunnel"
	"github.com/veilonhq/veilon/panel/internal/xray"
)

// The DNS tunnel engines run one tunnel server per inbound on a loopback
// UDP port; the shared DNSHub routes port 53 to them and gates their
// streams into Xray's bridge (see dnshub.go).
//
//   - dnstt: the dnstt server of the SlipNet project's SlipGate release,
//     which also accepts NoizDNS clients (one binary, Noise key pair).
//   - slipstream: the Slipstream (QUIC over DNS) server of the same release.
//   - vaydns: the VayDNS server (KCP + Noise, its own wire format).

// dnsTool maps an engine to its pinned tool (tunnel.Tools).
var dnsTool = map[string]string{
	inbounds.EngineDNSTT:      "dnstt-server",
	inbounds.EngineSlipstream: "slipstream-server",
	inbounds.EngineVayDNS:     "vaydns-server",
}

// DNSTunnel is one DNS tunnel engine.
type DNSTunnel struct {
	*Supervisor
	opt    Options
	engine string
	hub    *DNSHub
}

// NewDNSTunnel creates the engine (inbounds.EngineDNSTT, EngineSlipstream
// or EngineVayDNS) on the shared hub.
func NewDNSTunnel(engine string, opt Options, hub *DNSHub) *DNSTunnel {
	e := &DNSTunnel{opt: opt, engine: engine, hub: hub}
	root := filepath.Join(opt.DataDir, engine)
	var protos []string
	for _, p := range []string{inbounds.DNSTT, inbounds.NoizDNS, inbounds.Slipstream, inbounds.VayDNS} {
		if inbounds.Engine(p) == engine {
			protos = append(protos, p)
		}
	}
	glob := filepath.Join(root, "*", "server.key")
	if engine == inbounds.EngineSlipstream {
		glob = filepath.Join(root, "*", "server.pem")
	}
	e.Supervisor = NewSupervisor(Spec{
		DB:         opt.DB,
		Name:       engine,
		Protocols:  protos,
		Bin:        func() string { return opt.BinPath },
		Ensure:     e.ensure,
		Version:    func() string { return tunnel.Tools[dnsTool[engine]].Version },
		ConfigGlob: glob,
		Plan:       func() ([]Instance, error) { return e.plan(root) },
	})
	return e
}

func (e *DNSTunnel) ensure(ctx context.Context) error {
	return ensurePinned(ctx, e.opt, dnsTool[e.engine])
}

func (e *DNSTunnel) plan(root string) ([]Instance, error) {
	in, err := xray.LoadInput(e.opt.DB, e.opt.DataDir, 0)
	if err != nil {
		return nil, err
	}
	var out []Instance
	var routes []DNSRoute
	keep := map[string]bool{}
	stopped := e.Supervisor != nil && e.Supervisor.Stopped()
	for i := range in.Inbounds {
		ib := &in.Inbounds[i]
		if inbounds.Engine(ib.Protocol) != e.engine || ib.Settings.Domain == "" {
			continue
		}
		tag := ib.Tag()
		backend, err := e.hub.Backend(tag)
		if err != nil {
			return nil, err
		}
		users := map[string]string{}
		for _, u := range in.Users[ib.ID] {
			users[xray.Email(&u)] = u.Password
		}
		gate, err := e.hub.Gate(tag, users)
		if err != nil {
			return nil, err
		}
		dir := filepath.Join(root, tag)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		keep[tag] = true
		inst, err := dnsInstance(e.engine, ib, dir, backend, gate)
		if err != nil {
			return nil, err
		}
		out = append(out, inst)
		routes = append(routes, DNSRoute{Tag: tag, Port: ib.Port, Domain: ib.Settings.Domain, Backend: backend})
	}
	if stopped {
		routes = nil
	}
	e.hub.SetRoutes(e.engine, routes)
	if ents, err := os.ReadDir(root); err == nil {
		for _, d := range ents {
			if d.IsDir() && strings.HasPrefix(d.Name(), "inbound-") && !keep[d.Name()] {
				_ = os.RemoveAll(filepath.Join(root, d.Name()))
			}
		}
	}
	return out, nil
}

// dnsInstance renders the tunnel server process of one inbound. The file
// the supervisor writes (Config) is the private key, or the certificate
// for Slipstream, so a new key restarts the server.
func dnsInstance(engine string, ib *inbounds.View, dir string, backend, gate int) (Instance, error) {
	st := ib.Settings
	listen := "127.0.0.1:" + strconv.Itoa(backend)
	upstream := "127.0.0.1:" + strconv.Itoa(gate)
	key := filepath.Join(dir, "server.key")
	switch engine {
	case inbounds.EngineSlipstream:
		cert := filepath.Join(dir, "server.pem")
		certPEM, err := slipstreamCert(cert, key, st.Domain)
		if err != nil {
			return Instance{}, err
		}
		return Instance{Key: ib.Tag(), Config: certPEM, ConfigFile: cert, Args: []string{
			"--dns-listen-host", "127.0.0.1", "--dns-listen-port", strconv.Itoa(backend),
			"--cert", cert, "--key", key, "--domain", st.Domain, "--target-address", upstream,
		}}, nil
	case inbounds.EngineVayDNS:
		return Instance{Key: ib.Tag(), Config: []byte(st.PrivateKey + "\n"), ConfigFile: key, Args: []string{
			"-udp", listen, "-privkey-file", key, "-domain", st.Domain, "-upstream", upstream,
			"-mtu", strconv.Itoa(st.MTU), "-record-type", st.RecordType,
		}}, nil
	}
	return Instance{Key: ib.Tag(), Config: []byte(st.PrivateKey + "\n"), ConfigFile: key, Args: []string{
		"-privkey-file", key, "-mtu", strconv.Itoa(st.MTU), st.Domain, listen, upstream,
	}}, nil
}

// slipstreamCert makes (once) the self-signed certificate the Slipstream
// server's QUIC needs. Clients do not check it (the SlipNet profile has no
// certificate field), so a new one never breaks a link.
func slipstreamCert(certFile, keyFile, domain string) ([]byte, error) {
	if b, err := os.ReadFile(certFile); err == nil {
		if _, err := os.Stat(keyFile); err == nil {
			return b, nil
		}
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	sn, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	tpl := &x509.Certificate{SerialNumber: sn, Subject: pkix.Name{CommonName: domain}, DNSNames: []string{domain},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		return nil, err
	}
	kd, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd}), 0o600); err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}
