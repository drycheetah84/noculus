package httpapi

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/graphapi"
	"github.com/quest-private/meta-backend/internal/store"
)

// First sign-in of a headset (FirstTimeNux). The headset asks for a code,
// shows it with the address of a page, and polls until somebody signed in on
// that page and approved the code.

const (
	deviceCodeLife = 15 * time.Minute
	devicePollSecs = 5

	// Error codes FirstTimeNux compares (GraphAPIErrorCodes in its bundle).
	codeAuthPending = 3759001
	codeExpired     = 3759012
	codeDenied      = 3759007
)

//go:embed device.html
var devicePage string

// userCode is short enough to type and has no look-alike characters.
func userCode() (string, error) {
	const alphabet = "BCDFGHJKLMNPQRSTVWXZ"
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	out := make([]byte, 8)
	for i, c := range b {
		out[i] = alphabet[int(c)%len(alphabet)] // slightly uneven, 34 bits of entropy
	}
	return string(out[:4]) + "-" + string(out[4:]), nil
}

func cleanUserCode(s string) string {
	s = strings.ToUpper(strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' {
			return -1
		}
		return r
	}, s))
	if len(s) != 8 {
		return ""
	}
	return s[:4] + "-" + s[4:]
}

func deviceCodeID(code string) string { return "dc:" + hexHash(code) }

// writeDeviceError uses the codes the poller tells apart. Its reader looks at
// code or error_subcode depending on the API flavour.
func writeDeviceError(w http.ResponseWriter, message string, code int) {
	writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": message, "type": "OAuthException", "code": code, "error_subcode": code, "is_transient": code == codeAuthPending}})
}

func (s *Server) handleDeviceCode(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	key := "devicecode|" + clientIP(r)
	if !s.codes.Allow(key) {
		writeAPIError(w, http.StatusTooManyRequests, "too many codes requested; try again later", "OAuthException", 613)
		return
	}
	s.codes.Fail(key)
	ctx := r.Context()
	var info struct {
		Target string `json:"target_product"`
		Token  string `json:"device_access_token"`
	}
	_ = json.Unmarshal([]byte(formOrJSON(r, "device_info")), &info)
	data := map[string]any{"product": clip(info.Target, 60)}
	if p, err := s.Auth.Resolve(ctx, info.Token); info.Token != "" && err == nil && p.DeviceID != "" {
		if d, err := s.Store.DeviceByID(ctx, p.DeviceID); err == nil {
			data["device_id"], data["device"] = d.ID, d.Model
			if n := len(d.Serial); n > 4 {
				data["device"] = d.Model + " …" + d.Serial[n-4:]
			}
		}
	}
	secret := strings.TrimPrefix(requestID(), "req-") + strings.TrimPrefix(requestID(), "req-")
	code, err := userCode()
	if err == nil {
		data["secret"] = hexHash(secret)
		_, err = s.Store.PutRecord(ctx, store.Record{ID: "uc:" + code, Kind: "device_code", Status: "PENDING", Data: data}, deviceCodeLife)
	}
	if err == nil {
		_, err = s.Store.PutRecord(ctx, store.Record{ID: deviceCodeID(secret), Kind: "device_code_ref", Subject: "uc:" + code}, deviceCodeLife)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page := s.Cfg.PublicBaseURL + "/device"
	full := page + "?user_code=" + url.QueryEscape(code)
	out := map[string]any{"device_code": secret, "code": secret, "user_code": code, "verification_uri": page, "verification_uri_complete": full,
		"verification_url": page, "qr_uri": full, "expires_in": int(deviceCodeLife.Seconds()), "interval": devicePollSecs,
		"has_linked_fb_account": false, "has_migrated": true, "obfuscated_email": "", "oc_user_alias": ""}
	if id := formOrJSON(r, "user_id"); id != "" {
		if u, err := s.Store.UserByOculusID(ctx, id); err == nil && data["device_id"] != nil {
			if on, err := s.Store.UserOnDevice(ctx, asStringAny(data["device_id"]), u.ID); err == nil && on {
				out["oc_user_alias"], out["obfuscated_email"] = u.Username, maskEmail(u.Email)
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func maskEmail(e string) string {
	at := strings.IndexByte(e, '@')
	if at < 1 {
		return ""
	}
	return e[:1] + "•••" + e[at:]
}

// formOrJSON reads one field of a form, multipart or query request.
func formOrJSON(r *http.Request, k string) string {
	if v := r.FormValue(k); v != "" {
		return v
	}
	if r.MultipartForm != nil && len(r.MultipartForm.Value[k]) > 0 {
		return r.MultipartForm.Value[k][0]
	}
	return ""
}

func (s *Server) handleDeviceCodeStatus(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	ctx := r.Context()
	secret := formOrJSON(r, "device_code")
	if secret == "" {
		secret = formOrJSON(r, "code")
	}
	ref, err := s.Store.RecordByID(ctx, "device_code_ref", deviceCodeID(secret))
	if errors.Is(err, store.ErrNotFound) {
		writeDeviceError(w, "the code has expired", codeExpired)
		return
	}
	var c store.Record
	if err == nil {
		c, err = s.Store.RecordByID(ctx, "device_code", ref.Subject)
	}
	if errors.Is(err, store.ErrNotFound) {
		writeDeviceError(w, "the code has expired", codeExpired)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	switch c.Status {
	case "PENDING":
		writeDeviceError(w, "waiting for the code to be approved", codeAuthPending)
		return
	case "DENIED":
		writeDeviceError(w, "the sign-in was denied", codeDenied)
		return
	}
	if _, err := s.Store.TakeRecord(ctx, "device_code", c.ID); err != nil { // one token per code
		writeDeviceError(w, "the code has expired", codeExpired)
		return
	}
	u, err := s.Store.UserByID(ctx, asStringAny(c.Data["approved_by"]))
	if err != nil || u.Disabled {
		writeDeviceError(w, "the account is not available", codeDenied)
		return
	}
	device := asStringAny(c.Data["device_id"])
	token, err := s.Auth.IssueUserToken(ctx, u.ID, device, "user", s.Cfg.SessionTTL)
	if err == nil && device != "" {
		err = s.joinDevice(r, device, u.ID)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	detail, _ := json.Marshal(map[string]any{"device": device})
	s.Store.Audit(ctx, u.ID, "user.device_code_login", u.ID, detail)
	writeJSON(w, http.StatusOK, map[string]any{"access_token": token, "account_id": u.OculusID, "frl_user_id": u.OculusID, "user_id": u.OculusID,
		"is_salsa": false, "salsa_status": false, "expires_in": int(s.Cfg.SessionTTL.Seconds()), "token_type": "bearer"})
}

// joinDevice puts a user on a headset; the first one becomes its owner.
func (s *Server) joinDevice(r *http.Request, device, user string) error {
	d, err := s.Store.DeviceByID(r.Context(), device)
	if err != nil {
		return err
	}
	if d.UserID == "" {
		return s.Store.BindDeviceUser(r.Context(), device, user)
	}
	if d.UserID != user {
		return s.Store.AddDeviceUser(r.Context(), device, user, "")
	}
	return nil
}

func (s *Server) handleDevicePage(w http.ResponseWriter, r *http.Request) {
	nonce := strings.TrimPrefix(requestID(), "req-")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'; font-src 'self'; img-src 'self'; style-src 'self' 'nonce-"+nonce+"'; script-src 'nonce-"+nonce+"'")
	reg := "closed"
	if s.Cfg.RegistrationOpen {
		reg = "open"
		if s.Cfg.RegistrationCode != "" {
			reg = "invite"
		}
	}
	_, _ = w.Write([]byte(strings.NewReplacer("{{NONCE}}", nonce, "{{REGISTRATION}}", reg).Replace(devicePage)))
}

type deviceApproval struct {
	Code     string `json:"user_code"`
	Action   string `json:"action"` // "look", "approve" or "deny"
	Login    string `json:"login"`
	Password string `json:"password"`

	Register bool   `json:"register"`
	Email    string `json:"email"`
	Username string `json:"username"`
	Name     string `json:"display_name"`
	Invite   string `json:"invite_code"`
}

func (s *Server) handleDeviceApprove(w http.ResponseWriter, r *http.Request) {
	var req deviceApproval
	if err := decodeJSONBody(r, &req, 1<<16); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	ctx, key := r.Context(), "devicecodeguess|"+clientIP(r)
	if !s.codes.Allow(key) {
		writeAPIError(w, http.StatusTooManyRequests, "too many wrong codes; try again later", "TooManyRequests", 429)
		return
	}
	c, err := s.Store.RecordByID(ctx, "device_code", "uc:"+cleanUserCode(req.Code))
	if err != nil || c.Status != "PENDING" {
		s.codes.Fail(key)
		writeAPIError(w, http.StatusNotFound, "This code is wrong or has expired. Check the code in the headset.", "NotFound", 404)
		return
	}
	name := asStringAny(c.Data["device"])
	if name == "" {
		name = "An unregistered headset"
	}
	if req.Action == "look" {
		writeJSON(w, http.StatusOK, map[string]any{"device": name})
		return
	}
	var u store.User
	if req.Register {
		if u, err = s.registerForDevice(w, r, req); err != nil {
			return
		}
	} else {
		var token string
		var ok bool
		if u, token, ok = s.login(w, r, req.Login, req.Password); !ok {
			return
		}
		_ = s.Auth.Logout(ctx, token) // only the headset gets a session
	}
	c.Status, c.Data["approved_by"] = "APPROVED", u.ID
	if req.Action == "deny" {
		c.Status = "DENIED"
	}
	if _, err := s.Store.PutRecord(ctx, c, devicePollSecs*24*time.Second); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": c.Status, "device": name, "username": u.Username})
}

var errAnswered = errors.New("request already answered")

func (s *Server) registerForDevice(w http.ResponseWriter, r *http.Request, req deviceApproval) (store.User, error) {
	switch {
	case !s.Cfg.RegistrationOpen:
		writeAPIError(w, http.StatusForbidden, "New accounts are created by the administrator of this server.", "Forbidden", 403)
		return store.User{}, errAnswered
	case s.Cfg.RegistrationCode != "" && subtle.ConstantTimeCompare([]byte(req.Invite), []byte(s.Cfg.RegistrationCode)) != 1:
		s.codes.Fail("devicecodeguess|" + clientIP(r))
		writeAPIError(w, http.StatusForbidden, "The invite code is wrong.", "Forbidden", 403)
		return store.User{}, errAnswered
	}
	u, token, err := s.Auth.Register(r.Context(), req.Email, req.Username, req.Name, req.Password)
	if errors.Is(err, store.ErrConflict) {
		writeAPIError(w, http.StatusConflict, "This e-mail address or username is already taken.", "Conflict", 409)
		return u, errAnswered
	}
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return u, errAnswered
	}
	_ = s.Auth.Logout(r.Context(), token)
	s.Store.Audit(r.Context(), u.ID, "user.register", u.ID, nil)
	return u, nil
}

// handleMigrationStatus: every account here is already a "Meta account".
func (s *Server) handleMigrationStatus(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	out := map[string]any{"has_migrated": true, "is_migrated": true, "migration_status": "MIGRATED", "is_fb_linked": false, "status": "MIGRATED"}
	writeJSON(w, http.StatusOK, out)
}

// handleNoMail: this server sends no e-mail; the code in the headset is enough.
func handleNoMail(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"success": false, "sent": false})
}

func handleNoWorkSSO(w http.ResponseWriter, r *http.Request) {
	writeAPIError(w, http.StatusBadRequest, "work account single sign-on is not available on this server", "OAuthException", 100)
}

// handleUserCheck answers whether a username may be used (alias or name).
func (s *Server) handleUserCheck(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	name := strings.TrimSpace(formOrJSON(r, "alias"))
	if name == "" {
		name = strings.TrimSpace(formOrJSON(r, "name"))
	}
	if !graphapi.ValidAlias(name) {
		writeAPIError(w, http.StatusBadRequest, "this name is not allowed", "OAuthException", 1891683)
		return
	}
	if _, err := s.Store.UserByUsername(r.Context(), name); err == nil {
		writeAPIError(w, http.StatusBadRequest, "this username is already in use", "OAuthException", 1891021)
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// ---------- signing a headset in with a code made on the phone ----------

func (s *Server) handleHeadsetCode(w http.ResponseWriter, r *http.Request) {
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	code := strings.TrimPrefix(requestID(), "req-") + strings.TrimPrefix(requestID(), "req-")
	_, err := s.Store.PutRecord(r.Context(), store.Record{ID: "hc:" + hexHash(code), Kind: "headset_code", UserID: p.User.ID, Status: "CREATED"}, nonceLife)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"code": code, "frl_account_id": p.User.OculusID, "expires_in": int(nonceLife.Seconds())})
}

func (s *Server) handleHeadsetCodeStatus(w http.ResponseWriter, r *http.Request) {
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	c, err := s.Store.RecordByID(r.Context(), "headset_code", "hc:"+hexHash(r.PathValue("code")))
	if err != nil || c.UserID != p.User.ID {
		writeAPIError(w, http.StatusNotFound, "unknown or expired code", "NotFound", 404)
		return
	}
	if r.Method == http.MethodPost {
		var req struct {
			Confirm string `json:"confirmation_code"` // shown in the headset
		}
		if err := decodeJSONBody(r, &req, 1<<12); err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
			return
		}
		if c.Status != "CLAIMED" || !equalText(asStringAny(c.Data["confirm"]), strings.TrimSpace(req.Confirm)) {
			_, _ = s.Store.DeleteRecord(r.Context(), "headset_code", p.User.ID, c.ID) // one try
			writeAPIError(w, http.StatusForbidden, "the codes do not match; start again", "Forbidden", 403)
			return
		}
		c.Status = "ACCEPTED"
		if _, err := s.Store.PutRecord(r.Context(), c, 5*time.Minute); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": c.Status, "device": c.Data["device"]})
}

// ---------- signing a headset in over Bluetooth ----------

// handleHeadsetTokens makes the two sessions the phone app hands to a headset
// (META_SET_ACCESS_TOKEN_COMBINED). They are separate from the phone's own, so
// signing out on one side doesn't sign out the other.
func (s *Server) handleHeadsetTokens(w http.ResponseWriter, r *http.Request) {
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	ctx := r.Context()
	meta, err := s.Auth.IssueUserToken(ctx, p.User.ID, "", "user", s.Cfg.SessionTTL)
	var horizon string
	if err == nil {
		horizon, err = s.Auth.IssueUserToken(ctx, p.User.ID, "", "user", s.Cfg.SessionTTL)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.Store.Audit(ctx, p.User.ID, "user.headset_tokens", p.User.ID, nil)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, map[string]any{"user_id": p.User.OculusID, "meta_access_token": meta, "horizon_access_token": horizon})
}
