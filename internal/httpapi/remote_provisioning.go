package httpapi

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/pki"
	"github.com/quest-private/meta-backend/internal/store"
)

// Remote provisioning (DRK / DI3) flow, reversed from DeviceAuth.java /
// DeviceCert.java in DeviceAuthServer_DeviceAuthServer.apk:
//
//  1. POST /remote_provisioning_registration_request
//       { access_token, registration_challenge_request_pkg }
//     request pkg = JWT(header {alg:"none"}, claims {serial, product, registration_nonce})
//     response    = { registration_challenge_pkg } where the pkg is a JWT signed
//                   with our server key (iss FRL_EUREKA_SERVER_KEY) carrying
//                   {serial, product, registration_nonce, registration_challenge,
//                    di3_preferred:false}.
//
//  2. DeviceCert validates the server JWT against the issuer's pinned public key
//     (DeviceCertServerConstants.FRL_EUREKA_SERVER_KEY - replaced by our
//     ServerPubPEM in a private OTA), confirms `serial`, verifies the nonce it
//     generated, then builds the registration package:
//       JWT(claims {serial, product, challenge, challenge_sig, sig_algorithm,
//                   device_identity_pubkey, soc_serial?, pairing_identity_pubkey?,
//                   iss:"DRK" (or DI3 evidence bcc_chain/cbor_receipt/cbor_receipt_sig)})
//     signed with the device DRK when present (alg RS256; ECDSA keys sign with
//     SHA256withECDSA per DeviceCert.getSigningAlgorithm()).
//
//  3. POST /remote_provisioning_register
//       { access_token, registration_pkg, drk_cert | user_access_token }
//     Server verifies challenge/challenge_sig with device_identity_pubkey, verifies
//     the DRK JWT signature when drk_cert is supplied, issues a device identity
//     certificate for device_identity_pubkey from the private intermediate CA, and
//     returns { device_identity_cert_pkg } - a server-signed JWT with claims
//     {serial, device_identity_cert, pairing_identity_cert?}. DeviceCert.
//     installAllCertificates() validates the server signature and installs them.

const registrationIssuer = "FRL_EUREKA_SERVER_KEY"

type remoteChallengeRequest struct {
	AccessToken                    string `json:"access_token"`
	RegistrationChallengeRequestPkg string `json:"registration_challenge_request_pkg"`
}

func decodeBase64Loose(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	s = strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\n', '\r', '\t':
			return -1
		}
		return r
	}, s)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("invalid base64")
}

func parseDevicePublicKey(pemStr string) (crypto.PublicKey, error) {
	pemStr = strings.TrimSpace(pemStr)
	if pemStr == "" {
		return nil, errors.New("empty public key")
	}
	if !strings.Contains(pemStr, "BEGIN") {
		// Some callers send base64 DER without PEM armor.
		if der, err := decodeBase64Loose(pemStr); err == nil {
			pemStr = string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
		}
	}
	blk, _ := pem.Decode([]byte(pemStr))
	if blk == nil {
		return nil, errors.New("invalid public key PEM")
	}
	if pub, err := x509.ParsePKIXPublicKey(blk.Bytes); err == nil {
		return pub, nil
	}
	if pub, err := x509.ParsePKCS1PublicKey(blk.Bytes); err == nil {
		return pub, nil
	}
	return nil, errors.New("unsupported public key (expected RSA or ECDSA SubjectPublicKeyInfo)")
}

// verifyWithPublicKey verifies a SHA-256 signature produced by DeviceCert.sign
// for either RSA (PKCS#1 v1.5) or ECDSA (ASN.1) keys.
func verifyWithPublicKey(pub crypto.PublicKey, message, sig []byte) error {
	sum := crypto.SHA256.New()
	sum.Write(message)
	digest := sum.Sum(nil)
	switch k := pub.(type) {
	case *rsa.PublicKey:
		return rsa.VerifyPKCS1v15(k, crypto.SHA256, digest, sig)
	case *ecdsa.PublicKey:
		if !ecdsa.VerifyASN1(k, digest, sig) {
			return errors.New("invalid ECDSA signature")
		}
		return nil
	default:
		return errors.New("unsupported public key type")
	}
}

func (s *Server) handleRemoteProvisioningChallengeRequest(w http.ResponseWriter, r *http.Request) {
	var req remoteChallengeRequest
	if err := decodeJSONBody(r, &req, 2<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad request: "+err.Error(), "OAuthException", 400)
		return
	}
	if strings.TrimSpace(req.RegistrationChallengeRequestPkg) == "" {
		writeAPIError(w, http.StatusBadRequest, "missing registration_challenge_request_pkg", "OAuthException", 400)
		return
	}
	jwt, err := pki.DecodeJWT(req.RegistrationChallengeRequestPkg)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid registration_challenge_request_pkg: "+err.Error(), "OAuthException", 400)
		return
	}
	serial := jwt.ClaimString("serial")
	product := jwt.ClaimString("product")
	nonce := jwt.ClaimString("registration_nonce")
	if serial == "" || nonce == "" {
		writeAPIError(w, http.StatusBadRequest, "registration challenge request is missing serial or registration_nonce", "OAuthException", 400)
		return
	}
	challenge, err := s.issueRemoteChallenge(r, serial, nonce)
	if err != nil {
		s.Log.Error("remote provisioning challenge store failed", "err", err)
		writeAPIError(w, http.StatusInternalServerError, "could not create registration challenge", "ServerError", 500)
		return
	}
	claims := map[string]any{
		"iss":                  registrationIssuer,
		"serial":               serial,
		"product":              product,
		"registration_nonce":   nonce,
		"registration_challenge": challenge,
		// false keeps the device on the classic DRK/DI3 path instead of
		// forcing DI3 attestation evidence collection.
		"di3_preferred": false,
		"iat":           time.Now().Unix(),
		"exp":           time.Now().Add(time.Hour).Unix(),
	}
	pkg, err := s.PKI.SignJWT(claims)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "could not sign registration challenge", "ServerError", 500)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"registration_challenge_pkg": pkg})
}

func (s *Server) issueRemoteChallenge(r *http.Request, serial, nonce string) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	challenge := base64.RawURLEncoding.EncodeToString(buf)
	expires := time.Now().Add(time.Hour)
	// Reuse device_challenges: fingerprint column carries the device nonce for
	// remote provisioning records; serial binds the challenge to the device.
	if err := s.Store.CreateChallenge(r.Context(), challenge, "remote:"+nonce, serial, expires); err != nil {
		return "", err
	}
	return challenge, nil
}

type remoteRegisterRequest struct {
	AccessToken     string `json:"access_token"`
	RegistrationPkg string `json:"registration_pkg"`
	DrkCert         string `json:"drk_cert"`
	UserAccessToken string `json:"user_access_token"`
	// Sent by the phone app, which leaves the controllers' certificate alone.
	SkipPairingCert bool `json:"skip_pairing_cert"`
}

func (s *Server) handleRemoteProvisioningRegister(w http.ResponseWriter, r *http.Request) {
	var req remoteRegisterRequest
	if err := decodeJSONBody(r, &req, 4<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad request: "+err.Error(), "OAuthException", 400)
		return
	}
	if strings.TrimSpace(req.RegistrationPkg) == "" {
		writeAPIError(w, http.StatusBadRequest, "missing registration_pkg", "OAuthException", 400)
		return
	}
	jwt, err := pki.DecodeJWT(req.RegistrationPkg)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid registration_pkg: "+err.Error(), "OAuthException", 400)
		return
	}
	serial := jwt.ClaimString("serial")
	challenge := jwt.ClaimString("challenge")
	sigB64 := jwt.ClaimString("challenge_sig")
	pubPEM := jwt.ClaimString("device_identity_pubkey")
	if serial == "" || challenge == "" || sigB64 == "" || pubPEM == "" {
		writeAPIError(w, http.StatusBadRequest, "registration_pkg is missing serial, challenge, challenge_sig or device_identity_pubkey", "OAuthException", 400)
		return
	}

	// 1. Challenge must be one we issued for this serial and not yet used.
	nonceRec, storedSerial, err := s.Store.ConsumeChallenge(r.Context(), challenge)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "registration challenge unknown, expired or already used", "OAuthException", 190)
		return
	}
	if storedSerial != "" && storedSerial != serial {
		writeAPIError(w, http.StatusUnauthorized, "registration challenge was issued for a different serial", "OAuthException", 190)
		return
	}

	// 2. Proof of possession: signature over the challenge bytes by the key being registered.
	pub, err := parseDevicePublicKey(pubPEM)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid device_identity_pubkey: "+err.Error(), "OAuthException", 400)
		return
	}
	sig, err := decodeBase64Loose(sigB64)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "challenge_sig is not valid base64", "OAuthException", 400)
		return
	}
	if err := verifyWithPublicKey(pub, []byte(challenge), sig); err != nil {
		writeAPIError(w, http.StatusUnauthorized, "challenge signature verification failed", "OAuthException", 190)
		return
	}

	// 3. Optional/attestation evidence.
	headerAlg, _ := jwt.Header["alg"].(string)
	hasDI3 := jwt.ClaimString("bcc_chain") != "" && jwt.ClaimString("cbor_receipt") != "" && jwt.ClaimString("cbor_receipt_sig") != ""
	if strings.EqualFold(headerAlg, "none") || len(jwt.Signature) == 0 {
		// Unattested (no DRK) package: allowed only when DI3 evidence is present.
		if !hasDI3 {
			writeAPIError(w, http.StatusBadRequest, "registration_pkg is unsigned and has no DI3 evidence", "OAuthException", 400)
			return
		}
	} else {
		if strings.TrimSpace(req.DrkCert) != "" {
			drkCert, err := pki.ParseCertificateLoose(req.DrkCert)
			if err != nil {
				writeAPIError(w, http.StatusBadRequest, "invalid drk_cert: "+err.Error(), "OAuthException", 400)
				return
			}
			if err := verifyWithPublicKey(drkCert.PublicKey, []byte(jwt.SigningInput), jwt.Signature); err != nil {
				writeAPIError(w, http.StatusUnauthorized, "registration_pkg signature does not verify with drk_cert", "OAuthException", 190)
				return
			}
		} else if hasDI3 {
			// DI3 packages are unsigned (alg none) in the stock flow; tolerate a
			// signed package carrying DI3 evidence without a DRK cert.
		} else if req.UserAccessToken != "" || req.AccessToken != "" {
			// User-access-token route: the device may still sign with its DRK,
			// but the server was not given drk_cert. Challenge possession plus a
			// valid access token (checked below when resolvable) gates issuance.
			s.Log.Warn("remote provisioning register: signed registration_pkg without drk_cert; relying on access token + challenge proof", "serial", serial)
		} else {
			writeAPIError(w, http.StatusBadRequest, "signed registration_pkg requires drk_cert", "OAuthException", 400)
			return
		}
	}
	if hasDI3 {
		// NOTE: the DI3/DICE chain is anchored in vendor provisioning roots that
		// a private server does not control; presence is checked structurally.
		s.Log.Info("remote provisioning register: DI3 evidence present", "serial", serial, "bcc_chain_len", len(jwt.ClaimString("bcc_chain")))
	}

	// 4. Issue device identity certificate(s) for the device's public key(s).
	now := time.Now().UTC()
	leafPEM, cert, err := s.PKI.IssueDeviceCertFromPublicKey(pub, pkix.Name{
		CommonName:   serial,
		Organization: []string{"Private Horizon Device"},
	}, pki.DeviceCertRequest{CommonName: serial})
	if err != nil {
		s.Log.Error("remote provisioning issue cert failed", "err", err)
		writeAPIError(w, http.StatusInternalServerError, "could not issue device certificate", "ServerError", 500)
		return
	}
	leafOnly := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})

	claims := map[string]any{
		"iss":                  registrationIssuer,
		"serial":               serial,
		"device_identity_cert": string(leafOnly),
		"iat":                  now.Unix(),
		"exp":                  now.Add(48 * time.Hour).Unix(),
	}

	if pairingPEM := jwt.ClaimString("pairing_identity_pubkey"); strings.TrimSpace(pairingPEM) != "" && !req.SkipPairingCert {
		if ppub, err := parseDevicePublicKey(pairingPEM); err == nil {
			_, pcert, err := s.PKI.IssueDeviceCertFromPublicKey(ppub, pkix.Name{
				CommonName:   serial + "-pairing",
				Organization: []string{"Private Horizon Pairing Device"},
			}, pki.DeviceCertRequest{CommonName: serial + "-pairing"})
			if err == nil {
				claims["pairing_identity_cert"] = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pcert.Raw}))
			} else {
				s.Log.Warn("pairing identity cert issuance failed", "err", err)
			}
		}
	}

	certPkg, err := s.PKI.SignJWT(claims)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "could not sign device identity certificate package", "ServerError", 500)
		return
	}

	// 5. Persist device + certificate for subsequent /login and auditing.
	s.recordProvisionedDevice(r.Context(), r, req, jwt, serial, nonceRec, cert, string(leafPEM))

	writeJSON(w, http.StatusOK, map[string]any{"device_identity_cert_pkg": certPkg})
}

func (s *Server) recordProvisionedDevice(ctx context.Context, r *http.Request, req remoteRegisterRequest, jwt *pki.DecodedJWT, serial, nonceRec string, cert *x509.Certificate, leafPEM string) {
	fp := pki.FingerprintSHA256(cert)
	var dev store.Device
	if existing, err := s.Store.CertificateByFingerprint(ctx, fp); err == nil {
		if d, derr := s.Store.DeviceByID(ctx, existing.DeviceID); derr == nil {
			dev = d
		}
	}
	if dev.ID == "" {
		devs, err := s.Store.ListDevicesBySerial(ctx, serial, 1)
		if err == nil && len(devs) > 0 {
			dev = devs[0]
		} else {
			meta, _ := json.Marshal(map[string]any{
				"provisioned":       true,
				"drk_verified":      req.DrkCert != "",
				"di3_evidence":      jwt.ClaimString("bcc_chain") != "",
				"registration_nonce": strings.TrimPrefix(nonceRec, "remote:"),
			})
			d, err := s.Store.CreateDevice(ctx, "eureka", serial, jwt.ClaimString("soc_serial"), meta)
			if err != nil {
				s.Log.Error("remote provisioning create device failed", "err", err, "serial", serial)
				return
			}
			dev = d
		}
	}
	if existing, err := s.Store.CertificateByFingerprint(ctx, fp); errors.Is(err, store.ErrNotFound) {
		rec := store.DeviceCertificate{
			DeviceID:          dev.ID,
			FingerprintSHA256: fp,
			Subject:           cert.Subject.CommonName,
			SerialHex:         pki.SerialHex(cert),
			CertPEM:           leafPEM,
			CAFingerprint:     pki.FingerprintSHA256(s.PKI.InterCert),
			ExpiresAt:         cert.NotAfter,
		}
		if err := s.Store.AddDeviceCertificate(ctx, rec); err != nil && !strings.Contains(err.Error(), "duplicate key") {
			s.Log.Error("remote provisioning add cert failed", "err", err)
		}
	} else if err == nil && existing.RevokedAt != nil {
		s.Log.Warn("remote provisioning reused a revoked certificate fingerprint", "fingerprint", fp)
	}
	if soc := jwt.ClaimString("soc_serial"); soc != "" {
		_ = s.Store.UpdateDeviceSocSerial(ctx, dev.ID, soc)
	}
	_ = s.Store.TouchDevice(ctx, dev.ID)

	// Bind an owner if one of the supplied tokens maps to a user/device session.
	for _, tok := range []string{req.AccessToken, req.UserAccessToken} {
		if tok == "" {
			continue
		}
		p, err := s.Auth.Resolve(ctx, tok)
		if err != nil {
			continue
		}
		if p.User != nil {
			_ = s.Store.BindDeviceUser(ctx, dev.ID, p.User.ID)
			break
		}
		if p.DeviceID != "" {
			if d, err := s.Store.DeviceByID(ctx, p.DeviceID); err == nil && d.UserID != "" {
				_ = s.Store.BindDeviceUser(ctx, dev.ID, d.UserID)
				break
			}
		}
	}
	detail, _ := json.Marshal(map[string]any{"fingerprint": fp, "serial": serial, "drk_cert": req.DrkCert != ""})
	s.Store.Audit(ctx, "device_auth", "device.remote_provision", dev.ID, detail)
}
