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

// Asset is one release archive.
type Asset struct {
	URL    string
	SHA256 string
}

// Tools are the pinned releases (checksums taken from the releases'
// checksum files where they publish one, and checked against them).
var Tools = map[string]Tool{
	Backhaul: {Name: Backhaul, Version: "v0.7.2", Bin: "backhaul", Assets: map[string]Asset{
		"amd64": {"https://github.com/Musixal/Backhaul/releases/download/v0.7.2/backhaul_linux_amd64.tar.gz", "57bf95c2eabeddb1152d2e94ac42f4310883ce0fb909ee2a57bd53503b2dabbc"},
		"arm64": {"https://github.com/Musixal/Backhaul/releases/download/v0.7.2/backhaul_linux_arm64.tar.gz", "9a424c97ff16fc3f682e8314c418790d2b5bf3136e008edbb6cd402ea00999f6"},
	}},
	Rathole: {Name: Rathole, Version: "v0.5.0", Bin: "rathole", Assets: map[string]Asset{
		"amd64": {"https://github.com/rathole-org/rathole/releases/download/v0.5.0/rathole-x86_64-unknown-linux-gnu.zip", "3e7d0d0f365120cd3cd351d147d1a12ee960c8068b464d4dd533a3821873b80e"},
		"arm64": {"https://github.com/rathole-org/rathole/releases/download/v0.5.0/rathole-aarch64-unknown-linux-musl.zip", "fa4a6fc63d86f8f1faa7c103a845e4715ce79a048455c0eec897b27237576564"},
	}},
	GOST: {Name: GOST, Version: "v3.3.3", Bin: "gost", Assets: map[string]Asset{
		"amd64": {"https://github.com/go-gost/gost/releases/download/v3.3.3/gost_3.3.3_linux_amd64.tar.gz", "f4c1255dc892a7014c0ad6e5f1c3573108f7bea4403f04f21873406ab58aa666"},
		"arm64": {"https://github.com/go-gost/gost/releases/download/v3.3.3/gost_3.3.3_linux_arm64.tar.gz", "4c704c92df6eeea8a3b08d0de4fd3c44343095a20136b3b6cf334f98d2f174ab"},
	}},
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
	bin, err := extract(url, data, t.Bin)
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
