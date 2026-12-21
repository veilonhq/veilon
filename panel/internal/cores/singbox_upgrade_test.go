package cores

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSingboxStale(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "sing-box", "sing-box")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(ver string) {
		if err := os.WriteFile(bin, []byte("#!/bin/sh\necho sing-box version "+ver+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e := &Singbox{opt: Options{DataDir: dir, BinPath: bin, Version: SingboxVersion, AutoDownload: true}}
	write("1.14.4")
	if !e.stale() {
		t.Fatal("older binary in the data dir must be replaced")
	}
	write(SingboxVersion)
	if e.stale() {
		t.Fatal("pinned version must not be replaced")
	}
	write("1.14.4")
	for name, o := range map[string]Options{
		"latest":      {DataDir: dir, BinPath: bin, Version: "latest", AutoDownload: true},
		"no download": {DataDir: dir, BinPath: bin, Version: SingboxVersion},
		"own binary":  {DataDir: t.TempDir(), BinPath: bin, Version: SingboxVersion, AutoDownload: true},
	} {
		if (&Singbox{opt: o}).stale() {
			t.Errorf("%s: must keep the binary", name)
		}
	}
	if inDir(dir, filepath.Join(dir, "..", "x")) || !inDir(dir, bin) {
		t.Error("inDir")
	}
}
