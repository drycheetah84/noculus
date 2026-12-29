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
	"encoding/pem"
	"strings"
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

func TestJWTSignVerifyAndFormat(t *testing.T) {
	a, err := LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(a.ServerPubPEM) == 0 || a.ServerKey == nil {
		t.Fatal("server signing key not initialised")
	}
	token, err := a.SignJWT(map[string]any{
		"iss":                    "FRL_EUREKA_SERVER_KEY",
		"serial":                 "SN-123",
		"registration_challenge": "challenge-value",
		"registration_nonce":     "nonce-value",
		"di3_preferred":          false,
	})
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("expected 3 JWT segments, got %d", len(parts))
	}
	// Java's Base64 URL_SAFE|NO_WRAP emits padded segments.
	for i, p := range parts[:2] {
		if strings.ContainsAny(p, "+/") {
			t.Fatalf("segment %d is not URL-safe", i)
		}
		if len(p)%4 != 0 {
			t.Fatalf("segment %d is not padded like Android URL_SAFE output: len=%d", i, len(p))
		}
	}
	j, err := DecodeJWT(token)
	if err != nil {
		t.Fatal(err)
	}
	if j.ClaimString("serial") != "SN-123" || j.Header["alg"] != "RS256" {
		t.Fatalf("unexpected claims/header: %+v %+v", j.Claims, j.Header)
	}
	if err := j.VerifyRS256(&a.ServerKey.PublicKey); err != nil {
		t.Fatalf("verify own JWT: %v", err)
	}
	if err := j.VerifyRS256(&a.ServerKey.PublicKey); err != nil {
		t.Fatalf("repeat verify: %v", err)
	}
	tampered := token[:len(token)-4] + "AAAA"
	if tj, err := DecodeJWT(tampered); err == nil {
		if err := tj.VerifyRS256(&a.ServerKey.PublicKey); err == nil {
			t.Fatal("tampered JWT verified")
		}
	}
	// Public PEM parses and verifies too.
	pub, err := ParseRSAPublicKeyPEM(a.ServerPubPEM)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.VerifyRS256(pub); err != nil {
		t.Fatalf("verify with exported PEM: %v", err)
	}
}

func TestIssueDeviceCertFromPublicKeyECDSAAndRSA(t *testing.T) {
	a, err := LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for name, pub := range map[string]crypto.PublicKey{"ecdsa": &ecKey.PublicKey, "rsa": &rsaKey.PublicKey} {
		certPEM, cert, err := a.IssueDeviceCertFromPublicKey(pub, pkix.Name{CommonName: "SN-" + name, Organization: []string{"Private Horizon Device"}}, DeviceCertRequest{CommonName: "SN-" + name})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		certs, err := ParseCertificatesPEM(certPEM)
		if err != nil {
			t.Fatalf("%s parse: %v", name, err)
		}
		if len(certs) != 2 {
			t.Fatalf("%s: expected leaf+intermediate, got %d", name, len(certs))
		}
		if _, err := a.VerifyChains(certs); err != nil {
			t.Fatalf("%s verify chain: %v", name, err)
		}
		if cert.Subject.CommonName != "SN-"+name {
			t.Fatalf("%s: cn=%q", name, cert.Subject.CommonName)
		}
		switch k := pub.(type) {
		case *ecdsa.PublicKey:
			got, ok := cert.PublicKey.(*ecdsa.PublicKey)
			if !ok || !got.Equal(k) {
				t.Fatalf("%s: public key not preserved", name)
			}
		case *rsa.PublicKey:
			got, ok := cert.PublicKey.(*rsa.PublicKey)
			if !ok || !got.Equal(k) {
				t.Fatalf("%s: public key not preserved", name)
			}
		}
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
