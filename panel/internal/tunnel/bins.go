package tunnel

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Tool is a pinned upstream release of one tunnel program.
type Tool struct {
	Name    string
	Version string
	Bin     string // file name inside the archive
	// Assets by GOARCH: URL and the archive's SHA-256.
	Assets map[string]Asset
}

// Asset is one release archive (or the bare binary).
type Asset struct {
	URL    string
	SHA256 string
	// Bin overrides Tool.Bin for this archive (udp2raw names it per arch).
	Bin string
}

// Tools are the pinned releases (checksums taken from the releases'
// checksum files where they publish one, and checked against them).
var Tools = map[string]Tool{
	Backhaul: {Name: Backhaul, Version: "v0.7.2", Bin: "backhaul", Assets: map[string]Asset{
		"amd64": {URL: "https://github.com/Musixal/Backhaul/releases/download/v0.7.2/backhaul_linux_amd64.tar.gz", SHA256: "57bf95c2eabeddb1152d2e94ac42f4310883ce0fb909ee2a57bd53503b2dabbc"},
		"arm64": {URL: "https://github.com/Musixal/Backhaul/releases/download/v0.7.2/backhaul_linux_arm64.tar.gz", SHA256: "9a424c97ff16fc3f682e8314c418790d2b5bf3136e008edbb6cd402ea00999f6"},
	}},
	Rathole: {Name: Rathole, Version: "v0.5.0", Bin: "rathole", Assets: map[string]Asset{
		"amd64": {URL: "https://github.com/rathole-org/rathole/releases/download/v0.5.0/rathole-x86_64-unknown-linux-gnu.zip", SHA256: "3e7d0d0f365120cd3cd351d147d1a12ee960c8068b464d4dd533a3821873b80e"},
		"arm64": {URL: "https://github.com/rathole-org/rathole/releases/download/v0.5.0/rathole-aarch64-unknown-linux-musl.zip", SHA256: "fa4a6fc63d86f8f1faa7c103a845e4715ce79a048455c0eec897b27237576564"},
	}},
	GOST: {Name: GOST, Version: "v3.3.3", Bin: "gost", Assets: map[string]Asset{
		"amd64": {URL: "https://github.com/go-gost/gost/releases/download/v3.3.3/gost_3.3.3_linux_amd64.tar.gz", SHA256: "f4c1255dc892a7014c0ad6e5f1c3573108f7bea4403f04f21873406ab58aa666"},
		"arm64": {URL: "https://github.com/go-gost/gost/releases/download/v3.3.3/gost_3.3.3_linux_arm64.tar.gz", SHA256: "4c704c92df6eeea8a3b08d0de4fd3c44343095a20136b3b6cf334f98d2f174ab"},
	}},
	// frp: both programs come from one archive (frp_sha256_checksums.txt).
	"frps": {Name: "frps", Version: "v0.72.0", Bin: "frps", Assets: frpAssets},
	"frpc": {Name: "frpc", Version: "v0.72.0", Bin: "frpc", Assets: frpAssets},
	// Chisel: a gzipped binary (chisel_1.12.0_checksums.txt; 1.13.0 is a
	// pre-release).
	"chisel": {Name: "chisel", Version: "v1.12.0", Bin: "chisel", Assets: map[string]Asset{
		"amd64": {URL: "https://github.com/jpillora/chisel/releases/download/v1.12.0/chisel_1.12.0_linux_amd64.gz", SHA256: "f3f180f1d93aa72cce4e6386f98cc06569a0146fbd65eb4423cf83e6434bcfe6"},
		"arm64": {URL: "https://github.com/jpillora/chisel/releases/download/v1.12.0/chisel_1.12.0_linux_arm64.gz", SHA256: "2ec6152cd2c74fe0146d4d79e4e7aa174521368c56e433d55e023a92ea404ec3"},
	}},
	// Hysteria 2: the bare binary (hashes.txt of app/v2.14.0).
	"hysteria": {Name: "hysteria", Version: "v2.14.0", Bin: "hysteria", Assets: map[string]Asset{
		"amd64": {URL: "https://github.com/apernet/hysteria/releases/download/app/v2.14.0/hysteria-linux-amd64", SHA256: "fc25edff9948708cb00a4ff01f3bccde677660aca050133bb1ad46c6860362d2"},
		"arm64": {URL: "https://github.com/apernet/hysteria/releases/download/app/v2.14.0/hysteria-linux-arm64", SHA256: "e7c52241299fe85aba11e9d36e85d8d88ddbb5799ac0e33d272219d20e313bab"},
	}},
	// sing-box for TUIC (the version the panel's inbounds use; checksums
	// are GitHub's asset digests).
	"sing-box": {Name: "sing-box", Version: "v1.14.4", Bin: "sing-box", Assets: map[string]Asset{
		"amd64": {URL: "https://github.com/SagerNet/sing-box/releases/download/v1.14.4/sing-box-1.14.4-linux-amd64.tar.gz", SHA256: "699a1b510aa4396b2176d32d1181920399ebf1e267835da6f3b598d0f7c24968"},
		"arm64": {URL: "https://github.com/SagerNet/sing-box/releases/download/v1.14.4/sing-box-1.14.4-linux-arm64.tar.gz", SHA256: "436441f76ee2f7fe21b5b2d426d3cb261a480455a704865789ad533e4273ec26"},
	}},
	// mihomo serves the Mieru and ShadowQUIC inbounds (a gzipped binary;
	// GitHub's asset digests; "compatible" runs on every x86-64 CPU).
	"mihomo": {Name: "mihomo", Version: "v1.19.35", Bin: "mihomo", Assets: map[string]Asset{
		"amd64": {URL: "https://github.com/MetaCubeX/mihomo/releases/download/v1.19.35/mihomo-linux-amd64-compatible-v1.19.35.gz", SHA256: "798912cbd19709af3851cfa774870c60750f6475d78dbf3379b56c68cd81ed6f"},
		"arm64": {URL: "https://github.com/MetaCubeX/mihomo/releases/download/v1.19.35/mihomo-linux-arm64-v1.19.35.gz", SHA256: "c905e5b269be631c0b0335ea23e26693d168f01ffc6bedcd818f6e7fa86fcf94"},
	}},
	// The TrustTunnel endpoint (GitHub's asset digests).
	"trusttunnel": {Name: "trusttunnel", Version: "v1.3.1", Bin: "trusttunnel_endpoint", Assets: map[string]Asset{
		"amd64": {URL: "https://github.com/TrustTunnel/TrustTunnel/releases/download/v1.3.1/trusttunnel-v1.3.1-linux-x86_64.tar.gz", SHA256: "29fd330eafab37eb8ab668dcbd57aa8f99b46e26b268e5dc9b416a483fadca97"},
		"arm64": {URL: "https://github.com/TrustTunnel/TrustTunnel/releases/download/v1.3.1/trusttunnel-v1.3.1-linux-aarch64.tar.gz", SHA256: "b82795893d50ea1ffe92fe5712d14282a024e87ee968cca25afdc4cb0aae6238"},
	}},
	// DNS tunnel servers. dnstt (also serves NoizDNS clients) and
	// Slipstream: the bare binaries of the SlipNet project's SlipGate
	// release (AGPL-3.0; GitHub's asset digests). VayDNS: the upstream
	// release (CC0; its .sha256 files).
	"dnstt-server": {Name: "dnstt-server", Version: "slipgate-v1.6.8", Bin: "dnstt-server", Assets: map[string]Asset{
		"amd64": {URL: "https://github.com/anonvector/slipgate/releases/download/v1.6.8/dnstt-server-linux-amd64", SHA256: "c5e627b03e1e79329450833adcd52cf907d8102fd9d2498a2ffbdee1d69ff02f"},
		"arm64": {URL: "https://github.com/anonvector/slipgate/releases/download/v1.6.8/dnstt-server-linux-arm64", SHA256: "29bbfca9f306754c98203307c69ef304f74035f68fa70fd12fc51d4ed7339474"},
	}},
	"slipstream-server": {Name: "slipstream-server", Version: "slipgate-v1.6.8", Bin: "slipstream-server", Assets: map[string]Asset{
		"amd64": {URL: "https://github.com/anonvector/slipgate/releases/download/v1.6.8/slipstream-server-linux-amd64", SHA256: "d0254a986e7841cc1555fec459db6df562dd24c1186af6656c20a4a90d9e11ef"},
		"arm64": {URL: "https://github.com/anonvector/slipgate/releases/download/v1.6.8/slipstream-server-linux-arm64", SHA256: "2f9effd90f8bd73e07ac100ad0362573d91476731fe8223909da454272e15bb3"},
	}},
	"vaydns-server": {Name: "vaydns-server", Version: "v0.2.8", Bin: "vaydns-server", Assets: map[string]Asset{
		"amd64": {URL: "https://github.com/net2share/vaydns/releases/download/v0.2.8/vaydns-server-linux-amd64", SHA256: "2db606ab570743950ed5c67af2181199b7c619e5eb793bf6265e9a34729890d3"},
		"arm64": {URL: "https://github.com/net2share/vaydns/releases/download/v0.2.8/vaydns-server-linux-arm64", SHA256: "8755e68cc7a0b725da78d811f90670c7042375ad5a9abef400bf6fc1c8af959b"},
	}},
	// udp2raw (GitHub's asset digests; the binary is named per arch).
	"udp2raw": {Name: "udp2raw", Version: "20261129.0", Bin: "udp2raw", Assets: map[string]Asset{
		"amd64": {URL: "https://github.com/wangyu-/udp2raw/releases/download/20261129.0/udp2raw_amd64.tar.gz", SHA256: "78ae0506693d628083bcb0c34d1d6cf22ccc5c2dfb4a569c73aaefe6538378e8", Bin: "udp2raw_amd64"},
		"arm64": {URL: "https://github.com/wangyu-/udp2raw/releases/download/20261129.0/udp2raw_arm64.tar.gz", SHA256: "404398c46831e273a306759706da68bde6687fc878a6233a879871812f04e714", Bin: "udp2raw_arm64"},
	}},
}

var frpAssets = map[string]Asset{
	"amd64": {URL: "https://github.com/fatedier/frp/releases/download/v0.72.0/frp_0.72.0_linux_amd64.tar.gz", SHA256: "daf719b32ca2778770bb92955e231a07414d754378b9af328aa2642862479804"},
	"arm64": {URL: "https://github.com/fatedier/frp/releases/download/v0.72.0/frp_0.72.0_linux_arm64.tar.gz", SHA256: "02180b857480302fd934e9ddbd50fe2f73229f99062f88756abc6de9df5e95cf"},
}

// ProtocolTools are the downloaded tools each protocol runs (Xray reverse
// uses the server's own Xray-core; SSH is built into Veilon).
var ProtocolTools = map[string][]string{
	Backhaul: {Backhaul}, Rathole: {Rathole}, GOST: {GOST},
	FRP: {"frps", "frpc"}, Chisel: {"chisel"}, Hy2: {"hysteria"}, TUIC: {"sing-box"},
	KCP: {GOST}, UDP2Raw: {"udp2raw", GOST},
}

// MirrorEnv replaces "https://github.com" in the asset URLs (a mirror for
// servers that cannot reach GitHub; the checksums still apply).
const MirrorEnv = "VEILON_TUNNEL_MIRROR"

// Bins downloads and caches the tools under Dir.
type Bins struct {
	Dir string
	// Arch overrides runtime.GOARCH (tests).
	Arch string
	mu   sync.Mutex
}

// Path returns where a tool's binary lives once installed.
func (b *Bins) Path(t Tool) string {
	return filepath.Join(b.Dir, t.Name+"-"+t.Version, t.Bin)
}

// Ensure installs the tool if needed and returns its binary path.
func (b *Bins) Ensure(ctx context.Context, name string) (string, error) {
	t, ok := Tools[name]
	if !ok {
		return "", fmt.Errorf("unknown tool %s", name)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.Path(t)
	if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
		return p, nil
	}
	arch := b.Arch
	if arch == "" {
		arch = runtime.GOARCH
	}
	a, ok := t.Assets[arch]
	if !ok {
		return "", fmt.Errorf("%s has no release for %s", name, arch)
	}
	url := a.URL
	if m := strings.TrimRight(os.Getenv(MirrorEnv), "/"); m != "" {
		url = m + strings.TrimPrefix(url, "https://github.com")
	}
	data, err := fetch(ctx, url)
	if err != nil {
		return "", fmt.Errorf("download %s %s: %w", name, t.Version, err)
	}
	sum := sha256.Sum256(data)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), a.SHA256) {
		return "", fmt.Errorf("download %s %s: checksum mismatch", name, t.Version)
	}
	inner := t.Bin
	if a.Bin != "" {
		inner = a.Bin
	}
	bin, err := extract(url, data, inner)
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", name, t.Version, err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return "", err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, bin, 0o755); err != nil {
		return "", err
	}
	return p, os.Rename(tmp, p)
}

var client = &http.Client{Timeout: 5 * time.Minute}

func fetch(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 256<<20))
}

func extract(url string, data []byte, bin string) ([]byte, error) {
	if strings.HasSuffix(url, ".gz") && !strings.HasSuffix(url, ".tar.gz") {
		// one gzipped binary
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		return io.ReadAll(io.LimitReader(gz, 256<<20))
	}
	if !strings.HasSuffix(url, ".zip") && !strings.HasSuffix(url, ".tar.gz") {
		return data, nil // the bare binary
	}
	if strings.HasSuffix(url, ".zip") {
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, err
		}
		for _, f := range zr.File {
			if filepath.Base(f.Name) == bin && !f.FileInfo().IsDir() {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				return io.ReadAll(io.LimitReader(rc, 256<<20))
			}
		}
		return nil, fmt.Errorf("%s not found in the archive", bin)
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("%s not found in the archive", bin)
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg && filepath.Base(h.Name) == bin {
			return io.ReadAll(io.LimitReader(tr, 256<<20))
		}
	}
}
