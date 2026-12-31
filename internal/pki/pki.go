package pki

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"
)

// Authority is the private-server PKI. It replaces Meta's cloud trust roots for
// device-identity certificates issued to private-network headsets. It is NOT
// related to RUBY controller pairing certs, which never leave the device.
type Authority struct {
	Dir       string
	RootCert  *x509.Certificate
	RootKey   *ecdsa.PrivateKey
	InterCert *x509.Certificate
	InterKey  *ecdsa.PrivateKey
	RootPEM   []byte
	InterPEM  []byte

	// ServerKey signs remote-provisioning JWT packages (RS256) that the stock
	// DeviceCert client verifies with the issuer public key for
	// "FRL_EUREKA_SERVER_KEY" (DeviceCertServerConstants.FRL_EUREKA_SERVER_KEY,
	// replaced with ServerPubPEM in a private OTA build).
	ServerKey    *rsa.PrivateKey
	ServerPubPEM []byte
}

func LoadOrCreate(dir string) (*Authority, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	a := &Authority{Dir: dir}
	rootCertPath := filepath.Join(dir, "root.pem")
	rootKeyPath := filepath.Join(dir, "root.key")
	interCertPath := filepath.Join(dir, "intermediate.pem")
	interKeyPath := filepath.Join(dir, "intermediate.key")

	if fileExists(rootCertPath) && fileExists(rootKeyPath) && fileExists(interCertPath) && fileExists(interKeyPath) {
		var err error
		if a.RootCert, a.RootKey, a.RootPEM, err = loadCertKey(rootCertPath, rootKeyPath); err != nil {
			return nil, fmt.Errorf("load root: %w", err)
		}
		if a.InterCert, a.InterKey, a.InterPEM, err = loadCertKey(interCertPath, interKeyPath); err != nil {
			return nil, fmt.Errorf("load intermediate: %w", err)
		}
	} else {
		if err := a.generateHierarchy(); err != nil {
			return nil, err
		}
	}
	// sanity: intermediate must verify against root
	roots := x509.NewCertPool()
	roots.AddCert(a.RootCert)
	if _, err := a.InterCert.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
		return nil, fmt.Errorf("intermediate does not chain to root: %w", err)
	}
	if err := a.loadOrCreateServerKey(); err != nil {
		return nil, fmt.Errorf("server signing key: %w", err)
	}
	return a, nil
}

func (a *Authority) loadOrCreateServerKey() error {
	keyPath := filepath.Join(a.Dir, "server_sign.key")
	pubPath := filepath.Join(a.Dir, "server_sign.pub.pem")
	if fileExists(keyPath) {
		data, err := os.ReadFile(keyPath)
		if err != nil {
			return err
		}
		blk, _ := pem.Decode(data)
		if blk == nil {
			return errors.New("invalid server signing key PEM")
		}
		var key *rsa.PrivateKey
		if k, err := x509.ParsePKCS8PrivateKey(blk.Bytes); err == nil {
			rsaKey, ok := k.(*rsa.PrivateKey)
			if !ok {
				return errors.New("server signing key is not RSA")
			}
			key = rsaKey
		} else if k, err := x509.ParsePKCS1PrivateKey(blk.Bytes); err == nil {
			key = k
		} else {
			return errors.New("cannot parse server signing key")
		}
		a.ServerKey = key
		// System images only have room for a 2048-bit key. Keep an older one aside.
		if key.N.BitLen() != 2048 {
			if err := os.Rename(keyPath, filepath.Join(a.Dir, fmt.Sprintf("server_sign.%d.key", key.N.BitLen()))); err != nil {
				return err
			}
		}
	}
	if !fileExists(keyPath) {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return err
		}
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			return err
		}
		if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
			return err
		}
		a.ServerKey = key
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&a.ServerKey.PublicKey)
	if err != nil {
		return err
	}
	a.ServerPubPEM = pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	// Keep the public key sidecar in sync (also convenient for OTA patch tooling).
	if err := os.WriteFile(pubPath, a.ServerPubPEM, 0o644); err != nil {
		return err
	}
	return nil
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func loadCertKey(certPath, keyPath string) (*x509.Certificate, *ecdsa.PrivateKey, []byte, error) {
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, nil, nil, err
	}
	blk, _ := pem.Decode(certPEM)
	if blk == nil {
		return nil, nil, nil, errors.New("invalid certificate PEM")
	}
	cert, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		return nil, nil, nil, err
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, nil, nil, err
	}
	kblk, _ := pem.Decode(keyPEM)
	if kblk == nil {
		return nil, nil, nil, errors.New("invalid key PEM")
	}
	key, err := x509.ParseECPrivateKey(kblk.Bytes)
	if err != nil {
		return nil, nil, nil, err
	}
	return cert, key, certPEM, nil
}

func randomSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 127)
	return rand.Int(rand.Reader, limit)
}

func (a *Authority) generateHierarchy() error {
	rootKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	rootSerial, err := randomSerial()
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	rootTmpl := &x509.Certificate{
		SerialNumber:          rootSerial,
		Subject:               pkix.Name{CommonName: "Private Horizon Root CA", Organization: []string{"Private Horizon"}},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            1,
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey)
	if err != nil {
		return err
	}
	rootCert, err := x509.ParseCertificate(rootDER)
	if err != nil {
		return err
	}

	interKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	interSerial, err := randomSerial()
	if err != nil {
		return err
	}
	interTmpl := &x509.Certificate{
		SerialNumber:          interSerial,
		Subject:               pkix.Name{CommonName: "Private Horizon Device Intermediate CA", Organization: []string{"Private Horizon"}},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.AddDate(5, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
	}
	interDER, err := x509.CreateCertificate(rand.Reader, interTmpl, rootCert, &interKey.PublicKey, rootKey)
	if err != nil {
		return err
	}
	interCert, err := x509.ParseCertificate(interDER)
	if err != nil {
		return err
	}

	writePEM := func(path, typ string, der []byte) error {
		return os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600)
	}
	rootKeyDER, err := x509.MarshalECPrivateKey(rootKey)
	if err != nil {
		return err
	}
	interKeyDER, err := x509.MarshalECPrivateKey(interKey)
	if err != nil {
		return err
	}
	if err := writePEM(filepath.Join(a.Dir, "root.pem"), "CERTIFICATE", rootDER); err != nil {
		return err
	}
	if err := writePEM(filepath.Join(a.Dir, "root.key"), "EC PRIVATE KEY", rootKeyDER); err != nil {
		return err
	}
	if err := writePEM(filepath.Join(a.Dir, "intermediate.pem"), "CERTIFICATE", interDER); err != nil {
		return err
	}
	if err := writePEM(filepath.Join(a.Dir, "intermediate.key"), "EC PRIVATE KEY", interKeyDER); err != nil {
		return err
	}
	a.RootCert, a.RootKey, a.InterCert, a.InterKey = rootCert, rootKey, interCert, interKey
	a.RootPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootDER})
	a.InterPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: interDER})
	return nil
}

func (a *Authority) RootPool() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(a.RootCert)
	return p
}

func (a *Authority) InterPool() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(a.InterCert)
	return p
}

func FingerprintSHA256(cert *x509.Certificate) string {
	h := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(h[:])
}

func SerialHex(cert *x509.Certificate) string {
	return fmt.Sprintf("%x", cert.SerialNumber)
}

func ParseCertificatePEM(data []byte) (*x509.Certificate, error) {
	blk, _ := pem.Decode(data)
	if blk == nil || blk.Type != "CERTIFICATE" {
		return nil, errors.New("no certificate PEM block")
	}
	return x509.ParseCertificate(blk.Bytes)
}

func ParseCertificatesPEM(data []byte) ([]*x509.Certificate, error) {
	var out []*x509.Certificate
	rest := data
	for {
		blk, r := pem.Decode(rest)
		if blk == nil {
			break
		}
		rest = r
		if blk.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(blk.Bytes)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, errors.New("no certificates found")
	}
	return out, nil
}

func (a *Authority) VerifyChains(certs []*x509.Certificate) (*x509.Certificate, error) {
	if len(certs) == 0 {
		return nil, errors.New("empty certificate chain")
	}
	inter := x509.NewCertPool()
	for _, c := range certs[1:] {
		inter.AddCert(c)
	}
	inter.AddCert(a.InterCert)
	opts := x509.VerifyOptions{
		Roots:         a.RootPool(),
		Intermediates: inter,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageAny},
	}
	if _, err := certs[0].Verify(opts); err != nil {
		return nil, err
	}
	return certs[0], nil
}

type DeviceCertRequest struct {
	CommonName   string
	CSRPEM       []byte
	Validity     time.Duration
	DNSNames     []string
	IPAddresses  []net.IP
	SerialNumber string // optional numeric device serial recorded in SAN URI? kept simple
}

// IssueDeviceCert signs a device-identity certificate using RSA (default) so the
// stock DeviceAuth signature algorithms (sha256WithRSAEncryption) work. If no CSR
// is provided a new RSA-3072 keypair is generated and returned.
func (a *Authority) IssueDeviceCert(req DeviceCertRequest) (certPEM, keyPEM []byte, cert *x509.Certificate, err error) {
	var pub crypto.PublicKey
	var subject pkix.Name
	if len(req.CSRPEM) > 0 {
		blk, _ := pem.Decode(req.CSRPEM)
		if blk == nil {
			return nil, nil, nil, errors.New("invalid CSR PEM")
		}
		csr, e := x509.ParseCertificateRequest(blk.Bytes)
		if e != nil {
			return nil, nil, nil, e
		}
		if e = csr.CheckSignature(); e != nil {
			return nil, nil, nil, e
		}
		pub = csr.PublicKey
		subject = csr.Subject
		if req.CommonName != "" {
			subject.CommonName = req.CommonName
		}
	} else {
		if req.CommonName == "" {
			return nil, nil, nil, errors.New("CommonName is required when no CSR is supplied")
		}
		priv, e := rsa.GenerateKey(rand.Reader, 3072)
		if e != nil {
			return nil, nil, nil, e
		}
		pub = &priv.PublicKey
		keyPEM = pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)})
		subject = pkix.Name{CommonName: req.CommonName, Organization: []string{"Private Horizon Device"}}
	}
	certPEM, cert, err = a.IssueDeviceCertFromPublicKey(pub, subject, req)
	return certPEM, keyPEM, cert, err
}

// IssueDeviceCertFromPublicKey signs a device-identity certificate for an
// existing public key (used by remote provisioning, where the device keeps the
// private key and only sends device_identity_pubkey).
func (a *Authority) IssueDeviceCertFromPublicKey(pub crypto.PublicKey, subject pkix.Name, req DeviceCertRequest) (certPEM []byte, cert *x509.Certificate, err error) {
	serial, err := randomSerial()
	if err != nil {
		return nil, nil, err
	}
	validity := req.Validity
	if validity <= 0 {
		validity = 2 * 365 * 24 * time.Hour
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               subject,
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(validity),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
		DNSNames:              req.DNSNames,
		IPAddresses:           req.IPAddresses,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, a.InterCert, pub, a.InterKey)
	if err != nil {
		return nil, nil, err
	}
	cert, err = x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, err
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	// Append intermediate for client convenience.
	certPEM = append(certPEM, a.InterPEM...)
	return certPEM, cert, nil
}

type RevokedEntry struct {
	SerialHex string
	RevokedAt time.Time
}

func (a *Authority) SignCRL(entries []RevokedEntry, number int64) ([]byte, error) {
	revoked := make([]x509.RevocationListEntry, 0, len(entries))
	for _, e := range entries {
		serial, ok := new(big.Int).SetString(e.SerialHex, 16)
		if !ok {
			continue
		}
		t := e.RevokedAt
		if t.IsZero() {
			t = time.Now().UTC()
		}
		revoked = append(revoked, x509.RevocationListEntry{SerialNumber: serial, RevocationTime: t})
	}
	now := time.Now().UTC()
	tmpl := &x509.RevocationList{
		Number:                    big.NewInt(number),
		ThisUpdate:                now.Add(-1 * time.Minute),
		NextUpdate:                now.Add(24 * time.Hour),
		RevokedCertificateEntries: revoked,
	}
	der, err := x509.CreateRevocationList(rand.Reader, tmpl, a.InterCert, a.InterKey)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: der}), nil
}

// VerifyChallengeSignature checks a base64-free raw signature given by DeviceAuthServer.
func VerifyChallengeSignature(cert *x509.Certificate, challenge string, signature []byte, hashAlg crypto.Hash) error {
	digest := hashAlg.New()
	digest.Write([]byte(challenge))
	sum := digest.Sum(nil)
	switch pub := cert.PublicKey.(type) {
	case *rsa.PublicKey:
		return rsa.VerifyPKCS1v15(pub, hashAlg, sum, signature)
	case *ecdsa.PublicKey:
		if !ecdsa.VerifyASN1(pub, sum, signature) {
			return errors.New("invalid ECDSA signature")
		}
		return nil
	default:
		return errors.New("unsupported device certificate public key type")
	}
}
