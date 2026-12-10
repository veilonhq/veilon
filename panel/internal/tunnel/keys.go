package tunnel

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"time"

	"golang.org/x/crypto/ssh"
)

// NewCert makes a self-signed certificate for name (ECDSA P-256, ten
// years). The dialing side trusts exactly this certificate.
func NewCert(name string) (certPEM, keyPEM, sha string, err error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", "", err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	tpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: name},
		DNSNames:              []string{name},
		NotBefore:             time.Now().Add(-24 * time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		return "", "", "", err
	}
	kb, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return "", "", "", err
	}
	s := sha256.Sum256(der)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb})), hex.EncodeToString(s[:]), nil
}

// NewChiselKey makes a Chisel server key (an ECDSA P-256 key in PEM, the
// form --keyfile reads) and its fingerprint (base64 SHA-256 of the SSH
// public key, what chisel client --fingerprint checks).
func NewChiselKey() (pemKey, fp string, err error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	b, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return "", "", err
	}
	pub, err := ssh.NewPublicKey(&k.PublicKey)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256(pub.Marshal())
	return string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: b})), base64.StdEncoding.EncodeToString(sum[:]), nil
}

// Secrets fills the secrets the protocol and transport need, keeping the
// ones already set (an edit keeps the tunnel's keys).
func (o *Options) Secrets(protocol string) error {
	o.Defaults(protocol)
	if o.ProbeSecret == "" {
		o.ProbeSecret = NewKey(16)
	}
	switch protocol {
	case Backhaul, Rathole:
		if o.Token == "" {
			o.Token = NewKey(16)
		}
	case GOST:
		if o.User == "" {
			o.User = "u" + NewKey(4)
		}
		if o.Token == "" {
			o.Token = NewKey(16)
		}
	case XrayRev:
		if o.Token == "" {
			o.Token = NewUUID()
		}
	case FRP, Hy2, KCP, UDP2Raw:
		if o.Token == "" {
			o.Token = NewKey(16)
		}
		if (protocol == KCP || protocol == UDP2Raw) && o.User == "" {
			o.User = "u" + NewKey(4)
		}
	case Chisel:
		if o.User == "" {
			o.User = "u" + NewKey(4)
		}
		if o.Token == "" {
			o.Token = NewKey(16)
		}
		if o.ChiselKey == "" || o.ChiselFP == "" {
			k, fp, err := NewChiselKey()
			if err != nil {
				return err
			}
			o.ChiselKey, o.ChiselFP = k, fp
		}
	case TUIC:
		if o.User == "" {
			o.User = NewUUID()
		}
		if o.Token == "" {
			o.Token = NewKey(16)
		}
	case SSH:
		if o.SSHHostKey == "" || o.SSHHostPub == "" {
			o.SSHHostKey, o.SSHHostPub = NewSSHKey()
		}
		if o.SSHClientKey == "" || o.SSHClientPub == "" {
			o.SSHClientKey, o.SSHClientPub = NewSSHKey()
		}
	}
	if protocol == Hy2 && o.Transport == "salamander" && o.Obfs == "" {
		o.Obfs = NewKey(16)
	}
	if protocol == Rathole && o.Transport == "noise" && (o.NoisePrivate == "" || o.NoisePublic == "") {
		o.NoisePrivate, o.NoisePublic = NewX25519(false)
	}
	if protocol == XrayRev && o.Transport == "reality" {
		if o.RealityPrivate == "" || o.RealityPublic == "" {
			o.RealityPrivate, o.RealityPublic = NewX25519(true)
		}
		if o.ShortID == "" {
			o.ShortID = NewKey(8)
		}
	}
	needCert := (protocol == GOST && o.Mode != "forward" && o.Transport != "tcp") ||
		(protocol == Backhaul && (o.Transport == "wss" || o.Transport == "wssmux")) ||
		(protocol == XrayRev && o.Transport == "tls") ||
		protocol == FRP || protocol == Hy2 || protocol == TUIC || (protocol == Chisel && o.Transport == "tls")
	if needCert && (o.CertPEM == "" || o.KeyPEM == "") {
		c, k, sha, err := NewCert(o.SNI)
		if err != nil {
			return err
		}
		o.CertPEM, o.KeyPEM, o.CertSHA256 = c, k, sha
	}
	return nil
}

// Public returns the options without secrets (for the API).
func (o Options) Public() Options {
	o.Token, o.NoisePrivate, o.KeyPEM, o.RealityPrivate, o.ProbeSecret = "", "", "", "", ""
	o.CertPEM = ""
	o.Obfs, o.SSHHostKey, o.SSHClientKey, o.ChiselKey = "", "", "", ""
	return o
}
