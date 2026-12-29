package pki

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"testing"
	"time"
)

func TestAuthorityIssuanceAndCRL(t *testing.T) {
	dir := t.TempDir()
	a, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	certPEM, keyPEM, cert, err := a.IssueDeviceCert(DeviceCertRequest{CommonName: "EUREKA-TEST-01"})
	if err != nil {
		t.Fatal(err)
	}
	if len(keyPEM) == 0 {
		t.Fatal("expected generated private key when no CSR supplied")
	}
	if cert.Subject.CommonName != "EUREKA-TEST-01" {
		t.Fatalf("cn=%q", cert.Subject.CommonName)
	}
	certs, err := ParseCertificatesPEM(certPEM)
	if err != nil {
		t.Fatal(err)
	}
	if len(certs) < 2 {
		t.Fatalf("expected leaf+intermediate, got %d certs", len(certs))
	}
	if _, err := a.VerifyChains(certs); err != nil {
		t.Fatalf("verify issued chain: %v", err)
	}
	// Reload from disk and verify again (persistence).
	a2, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a2.VerifyChains(certs); err != nil {
		t.Fatalf("verify with reloaded authority: %v", err)
	}
	// Signature over a challenge must verify with SHA-256 PKCS#1 v1.5 (DeviceAuth SHA256withRSA).
	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil {
		t.Fatal("no key block")
	}
	priv, err := x509.ParsePKCS1PrivateKey(keyBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	challenge := "eyJub25jZSI6ImFiYyJ9"
	sum := sha256.Sum256([]byte(challenge))
	sig, err := rsa.SignPKCS1v15(nil, priv, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyChallengeSignature(cert, challenge, sig, crypto.SHA256); err != nil {
		t.Fatalf("verify signature: %v", err)
	}
	if err := VerifyChallengeSignature(cert, challenge+"x", sig, crypto.SHA256); err == nil {
		t.Fatal("tampered challenge should fail verification")
	}
	// CRL
	crlPEM, err := a.SignCRL([]RevokedEntry{{SerialHex: SerialHex(cert), RevokedAt: time.Now()}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	blk, _ := pem.Decode(crlPEM)
	if blk == nil {
		t.Fatal("no crl pem")
	}
	crl, err := x509.ParseRevocationList(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if err := crl.CheckSignatureFrom(a.InterCert); err != nil {
		t.Fatalf("crl signature: %v", err)
	}
	if len(crl.RevokedCertificateEntries) != 1 {
		t.Fatalf("revoked entries=%d", len(crl.RevokedCertificateEntries))
	}
}

func TestVerifyRejectsForeignChain(t *testing.T) {
	a, err := LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	certPEM, _, _, err := b.IssueDeviceCert(DeviceCertRequest{CommonName: "FOREIGN"})
	if err != nil {
		t.Fatal(err)
	}
	certs, err := ParseCertificatesPEM(certPEM)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.VerifyChains(certs); err == nil {
		t.Fatal("foreign CA chain must not verify")
	}
}
