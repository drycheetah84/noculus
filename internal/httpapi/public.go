package httpapi

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/auth"
	"github.com/quest-private/meta-backend/internal/pki"
	"github.com/quest-private/meta-backend/internal/store"
)

func publicUser(u store.User) map[string]any {
	return map[string]any{
		"id": u.ID, "email": u.Email, "username": u.Username, "display_name": u.DisplayName,
		"oculus_id": u.OculusID, "is_admin": u.IsAdmin, "created_at": u.CreatedAt,
	}
}

// mayRegister refuses new accounts if registration is off, or if too many
// were made from one address lately.
func (s *Server) mayRegister(w http.ResponseWriter, r *http.Request) bool {
	if !s.Cfg.RegistrationOpen {
		writeAPIError(w, http.StatusForbidden, "New accounts are created by the administrator of this server.", "Forbidden", 403)
		return false
	}
	if !s.codes.Allow("register|" + clientIP(r)) {
		writeAPIError(w, http.StatusTooManyRequests, "Too many new accounts from here. Try again in 15 minutes.", "TooManyRequests", 429)
		return false
	}
	return true
}

func (s *Server) registered(r *http.Request, u store.User) {
	s.codes.Fail("register|" + clientIP(r))
	s.Store.Audit(r.Context(), u.ID, "user.register", u.ID, nil)
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !s.mayRegister(w, r) {
		return
	}
	var req struct {
		Email       string `json:"email"`
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
	}
	if err := decodeJSONBody(r, &req, 1<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	u, token, err := s.Auth.Register(r.Context(), req.Email, req.Username, req.DisplayName, req.Password)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeAPIError(w, http.StatusConflict, "email or username already exists", "Conflict", 409)
			return
		}
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	s.registered(r, u)
	writeJSON(w, http.StatusCreated, map[string]any{
		"user": publicUser(u), "access_token": token, "token_type": "Bearer", "expires_in": int(s.Cfg.SessionTTL.Seconds()),
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSONBody(r, &req, 1<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	email := req.Email
	if email == "" {
		email = req.Username
	}
	u, token, ok := s.login(w, r, email, req.Password)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user": publicUser(u), "access_token": token, "token_type": "Bearer", "expires_in": int(s.Cfg.SessionTTL.Seconds()),
	})
}

func extractBearerToken(h string) string {
	h = strings.TrimSpace(h)
	if h == "" {
		return ""
	}
	if len(h) > 6 && strings.EqualFold(h[:6], "OAuth ") {
		return strings.TrimSpace(h[6:])
	}
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func (s *Server) requestToken(r *http.Request) string {
	token := extractBearerToken(r.Header.Get("Authorization"))
	if token == "" {
		token = strings.TrimSpace(r.Header.Get("X-Access-Token"))
	}
	if token == "" {
		token = strings.TrimSpace(r.URL.Query().Get("access_token"))
	}
	if token == "" && r.PostForm != nil { // only after the handler parsed the form
		token = strings.TrimSpace(r.PostForm.Get("access_token"))
	}
	if token == "" {
		token = webToken(r)
	}
	return token
}

func (s *Server) principalFromRequest(r *http.Request) (*auth.Principal, error) {
	token := s.requestToken(r)
	if token == "" {
		return nil, auth.ErrUnauthorized
	}
	return s.Auth.Resolve(r.Context(), token)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if token := s.requestToken(r); token != "" {
		_ = s.Auth.Logout(r.Context(), token)
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	p, err := s.principalFromRequest(r)
	if err != nil || p.User == nil {
		writeAPIError(w, http.StatusUnauthorized, "authentication required", "Unauthorized", 401)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": publicUser(*p.User)})
}

func (s *Server) handlePublicApps(w http.ResponseWriter, r *http.Request) {
	apps, err := s.Store.ListApps(r.Context(), true)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to list apps", "ServerError", 500)
		return
	}
	out := make([]map[string]any, 0, len(apps))
	for _, a := range apps {
		m := map[string]any{
			"id": a.ID, "package_name": a.PackageName, "display_name": a.DisplayName, "developer_name": a.DeveloperName,
			"description": a.Description, "category": a.Category, "icon_url": a.IconURL, "hero_url": a.HeroURL,
			"version": a.Version, "version_code": a.VersionCode,
		}
		if a.LatestBinaryID != "" {
			m["download_url"] = s.PublicURL("/binaries/download/" + a.LatestBinaryID)
		}
		out = append(out, m)
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": out})
}

func (s *Server) PublicURL(path string) string {
	return strings.TrimRight(s.Cfg.PublicBaseURL, "/") + path
}

func sanitizeFilename(name string) string {
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "download.bin"
	}
	return b.String()
}

func (s *Server) serveBlob(w http.ResponseWriter, r *http.Request, rel, filename, contentType string, modTime time.Time) {
	f, _, err := s.Blob.Open(rel)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "blob not found", "NotFound", 404)
		return
	}
	defer f.Close()
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	if filename != "" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+sanitizeFilename(filename)+`"`)
	}
	http.ServeContent(w, r, filename, modTime, f)
}

func (s *Server) handleBinaryDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	b, err := s.Store.BinaryByID(r.Context(), id)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "binary not found", "NotFound", 404)
		return
	}
	name := b.PackageName + "_" + b.Version + "_" + strconv.FormatInt(b.VersionCode, 10) + ".apk"
	s.serveBlob(w, r, b.BlobPath, name, "application/vnd.android.package-archive", b.CreatedAt)
}

func (s *Server) handleAssetDownload(w http.ResponseWriter, r *http.Request) {
	sha := strings.ToLower(strings.TrimSpace(r.PathValue("sha")))
	if len(sha) != 64 {
		writeAPIError(w, http.StatusBadRequest, "invalid sha256", "BadRequest", 400)
		return
	}
	if _, err := hex.DecodeString(sha); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid sha256", "BadRequest", 400)
		return
	}
	rel := filepath.Join("blobs", sha[:2], sha)
	s.serveBlob(w, r, rel, sha, "application/octet-stream", time.Time{})
}

// handleBackupDownload serves the owner, or anyone holding a signed link: the
// headset's backup transport downloads without a token.
func (s *Server) handleBackupDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var b store.CloudBackup
	var err error
	if s.Graph.VerifySigned(r.Context(), r.URL.Path, r.URL.Query()) {
		b, err = s.Store.AnyBackupByID(r.Context(), id)
	} else {
		p := s.authed(w, r, true)
		if p == nil {
			return
		}
		b, err = s.Store.BackupByID(r.Context(), p.User.ID, id)
	}
	if err != nil || b.BlobPath == "" {
		writeAPIError(w, http.StatusNotFound, "backup not found", "NotFound", 404)
		return
	}
	name := sanitizeFilename(b.AppID) + "_" + b.ID + ".backup"
	s.serveBlob(w, r, b.BlobPath, name, "application/octet-stream", b.UpdatedAt)
}

func (s *Server) handleRootPEM(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/x-pem-file")
	_, _ = w.Write(s.PKI.RootPEM)
}

func (s *Server) handleIntermediatePEM(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/x-pem-file")
	_, _ = w.Write(s.PKI.InterPEM)
}

func (s *Server) handleServerSigningPubPEM(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/x-pem-file")
	_, _ = w.Write(s.PKI.ServerPubPEM)
}

func (s *Server) handleCRL(w http.ResponseWriter, r *http.Request) {
	certs, err := s.Store.RevokedCertificates(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to list revocations", "ServerError", 500)
		return
	}
	entries := make([]pki.RevokedEntry, 0, len(certs))
	for _, c := range certs {
		rev := time.Now()
		if c.RevokedAt != nil {
			rev = *c.RevokedAt
		}
		entries = append(entries, pki.RevokedEntry{SerialHex: c.SerialHex, RevokedAt: rev})
	}
	crl, err := s.PKI.SignCRL(entries, time.Now().Unix())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to sign CRL", "ServerError", 500)
		return
	}
	w.Header().Set("Content-Type", "application/pkix-crl")
	_, _ = w.Write(crl)
}

func (s *Server) handleLoggingEvents(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"result": true})
		return
	}
	source, eventName := "logging_client_events", ""
	if json.Valid(body) {
		var obj map[string]any
		if json.Unmarshal(body, &obj) == nil {
			if v := asStringAny(obj["app"]); v != "" {
				source = v
			} else if v := asStringAny(obj["client"]); v != "" {
				source = v
			}
			for _, k := range []string{"event", "name", "event_name", "log_type", "_eventName"} {
				if v := asStringAny(obj[k]); v != "" {
					eventName = v
					break
				}
			}
		}
	}
	_ = s.Store.InsertTelemetry(r.Context(), source, eventName, body)
	writeJSON(w, http.StatusOK, map[string]any{"result": true})
}

func (s *Server) handleTelemetrySink(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	_ = s.Store.InsertTelemetry(r.Context(), "telemetry", r.URL.Path, body)
	writeJSON(w, http.StatusOK, map[string]any{"result": true, "success": true})
}

func (s *Server) handleSimpleOK(w http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "result": true})
}

func (s *Server) handlePackagePartUpload(w http.ResponseWriter, r *http.Request) {
	sha, size, _, err := s.Blob.Save(io.LimitReader(r.Body, s.Cfg.MaxUploadBytes))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to store package part", "ServerError", 500)
		return
	}
	_ = s.Store.InsertTelemetry(r.Context(), "appsafety_package_parts", sha, []byte(`{"sha256":"`+sha+`"}`))
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "id": sha, "upload_id": sha, "sha256": sha, "size": size})
}

func asStringAny(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
