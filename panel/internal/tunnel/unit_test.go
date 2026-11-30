package tunnel

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func tgz(t *testing.T, name string, body []byte) []byte {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "dir/" + name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(body)
	tw.Close()
	gz.Close()
	return b.Bytes()
}

func TestBinsChecksum(t *testing.T) {
	arc := tgz(t, "faketool", []byte("#!/bin/sh\necho hi\n"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(arc) }))
	defer srv.Close()
	sum := sha256.Sum256(arc)
	Tools["faketool"] = Tool{Name: "faketool", Version: "v1", Bin: "faketool", Assets: map[string]Asset{"amd64": {srv.URL + "/x.tar.gz", hex.EncodeToString(sum[:])}}}
	Tools["badtool"] = Tool{Name: "badtool", Version: "v1", Bin: "faketool", Assets: map[string]Asset{"amd64": {srv.URL + "/x.tar.gz", strings.Repeat("0", 64)}}}
	defer delete(Tools, "faketool")
	defer delete(Tools, "badtool")
	b := &Bins{Dir: t.TempDir(), Arch: "amd64"}
	p, err := b.Ensure(context.Background(), "faketool")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); !strings.Contains(string(got), "echo hi") {
		t.Fatal("wrong binary")
	}
	if _, err := b.Ensure(context.Background(), "badtool"); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("bad checksum accepted: %v", err)
	}
	if _, err := (&Bins{Dir: t.TempDir(), Arch: "mips"}).Ensure(context.Background(), "faketool"); err == nil {
		t.Fatal("unknown arch accepted")
	}
}

func TestPinnedTools(t *testing.T) {
	for _, n := range []string{Backhaul, Rathole, GOST} {
		tl := Tools[n]
		for _, a := range []string{"amd64", "arm64"} {
			if as, ok := tl.Assets[a]; !ok || len(as.SHA256) != 64 || !strings.HasPrefix(as.URL, "https://github.com/") {
				t.Fatalf("%s %s not pinned", n, a)
			}
		}
	}
}

func TestRenderSecretsAndPorts(t *testing.T) {
	for _, p := range Protocols {
		for _, tr := range Transports(p) {
			o := Options{Transport: tr}
			if err := o.Secrets(p); err != nil {
				t.Fatal(err)
			}
			for _, role := range []string{RoleEntry, RoleExit} {
				s := Side{ID: 7, Protocol: p, Role: role, Peer: "198.51.100.7", ControlPort: 3080, ProbePort: 41000, Options: o,
					Forwards: []Forward{{Listen: 443, Target: "127.0.0.1", TargetPort: 8443, Proto: ProbeL4(p, tr)}}}
				pl, err := Render(s, "/var/lib/x/t7")
				if err != nil {
					t.Fatalf("%s/%s/%s: %v", p, tr, role, err)
				}
				for _, f := range pl.Proc.Files {
					if o.Token != "" && strings.Contains(string(f), o.Token) && pl.Proc.Tool == "" {
						t.Fatal("token in an empty plan")
					}
				}
			}
		}
	}
	// Bad values never reach a config file.
	s := Side{ID: 1, Protocol: Rathole, Role: RoleEntry, ControlPort: 1, ProbePort: 2, Forwards: []Forward{{Listen: 3, Target: "a\"b", TargetPort: 4, Proto: "tcp"}}}
	if _, err := Render(s, "/tmp"); err == nil {
		t.Fatal("quote in target accepted")
	}
	if got := ListensOn(GOST, RoleExit, "relay", 9000, 41000, nil); len(got) != 2 || got[0] != 9000 {
		t.Fatalf("gost exit ports %v", got)
	}
	if got := ListensOn(Backhaul, RoleEntry, "", 3080, 41000, []Forward{{Listen: 443}}); len(got) != 3 {
		t.Fatalf("backhaul entry ports %v", got)
	}
	if got := ListensOn(Backhaul, RoleExit, "", 3080, 41000, []Forward{{Listen: 443}}); len(got) != 1 {
		t.Fatalf("backhaul exit ports %v", got)
	}
}
