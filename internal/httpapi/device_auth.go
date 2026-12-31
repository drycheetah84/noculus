package httpapi

import (
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/pki"
	"github.com/quest-private/meta-backend/internal/store"
)

// DeviceAuthServer protocol reversed from DeviceAuthServer_DeviceAuthServer.apk:
//   POST /ota_request        ChallengeRequest -> ChallengeResponse
//   POST /login_request      ChallengeRequest -> ChallengeResponse
//   POST /register           RegisterRequest  -> {success: bool}
//   POST /login              LoginRequest     -> LoginResponse {access_token, device_ent_id, session_ttl}
//   POST /remote_provisioning_registration_request /remote_provisioning_register (DRK/DI3 registration packages)
// All payloads are JSON (Gson / Volley JsonObjectRequest) to graph.facebook-hardware.com.

const challengeTTL = 10 * time.Minute

type challengeResponse struct {
	Challenge          string `json:"challenge"`
	SignatureAlgorithm string `json:"signature_algorithm"`
}

func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

// headsetModel is the code name of the headset that sends a request, or "" if
// its app doesn't say.
func headsetModel(r *http.Request) string {
	switch ua := r.UserAgent(); {
	case strings.Contains(ua, "Quest 2") || strings.Contains(ua, "hollywood"):
		return "hollywood"
	case strings.Contains(ua, "Quest 3 ") || strings.Contains(ua, "eureka"):
		return "eureka"
	}
	return ""
}

func (s *Server) issueChallenge(r *http.Request, fingerprint, serial string) (string, error) {
	model := headsetModel(r)
	if devs, err := s.Store.ListDevicesBySerial(r.Context(), serial, 1); model == "" && err == nil && len(devs) > 0 {
		model = devs[0].Model
	}
	if model == "" {
		model = "eureka"
	}
	challengeBody := map[string]any{
		"device_id":   serial,
		"device_type": model,
		"nonce":       randomToken(16),
		"use_domain":  true,
	}
	raw, err := json.Marshal(challengeBody)
	if err != nil {
		return "", err
	}
	challenge := base64.StdEncoding.EncodeToString(raw)
	if err := s.Store.CreateChallenge(r.Context(), challenge, fingerprint, serial, time.Now().Add(challengeTTL)); err != nil {
		return "", err
	}
	return challenge, nil
}

func certPEM(c *x509.Certificate) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw}))
}

func (s *Server) handleOTARequestChallenge(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AccessToken        string `json:"access_token"`
		DeviceAccessToken  string `json:"device_access_token"`
		TargetDeviceSerial string `json:"target_device_serial"`
		OTAProtocolVersion int    `json:"ota_protocol_version"`
	}
	if err := decodeJSONBody(r, &req, 1<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad request: "+err.Error(), "OAuthException", 400)
		return
	}
	// Device access token if supplied should resolve to a session; app access_token only needs to be present.
	if req.DeviceAccessToken != "" {
		if _, err := s.Auth.Resolve(r.Context(), req.DeviceAccessToken); err != nil {
			writeAPIError(w, http.StatusUnauthorized, "invalid device access token", "OAuthException", 190)
			return
		}
	} else if strings.TrimSpace(req.AccessToken) == "" {
		writeAPIError(w, http.StatusBadRequest, "missing access_token", "OAuthException", 190)
		return
	}
	challenge, err := s.issueChallenge(r, "", req.TargetDeviceSerial)
	if err != nil {
		s.Log.Error("ota_request challenge failed", "err", err)
		writeAPIError(w, http.StatusInternalServerError, "could not create challenge", "ServerError", 500)
		return
	}
	writeJSON(w, http.StatusOK, challengeResponse{Challenge: challenge, SignatureAlgorithm: "sha256WithRSAEncryption"})
}

func (s *Server) handleLoginRequestChallenge(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AccessToken         string   `json:"access_token"`
		AuthProtocolVersion int      `json:"auth_protocol_version"`
		DeviceCertificate   string   `json:"device_certificate"`
		SupportedAlgorithms []string `json:"supported_algorithms"`
	}
	if err := decodeJSONBody(r, &req, 1<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad request: "+err.Error(), "OAuthException", 400)
		return
	}
	if strings.TrimSpace(req.DeviceCertificate) == "" {
		writeAPIError(w, http.StatusBadRequest, "missing device_certificate", "OAuthException", 400)
		return
	}
	cert, err := pki.ParseCertificateLoose(req.DeviceCertificate)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid device_certificate", "OAuthException", 400)
		return
	}
	fp := pki.FingerprintSHA256(cert)
	challenge, err := s.issueChallenge(r, fp, cert.Subject.CommonName)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "could not create challenge", "ServerError", 500)
		return
	}
	writeJSON(w, http.StatusOK, challengeResponse{Challenge: challenge, SignatureAlgorithm: "sha256WithRSAEncryption"})
}

type registerRequest struct {
	AccessToken         string   `json:"access_token"`
	AuthProtocolVersion int      `json:"auth_protocol_version"`
	DeviceCertificates  []string `json:"device_certificates"`
}

func (s *Server) handleDeviceRegister(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if err := decodeJSONBody(r, &req, 4<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad request: "+err.Error(), "OAuthException", 400)
		return
	}
	if len(req.DeviceCertificates) == 0 {
		writeAPIError(w, http.StatusBadRequest, "missing device_certificates", "OAuthException", 400)
		return
	}
	// Device sends up to two PEMs (INSECURE + SECURE). Accept any chain anchored in our private root CA.
	registered := 0
	var lastErr error
	for _, pemStr := range req.DeviceCertificates {
		certs, err := pki.ParseCertificatesPEM([]byte(pemStr))
		if err != nil { // the headset sends base64 without the PEM lines
			var one *x509.Certificate
			if one, err = pki.ParseCertificateLoose(pemStr); err == nil {
				certs = []*x509.Certificate{one}
			}
		}
		if err != nil {
			lastErr = err
			continue
		}
		leaf, err := s.PKI.VerifyChains(certs)
		if err != nil {
			lastErr = err
			continue
		}
		fp := pki.FingerprintSHA256(leaf)
		var deviceID string
		if existing, err := s.Store.CertificateByFingerprint(r.Context(), fp); err == nil {
			deviceID = existing.DeviceID
		} else if errors.Is(err, store.ErrNotFound) {
			// Find a device with this serial or create a new one.
			dev, err := s.findOrCreateDeviceForCert(r, leaf.Subject.CommonName, fp)
			if err != nil {
				lastErr = err
				continue
			}
			deviceID = dev.ID
			rec := store.DeviceCertificate{
				DeviceID: deviceID, FingerprintSHA256: fp, Subject: leaf.Subject.CommonName, SerialHex: pki.SerialHex(leaf),
				CertPEM: certPEM(leaf), CAFingerprint: pki.FingerprintSHA256(s.PKI.InterCert), ExpiresAt: leaf.NotAfter,
			}
			if err := s.Store.AddDeviceCertificate(r.Context(), rec); err != nil && !store.IsDuplicate(err) {
				lastErr = err
				continue
			}
		} else {
			lastErr = err
			continue
		}
		if deviceID != "" {
			registered++
		}
	}
	if registered == 0 {
		msg := "no certificate chain anchored in private root CA was supplied"
		if lastErr != nil {
			msg += ": " + lastErr.Error()
		}
		writeAPIError(w, http.StatusBadRequest, msg, "OAuthException", 400)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) findOrCreateDeviceForCert(r *http.Request, serial, fp string) (store.Device, error) {
	// Reuse an existing device if a certificate for the same serial was previously registered.
	devs, err := s.Store.ListDevicesBySerial(r.Context(), serial, 1)
	model := headsetModel(r)
	if err == nil && len(devs) > 0 {
		if model != "" && model != devs[0].Model { // a phone registered it without knowing
			devs[0].Model = model
			err = s.Store.SetDeviceModel(r.Context(), devs[0].ID, model)
		}
		return devs[0], err
	}
	meta, _ := json.Marshal(map[string]any{"first_cert_fingerprint": fp})
	return s.Store.CreateDevice(r.Context(), model, serial, "", meta)
}

func (s *Server) handleDeviceLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AccessToken         string `json:"access_token"`
		AuthProtocolVersion int    `json:"auth_protocol_version"`
		Challenge           string `json:"challenge"`
		DeviceCertificate   string `json:"device_certificate"`
		ExistingDeviceEntID string `json:"existing_device_ent_id"`
		SignedChallenge     string `json:"signed_challenge"`
		SocSerial           string `json:"soc_serial"`
	}
	if err := decodeJSONBody(r, &req, 4<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad request: "+err.Error(), "OAuthException", 400)
		return
	}
	if req.Challenge == "" || req.DeviceCertificate == "" || req.SignedChallenge == "" {
		writeAPIError(w, http.StatusBadRequest, "challenge, device_certificate and signed_challenge are required", "OAuthException", 400)
		return
	}
	cert, err := pki.ParseCertificateLoose(req.DeviceCertificate)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid device_certificate", "OAuthException", 400)
		return
	}
	// The headset is whoever its certificate names, so it must come from this
	// server. A certificate from Meta's factory proves nothing here.
	if _, err := s.PKI.VerifyChains([]*x509.Certificate{cert}); err != nil {
		writeAPIError(w, http.StatusUnauthorized, "device_certificate was not issued by this server", "OAuthException", 190)
		return
	}
	fp := pki.FingerprintSHA256(cert)
	challengeFP, _, err := s.Store.ConsumeChallenge(r.Context(), req.Challenge)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "challenge unknown, expired or already used", "OAuthException", 190)
		return
	}
	if challengeFP != "" && challengeFP != fp {
		writeAPIError(w, http.StatusUnauthorized, "challenge was issued for a different certificate", "OAuthException", 190)
		return
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(req.SignedChallenge))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "signed_challenge is not valid base64", "OAuthException", 400)
		return
	}
	// Every challenge says use_domain, which makes the headset sign an HMAC of
	// it (DeviceCert.hmacMessageByDomain) instead of the challenge itself.
	mac := hmac.New(sha256.New, []byte("DEVICE_AUTH"))
	mac.Write([]byte(req.Challenge))
	if err := pki.VerifyChallengeSignature(cert, string(mac.Sum(nil)), sig, crypto.SHA256); err != nil {
		writeAPIError(w, http.StatusUnauthorized, "challenge signature verification failed", "OAuthException", 190)
		return
	}
	if certRecord, err := s.Store.CertificateByFingerprint(r.Context(), fp); err == nil {
		if certRecord.RevokedAt != nil {
			writeAPIError(w, http.StatusUnauthorized, "device certificate revoked", "OAuthException", 190)
			return
		}
	}
	// Resolve device: certificate fingerprint → serial number in the certificate.
	// existing_device_ent_id is only what the caller says and is ignored.
	var dev store.Device
	found := false
	if rec, err := s.Store.CertificateByFingerprint(r.Context(), fp); err == nil {
		if d, err := s.Store.DeviceByID(r.Context(), rec.DeviceID); err == nil {
			dev, found = d, true
		}
	}
	if !found {
		d, err := s.findOrCreateDeviceForCert(r, cert.Subject.CommonName, fp)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "could not create device record", "ServerError", 500)
			return
		}
		dev, found = d, true
	}
	if _, err := s.Store.CertificateByFingerprint(r.Context(), fp); errors.Is(err, store.ErrNotFound) {
		rec := store.DeviceCertificate{
			DeviceID: dev.ID, FingerprintSHA256: fp, Subject: cert.Subject.CommonName, SerialHex: pki.SerialHex(cert),
			CertPEM: certPEM(cert), CAFingerprint: pki.FingerprintSHA256(s.PKI.InterCert), ExpiresAt: cert.NotAfter,
		}
		if err := s.Store.AddDeviceCertificate(r.Context(), rec); err != nil && !store.IsDuplicate(err) {
			s.Log.Error("add login cert failed", "err", err)
		}
	}
	if req.SocSerial != "" {
		_ = s.Store.UpdateDeviceSocSerial(r.Context(), dev.ID, req.SocSerial)
	}
	_ = s.Store.TouchDevice(r.Context(), dev.ID)

	// If the login carries a user's access token, the headset is that user's
	// unless it already belongs to somebody.
	if req.AccessToken != "" {
		if p, err := s.Auth.Resolve(r.Context(), req.AccessToken); err == nil && p.User != nil && !p.Delegated() {
			_, _ = s.Store.ClaimDevice(r.Context(), dev.ID, p.User.ID)
		}
	}

	ttl := s.Cfg.DeviceSessionTTL
	token, err := s.Auth.CreateDeviceSession(r.Context(), dev.ID, ttl)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "could not create device session", "ServerError", 500)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  token,
		"device_ent_id": dev.DeviceEntID,
		"session_ttl":   int(ttl.Seconds()),
	})
}

// handlePing answers connectivity checks. With a token it also tells the
// headset whether that token is still good.
// appOnlyToken is what system apps send while nobody is signed in: an app's id
// without a session, "OC|1645408385501963|".
var appOnlyToken = regexp.MustCompile(`^OC\|\d+\|$`)

// handlePing tells the headset that its server can be reached. CompanionServer
// (WifiModule.tryConnectToInternet) takes any answer but 200 for no internet.
func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	if t := s.requestToken(r); t != "" && !appOnlyToken.MatchString(t) {
		if _, err := s.principalFromRequest(r); err != nil {
			writeAPIError(w, http.StatusUnauthorized, "invalid access token", "OAuthException", 190)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}
