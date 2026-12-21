package cores

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/veilonhq/veilon/panel/internal/inbounds"
)

func TestDNSInstances(t *testing.T) {
	dir := t.TempDir()
	ib := &inbounds.View{ID: 7, Protocol: inbounds.DNSTT, Settings: inbounds.Settings{Domain: "t.example.com", PrivateKey: strings.Repeat("ab", 32), MTU: 1232}}
	in, err := dnsInstance(inbounds.EngineDNSTT, ib, dir, 4000, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(in.Args, " "); got != "-privkey-file "+filepath.Join(dir, "server.key")+" -mtu 1232 t.example.com 127.0.0.1:4000 127.0.0.1:5000" {
		t.Fatal(got)
	}
	if string(in.Config) != strings.Repeat("ab", 32)+"\n" || in.ConfigFile != filepath.Join(dir, "server.key") || in.Key != "inbound-7" {
		t.Fatalf("%+v", in)
	}
	ib.Protocol, ib.Settings.RecordType = inbounds.VayDNS, "txt"
	in, _ = dnsInstance(inbounds.EngineVayDNS, ib, dir, 4000, 5000)
	if got := strings.Join(in.Args, " "); !strings.Contains(got, "-udp 127.0.0.1:4000") || !strings.Contains(got, "-upstream 127.0.0.1:5000") ||
		!strings.Contains(got, "-domain t.example.com") || !strings.Contains(got, "-record-type txt") {
		t.Fatal(got)
	}
	ib.Protocol = inbounds.Slipstream
	in, err = dnsInstance(inbounds.EngineSlipstream, ib, dir, 4000, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(in.Args, " "); !strings.Contains(got, "--dns-listen-port 4000") || !strings.Contains(got, "--target-address 127.0.0.1:5000") ||
		!strings.Contains(got, "--domain t.example.com") || !strings.HasPrefix(string(in.Config), "-----BEGIN CERTIFICATE") {
		t.Fatal(got)
	}
	if fi, err := os.Stat(filepath.Join(dir, "server.key")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatal("slipstream key file")
	}
	// The certificate stays across plans once written.
	_ = os.WriteFile(in.ConfigFile, in.Config, 0o600)
	again, _ := dnsInstance(inbounds.EngineSlipstream, ib, dir, 4000, 5000)
	if string(again.Config) != string(in.Config) {
		t.Fatal("certificate changed")
	}
}
