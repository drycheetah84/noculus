package pki

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
)

// This file implements the compact JWT format used by DeviceAuthServer's
// remote provisioning flow (DeviceCert.createRegistrationJWT /
// validateJWTAndExtractClaims). Segments are URL-safe base64 WITH padding,
// matching Android's Base64.encodeToString(bytes, URL_SAFE | NO_WRAP)
// (flag 10). The decoder accepts padded and unpadded URL-safe input.

type DecodedJWT struct {
	Header       map[string]any
	Claims       map[string]any
	SigningInput string
	Signature    []byte
	Raw          string
}

func b64url(data []byte) string {
	return base64.URLEncoding.EncodeToString(data)
}

func b64urlDecode(s string) ([]byte, error) {
	if d, err := base64.URLEncoding.DecodeString(s); err == nil {
		return d, nil
	}
	if d, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return d, nil
	}
	// Some tools emit standard base64; accept it too.
	if d, err := base64.StdEncoding.DecodeString(s); err == nil {
		return d, nil
	}
	return nil, errors.New("invalid base64url segment")
}

// SignJWT signs claims with the authority's server signing key (RS256).
func (a *Authority) SignJWT(claims map[string]any) (string, error) {
	return SignJWTWithKey(a.ServerKey, map[string]any{"typ": "JWT", "alg": "RS256"}, claims)
}

// SignJWTWithKey signs an arbitrary header+claims map with RS256.
func SignJWTWithKey(key *rsa.PrivateKey, header, claims map[string]any) (string, error) {
	if key == nil {
		return "", errors.New("nil signing key")
	}
	hb, err := json.Marshal(header)
	if err != nil {
		return "", err
	}
	cb, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	signingInput := b64url(hb) + "." + b64url(cb)
	sum := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signingInput + "." + b64url(sig), nil
}

// DecodeJWT parses a compact JWT without verifying its signature.
func DecodeJWT(token string) (*DecodedJWT, error) {
	token = strings.TrimSpace(token)
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("invalid JWT format: expected 3 segments")
	}
	hb, err := b64urlDecode(parts[0])
	if err != nil {
		return nil, fmt.Errorf("header: %w", err)
	}
	cb, err := b64urlDecode(parts[1])
	if err != nil {
		return nil, fmt.Errorf("claims: %w", err)
	}
	var header, claims map[string]any
	if err := json.Unmarshal(hb, &header); err != nil {
		return nil, fmt.Errorf("header json: %w", err)
	}
	dec := json.NewDecoder(strings.NewReader(string(cb)))
	dec.UseNumber()
	if err := dec.Decode(&claims); err != nil {
		return nil, fmt.Errorf("claims json: %w", err)
	}
	var sig []byte
	if parts[2] != "" {
		sig, err = b64urlDecode(parts[2])
		if err != nil {
			return nil, fmt.Errorf("signature: %w", err)
		}
	}
	return &DecodedJWT{
		Header:       header,
		Claims:       claims,
		SigningInput: parts[0] + "." + parts[1],
		Signature:    sig,
		Raw:          token,
	}, nil
}

// ClaimString returns a string claim (or "").
func (j *DecodedJWT) ClaimString(key string) string {
	if j == nil {
		return ""
	}
	v, ok := j.Claims[key]
	if !ok {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// VerifyRS256 checks the JWT signature using RSASSA-PKCS1-v1_5 SHA-256.
func (j *DecodedJWT) VerifyRS256(pub *rsa.PublicKey) error {
	alg, _ := j.Header["alg"].(string)
	if alg != "RS256" {
		return fmt.Errorf("unexpected JWT alg %q", alg)
	}
	return VerifyRSASignaturePKCS1(pub, []byte(j.SigningInput), j.Signature, crypto.SHA256)
}

// VerifyRSASignaturePKCS1 verifies a raw RSASSA-PKCS1-v1_5 signature.
func VerifyRSASignaturePKCS1(pub *rsa.PublicKey, message, sig []byte, hash crypto.Hash) error {
	if pub == nil {
		return errors.New("nil RSA public key")
	}
	h := hash.New()
	h.Write(message)
	return rsa.VerifyPKCS1v15(pub, hash, h.Sum(nil), sig)
}

// ParseRSAPublicKeyPEM parses a PEM "PUBLIC KEY" (PKIX) or "RSA PUBLIC KEY".
func ParseRSAPublicKeyPEM(data []byte) (*rsa.PublicKey, error) {
	blk, _ := pem.Decode(data)
	if blk == nil {
		return nil, errors.New("no PEM block in public key")
	}
	return parseRSAPublicKeyDER(blk.Bytes)
}

func parseRSAPublicKeyDER(der []byte) (*rsa.PublicKey, error) {
	if k, err := x509.ParsePKIXPublicKey(der); err == nil {
		pub, ok := k.(*rsa.PublicKey)
		if !ok {
			return nil, errors.New("public key is not RSA")
		}
		return pub, nil
	}
	if pub, err := x509.ParsePKCS1PublicKey(der); err == nil {
		return pub, nil
	}
	return nil, errors.New("cannot parse RSA public key")
}

// ParseCertificateLoose parses a certificate given as PEM, standard base64 DER,
// or URL-safe base64 DER (the format DeviceAuth uses for drk_cert, flag 8).
func ParseCertificateLoose(s string) (*x509.Certificate, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("empty certificate")
	}
	if strings.Contains(s, "BEGIN CERTIFICATE") {
		blk, _ := pem.Decode([]byte(s))
		if blk == nil {
			return nil, errors.New("invalid certificate PEM")
		}
		return x509.ParseCertificate(blk.Bytes)
	}
	compact := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\n', '\r', '\t':
			return -1
		}
		return r
	}, s)
	for _, enc := range []*base64.Encoding{base64.URLEncoding, base64.RawURLEncoding, base64.StdEncoding, base64.RawStdEncoding} {
		if der, err := enc.DecodeString(compact); err == nil {
			if cert, err := x509.ParseCertificate(der); err == nil {
				return cert, nil
			}
		}
	}
	return nil, errors.New("cannot decode certificate (tried PEM and base64 variants)")
}
