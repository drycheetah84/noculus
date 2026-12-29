package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/quest-private/meta-backend/internal/store"
)

// Horizon account REST compatibility layer.
//
// Shapes come from Horizon.apk (firmware 53145330037100520):
// com.oculus.horizon.api.ApiServiceInterface, com.oculus.auth.api.AuthMethods,
// com.oculus.auth.control.net.MtMethods, com.oculus.horizon.platform.PresenceManager.
// Every token-returning call answers with LoginResponse {access_token, uid}.
//
//	POST /login                            JSON {email, password, fb_access_token}
//	POST /logout                           JSON {device_id}            -> {success: bool}
//	POST /authenticate_application         form app_id, package_name, push_token,
//	                                       app_signer, app_installer, app_version, device_scoped
//	POST /device_scoped_user_access_token  form device_access_token, device_serial
//	POST /accounts_logout                                              -> {success: "true"}
//	POST /user_heartbeat?current_status=ONLINE  -> {seconds_until_next_call_due, users_to_ping}
//
// Accounts are this server's own (created by an admin or /api/v1/auth/register).
// Facebook-token logins (fb_access_token) cannot be honoured and are refused.

func (s *Server) authCompatRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /logout", s.handleCompatLogout)
	mux.HandleFunc("POST /authenticate_application", s.handleAuthenticateApplication)
	mux.HandleFunc("POST /device_scoped_user_access_token", s.handleDeviceScopedUserToken)
	mux.HandleFunc("POST /accounts_logout", s.handleAccountsLogout)
	mux.HandleFunc("POST /user_heartbeat", s.handleUserHeartbeat)
}

// handleLoginDispatch serves the two unrelated calls that share POST /login on
// different stock hosts: DeviceAuthServer's certificate login
// (graph.facebook-hardware.com, has device_certificate) and Horizon's account
// login (graph.oculus.com, has email/password).
func (s *Server) handleLoginDispatch(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
	if err != nil || len(body) > 1<<20 {
		writeAPIError(w, http.StatusBadRequest, "invalid request body", "BadRequest", 400)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	var probe struct {
		DeviceCertificate *string `json:"device_certificate"`
		SignedChallenge   *string `json:"signed_challenge"`
	}
	_ = json.Unmarshal(body, &probe)
	if probe.DeviceCertificate != nil || probe.SignedChallenge != nil {
		s.handleDeviceLogin(w, r)
		return
	}
	s.handleCompatLogin(w, r)
}

func loginResponse(token string, u *store.User) map[string]any {
	return map[string]any{"access_token": token, "uid": u.OculusID}
}

func (s *Server) handleCompatLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email         string `json:"email"`
		Password      string `json:"password"`
		FBAccessToken string `json:"fb_access_token"`
	}
	if err := decodeJSONBody(r, &req, 1<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "GraphMethodException", 100)
		return
	}
	if req.Email == "" || req.Password == "" {
		msg := "email and password are required"
		if req.FBAccessToken != "" {
			msg = "Facebook login is not available on this server; sign in with email and password"
		}
		writeAPIError(w, http.StatusBadRequest, msg, "OAuthException", 100)
		return
	}
	u, token, err := s.Auth.Login(r.Context(), req.Email, req.Password)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "invalid email or password", "OAuthException", 190)
		return
	}
	s.Store.Audit(r.Context(), u.ID, "user.login", u.ID, nil)
	writeJSON(w, http.StatusOK, loginResponse(token, &u))
}

func (s *Server) handleCompatLogout(w http.ResponseWriter, r *http.Request) {
	if token := s.requestToken(r); token != "" {
		_ = s.Auth.Logout(r.Context(), token)
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// handleAccountsLogout: AccountsLogoutResponse.success is a String.
func (s *Server) handleAccountsLogout(w http.ResponseWriter, r *http.Request) {
	if token := s.requestToken(r); token != "" {
		_ = s.Auth.Logout(r.Context(), token)
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": "true"})
}

func (s *Server) handleAuthenticateApplication(w http.ResponseWriter, r *http.Request) {
	p, err := s.principalFromRequest(r)
	if err != nil || p.User == nil {
		writeAPIError(w, http.StatusUnauthorized, "user access token required", "OAuthException", 190)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid form body", "GraphMethodException", 100)
		return
	}
	kind := "app"
	deviceID := ""
	if parseBoolLoose(r.PostForm.Get("device_scoped")) {
		kind, deviceID = "device_scoped", p.DeviceID
	}
	token, err := s.Auth.IssueUserToken(r.Context(), p.User.ID, deviceID, kind, s.Cfg.SessionTTL)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to issue token", "ServerError", 2)
		return
	}
	detail, _ := json.Marshal(map[string]any{"app_id": r.PostForm.Get("app_id"), "package_name": r.PostForm.Get("package_name"), "kind": kind})
	s.Store.Audit(r.Context(), p.User.ID, "user.authenticate_application", p.User.ID, detail)
	writeJSON(w, http.StatusOK, loginResponse(token, p.User))
}

// handleDeviceScopedUserToken exchanges a user token (Authorization) plus the
// headset's device access token for a user token bound to that device, and
// records the user as the device's owner.
func (s *Server) handleDeviceScopedUserToken(w http.ResponseWriter, r *http.Request) {
	p, err := s.principalFromRequest(r)
	if err != nil || p.User == nil {
		writeAPIError(w, http.StatusUnauthorized, "user access token required", "OAuthException", 190)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid form body", "GraphMethodException", 100)
		return
	}
	deviceToken := strings.TrimSpace(r.PostForm.Get("device_access_token"))
	dp, err := s.Auth.Resolve(r.Context(), deviceToken)
	if err != nil || dp.DeviceID == "" {
		writeAPIError(w, http.StatusUnauthorized, "valid device access token required", "OAuthException", 190)
		return
	}
	if err := s.Store.BindDeviceUser(r.Context(), dp.DeviceID, p.User.ID); err != nil {
		s.Log.Warn("device owner binding failed", "device_id", dp.DeviceID, "err", err)
	}
	token, err := s.Auth.IssueUserToken(r.Context(), p.User.ID, dp.DeviceID, "device_scoped", s.Cfg.SessionTTL)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to issue token", "ServerError", 2)
		return
	}
	detail, _ := json.Marshal(map[string]any{"device_id": dp.DeviceID, "device_serial": r.PostForm.Get("device_serial")})
	s.Store.Audit(r.Context(), p.User.ID, "user.device_scoped_token", dp.DeviceID, detail)
	writeJSON(w, http.StatusOK, loginResponse(token, p.User))
}

// handleUserHeartbeat acknowledges a presence heartbeat. There is no social
// graph yet, so nobody needs pinging; the client is asked back in 5 minutes.
func (s *Server) handleUserHeartbeat(w http.ResponseWriter, r *http.Request) {
	if _, err := s.principalFromRequest(r); err != nil {
		writeAPIError(w, http.StatusUnauthorized, "user access token required", "OAuthException", 190)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"seconds_until_next_call_due": 300, "users_to_ping": []any{}})
}
