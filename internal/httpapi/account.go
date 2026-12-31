package httpapi

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/auth"
	"github.com/quest-private/meta-backend/internal/graphapi"
	"github.com/quest-private/meta-backend/internal/store"
)

// Account calls of com.oculus.horizon.api and com.oculus.auth.api.

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// login checks a password sign-in and answers failures itself.
func (s *Server) login(w http.ResponseWriter, r *http.Request, name, password string) (store.User, string, bool) {
	key := strings.ToLower(strings.TrimSpace(name)) + "|" + clientIP(r)
	if !s.logins.Allow(key) {
		writeAPIError(w, http.StatusTooManyRequests, auth.ErrTooManyAttempts.Error(), "OAuthException", 613)
		return store.User{}, "", false
	}
	u, token, err := s.Auth.Login(r.Context(), name, password)
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		s.logins.Fail(key)
		writeAPIError(w, http.StatusUnauthorized, "invalid email or password", "OAuthException", 190)
	case errors.Is(err, auth.ErrSealedForMeta):
		s.Log.Warn("login used Meta's password key: the headset has not reached /pwd_key_fetch on this server")
		writeAPIError(w, http.StatusBadRequest, err.Error(), "OAuthException", 100)
	case err != nil:
		s.fail(w, r, err)
	default:
		s.logins.Reset(key)
		s.Store.Audit(r.Context(), u.ID, "user.login", u.ID, nil)
		return u, token, true
	}
	return store.User{}, "", false
}

func (s *Server) handlePasswordKey(w http.ResponseWriter, r *http.Request) {
	id, key, err := s.Auth.PasswordPublicKey(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key_id": id, "public_key": key, "seconds_to_live": 86400})
}

// handleAccountsLogin: native SDK sign-in with contact_point and password.
func (s *Server) handleAccountsLogin(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid form body", "GraphMethodException", 100)
		return
	}
	u, token, ok := s.login(w, r, r.Form.Get("contact_point"), r.Form.Get("password"))
	if !ok {
		return
	}
	out := loginResponse(token, &u)
	out["profile_id"], out["user_id"], out["success"] = u.OculusID, u.OculusID, true
	writeJSON(w, http.StatusOK, out)
}

// ---------- PIN ----------

var pinRE = regexp.MustCompile(`^[0-9]{4,8}$`)

func pinSecret(u *store.User, pin string) string { return "pin:" + u.ID + ":" + pin }

func param(r *http.Request, k string) string {
	if v := r.URL.Query().Get(k); v != "" {
		return v
	}
	if r.Method != http.MethodGet {
		return r.PostFormValue(k)
	}
	return ""
}

func (s *Server) handleChangePIN(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	pin := param(r, "pin")
	if !pinRE.MatchString(pin) {
		writeAPIError(w, http.StatusBadRequest, "the PIN must have 4 to 8 digits", "OAuthException", 100)
		return
	}
	switch err := s.Auth.CheckPassword(r.Context(), *p.User, param(r, "current_password")); {
	case errors.Is(err, auth.ErrTooManyAttempts):
		writeAPIError(w, http.StatusTooManyRequests, err.Error(), "OAuthException", 613)
		return
	case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrSealedForMeta):
		writeJSON(w, http.StatusOK, map[string]any{"success": false})
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	hash, err := auth.HashPassword(pinSecret(p.User, pin))
	if err == nil {
		err = s.Store.SetUserState(r.Context(), p.User.ID, "pin_hash", hash)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.pins.Reset(p.User.ID)
	s.Store.Audit(r.Context(), p.User.ID, "user.pin_change", p.User.ID, nil)
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) handleVerifyPIN(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	if !s.pins.Allow(p.User.ID) {
		writeAPIError(w, http.StatusTooManyRequests, auth.ErrTooManyAttempts.Error(), "OAuthException", 613)
		return
	}
	st, err := s.Store.UserState(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var hash string
	_ = json.Unmarshal(st["pin_hash"], &hash)
	ok := hash != "" && auth.VerifyPassword(hash, pinSecret(p.User, param(r, "pin")))
	if ok {
		s.pins.Reset(p.User.ID)
	} else {
		s.pins.Fail(p.User.ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": ok})
}

// handleNoSecondFactor: accounts here have no e-mail codes, checkpoints or
// two-factor methods, so there is never one to answer.
func handleNoSecondFactor(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/two_factor_methods":
		writeJSON(w, http.StatusOK, map[string]any{"methods": []any{}})
	case "/resend_delta_pin":
		writeJSON(w, http.StatusOK, map[string]any{"success": false})
	default:
		writeAPIError(w, http.StatusBadRequest, "no sign-in challenge is pending", "OAuthException", 100)
	}
}

// ---------- application sessions ----------

// handleSessionForApp: POST /auth/create_session_for_app. Session cookies are
// for facebook.com pages, which do not exist here.
func (s *Server) handleSessionForApp(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	_ = r.ParseForm()
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	token, _, err := s.Graph.IssueAppSession(graphapi.WithPrincipal(r.Context(), p), param(r, "new_app_id"), "", true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	machine := param(r, "machine_id")
	if machine == "" {
		machine = strings.TrimPrefix(requestID(), "req-")
	}
	writeJSON(w, http.StatusOK, map[string]any{"access_token": token, "error_msg": nil, "machine_id": clip(machine, 100), "session_cookies": []any{}, "session_key": "", "uid": p.User.OculusID})
}

// ---------- sign-in by code ----------

// A device without a keyboard shows a code; the user approves it on a headset
// where they are signed in (hw_device_accept_login_nonce).

const nonceLife = 10 * time.Minute

func (s *Server) handleNonceCreate(w http.ResponseWriter, r *http.Request) {
	key := "nonce|" + clientIP(r)
	if !s.logins.Allow(key) {
		writeAPIError(w, http.StatusTooManyRequests, "too many codes requested", "TooManyRequests", 429)
		return
	}
	s.logins.Fail(key)
	nonce, secret := strings.TrimPrefix(requestID(), "req-"), strings.TrimPrefix(requestID(), "req-")+strings.TrimPrefix(requestID(), "req-")
	_, err := s.Store.PutRecord(r.Context(), store.Record{ID: nonce, Kind: "login_nonce", Status: "PENDING", Data: map[string]any{"poll": hexHash(secret)}}, nonceLife)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"nonce": nonce, "poll_secret": secret, "expires_in": int(nonceLife.Seconds())})
}

// handleNonceExchange returns a token once the nonce was approved. It needs
// the poll secret, which unlike the nonce is never displayed.
func (s *Server) handleNonceExchange(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Nonce  string `json:"nonce"`
		Secret string `json:"poll_secret"`
	}
	if err := decodeJSONBody(r, &req, 1<<16); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	ctx := r.Context()
	n, err := s.Store.RecordByID(ctx, "login_nonce", req.Nonce)
	if err != nil || !equalText(asStringAny(n.Data["poll"]), hexHash(req.Secret)) {
		writeAPIError(w, http.StatusNotFound, "unknown or expired code", "NotFound", 404)
		return
	}
	if n.Status != "APPROVED" {
		writeJSON(w, http.StatusAccepted, map[string]any{"status": "PENDING"})
		return
	}
	if _, err := s.Store.TakeRecord(ctx, "login_nonce", n.ID); err != nil { // only one exchange wins
		s.fail(w, r, err)
		return
	}
	u, err := s.Store.UserByID(ctx, asStringAny(n.Data["approved_by"]))
	if err != nil || u.Disabled {
		writeAPIError(w, http.StatusUnauthorized, "account is not available", "Unauthorized", 401)
		return
	}
	token, err := s.Auth.IssueUserToken(ctx, u.ID, "", "user", s.Cfg.SessionTTL)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.Store.Audit(ctx, u.ID, "user.login_nonce", u.ID, nil)
	writeJSON(w, http.StatusOK, map[string]any{"status": "APPROVED", "user": publicUser(u), "access_token": token, "token_type": "Bearer"})
}

// ---------- remote wipe ----------

// handleRemoteWipe asks one of the user's own headsets to erase itself. The
// headset polls for this (CompanionServer's WipeStatus), so the request needs
// the serial number and the password again. dry_run only tests the path.
func (s *Server) handleRemoteWipe(w http.ResponseWriter, r *http.Request) {
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	ctx := r.Context()
	d, err := s.Store.DeviceByID(ctx, r.PathValue("id"))
	if err != nil || d.UserID != p.User.ID {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	id := "wipe:" + d.ID
	switch r.Method {
	case http.MethodGet:
		status := "NONE"
		if rec, err := s.Store.RecordByID(ctx, "remote_wipe", id); err == nil {
			status = rec.Status
		}
		writeJSON(w, http.StatusOK, map[string]any{"remote_wipe_status": status})
		return
	case http.MethodDelete:
		if _, err := s.Store.TakeRecord(ctx, "remote_wipe", id); err != nil {
			s.fail(w, r, err)
			return
		}
		s.Store.Audit(ctx, p.User.ID, "device.remote_wipe_cancel", d.ID, nil)
		writeJSON(w, http.StatusOK, map[string]any{"remote_wipe_status": "NONE"})
		return
	}
	var req struct {
		Serial   string `json:"confirm_serial"`
		Password string `json:"password"`
		DryRun   bool   `json:"dry_run"`
	}
	if err := decodeJSONBody(r, &req, 1<<16); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	if req.Serial == "" || req.Serial != d.Serial {
		writeAPIError(w, http.StatusBadRequest, "confirm_serial must be the headset's serial number", "BadRequest", 400)
		return
	}
	if err := s.Auth.CheckPassword(ctx, *p.User, req.Password); err != nil {
		writeAPIError(w, http.StatusForbidden, "password check failed: "+err.Error(), "Forbidden", 403)
		return
	}
	status := "PENDING"
	if req.DryRun {
		status = "DRY_RUN_PENDING"
	}
	// Records belong to their creator; drop a previous owner's request first.
	if _, err := s.Store.TakeRecord(ctx, "remote_wipe", id); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	if _, err := s.Store.PutRecord(ctx, store.Record{ID: id, Kind: "remote_wipe", UserID: p.User.ID, Subject: d.ID, Status: status}, 0); err != nil {
		s.fail(w, r, err)
		return
	}
	s.Store.Audit(ctx, p.User.ID, "device.remote_wipe", d.ID, []byte(`{"status":"`+status+`"}`))
	writeJSON(w, http.StatusOK, map[string]any{"remote_wipe_status": status})
}
