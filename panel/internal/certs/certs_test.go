package certs

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"testing"
	"time"

	"github.com/veilonhq/veilon/panel/internal/testutil"
)

// SelfSigned returns a PEM cert/key for domain (test helper).
func SelfSigned(t *testing.T, domain string) (string, string) {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: domain}, DNSNames: []string{domain},
		Issuer: pkix.Name{Organization: []string{"Test CA"}}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kd, _ := x509.MarshalECPrivateKey(k)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd}))
}

func TestUploadAndDelete(t *testing.T) {
	gdb := testutil.DB(t)
	dir := t.TempDir()
	changed := 0
	s := &Service{DB: gdb, DataDir: dir, OnChange: func() { changed++ }}
	cp, kp := SelfSigned(t, "a.example.com")
	if _, err := s.Upload("", "garbage", kp); err == nil {
		t.Fatal("garbage accepted")
	}
	v, err := s.Upload("", cp, kp)
	if err != nil {
		t.Fatal(err)
	}
	if v.Domain != "a.example.com" || v.Source != "upload" || v.NotAfter.Before(time.Now()) {
		t.Fatalf("bad view %+v", v)
	}
	cf, kf := Paths(dir, v.ID)
	if _, err := os.Stat(cf); err != nil {
		t.Fatal("cert file missing")
	}
	if st, _ := os.Stat(kf); st.Mode().Perm() != 0o600 {
		t.Fatal("key file permissions too open")
	}
	if c, err := s.Certificate(v.ID); err != nil || c == nil {
		t.Fatal("tls certificate load failed")
	}
	if err := s.Delete(v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cf); !os.IsNotExist(err) {
		t.Fatal("cert files not removed")
	}
	if changed != 2 {
		t.Fatalf("OnChange called %d times", changed)
	}
}

func TestSelfSignedAnchor(t *testing.T) {
	cp, _, err := GenerateSelfSigned("www.bing.com")
	if err != nil {
		t.Fatal(err)
	}
	if !AnchorOK(cp) {
		t.Fatal("new self-signed certificates must be usable as their own trust anchor")
	}
	c, _ := x509.ParseCertificate(mustDER(t, cp))
	if !c.BasicConstraintsValid || !c.IsCA || c.KeyUsage&x509.KeyUsageCertSign == 0 || c.KeyUsage&x509.KeyUsageDigitalSignature == 0 {
		t.Fatal("self-signed certificates must be their own CA (CA:TRUE, certSign + digitalSignature)")
	}
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "old"}, NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour), BasicConstraintsValid: true}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if AnchorOK(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))) {
		t.Fatal("CA:FALSE certificate reported usable")
	}
	tpl.BasicConstraintsValid = false
	der, _ = x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if AnchorOK(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))) {
		t.Fatal("certificate without basic constraints reported usable (BoringSSL refuses it)")
	}
	tpl.BasicConstraintsValid, tpl.IsCA = true, true
	tpl.KeyUsage = x509.KeyUsageDigitalSignature
	der, _ = x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if AnchorOK(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))) {
		t.Fatal("CA without certSign reported usable")
	}
	tpl.KeyUsage = 0
	der, _ = x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if !AnchorOK(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))) {
		t.Fatal("CA:TRUE certificate reported unusable")
	}
	if AnchorOK("garbage") {
		t.Fatal("garbage reported usable")
	}
	p, ok := PinsOf(cp)
	if !ok || len(p.LeafDER) == 0 || string(p.LeafDER) != string(mustDER(t, cp)) {
		t.Fatal("PinsOf must return the leaf")
	}
}

func mustDER(t *testing.T, certPEM string) []byte {
	t.Helper()
	b, _ := pem.Decode([]byte(certPEM))
	if b == nil {
		t.Fatal("bad pem")
	}
	return b.Bytes
}
