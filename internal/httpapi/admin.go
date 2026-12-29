package httpapi

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/quest-private/meta-backend/internal/auth"
	"github.com/quest-private/meta-backend/internal/store"
)

func (s *Server) adminRoutes(mux *http.ServeMux) {
	mux.Handle("POST /admin/v1/users", s.adminAuth(s.adminCreateUser))
	mux.Handle("GET /admin/v1/users", s.adminAuth(s.adminListUsers))
	mux.Handle("POST /admin/v1/apps", s.adminAuth(s.adminCreateApp))
	mux.Handle("GET /admin/v1/apps", s.adminAuth(s.adminListApps))
	mux.Handle("POST /admin/v1/apps/{id}/binaries", s.adminAuth(s.adminUploadBinary))
	mux.Handle("POST /admin/v1/users/{id}/entitlements/{appId}", s.adminAuth(s.adminGrantEntitlement))
	mux.Handle("DELETE /admin/v1/users/{id}/entitlements/{appId}", s.adminAuth(s.adminRevokeEntitlement))
	mux.Handle("POST /admin/v1/ota/releases", s.adminAuth(s.adminCreateOTARelease))
	mux.Handle("PUT /admin/v1/flags/{name}", s.adminAuth(s.adminSetFlag))
	mux.Handle("GET /admin/v1/unknown-operations", s.adminAuth(s.adminListUnknownOps))
}

func (s *Server) adminAuth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := extractBearerToken(r.Header.Get("Authorization"))
		if token == "" {
			token = strings.TrimSpace(r.Header.Get("X-Admin-Token"))
		}
		if token == "" || s.Cfg.AdminToken == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.Cfg.AdminToken)) != 1 {
			writeAPIError(w, http.StatusUnauthorized, "admin token required", "Unauthorized", 401)
			return
		}
		next(w, r)
	})
}

func (s *Server) adminCreateUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email       string `json:"email"`
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
		IsAdmin     bool   `json:"is_admin"`
	}
	if err := decodeJSONBody(r, &req, 1<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	u, err := s.Store.CreateUser(r.Context(), req.Email, req.Username, req.DisplayName, hash, req.IsAdmin)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeAPIError(w, http.StatusConflict, "email or username already exists", "Conflict", 409)
			return
		}
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	detail, _ := json.Marshal(map[string]any{"email": u.Email, "username": u.Username})
	s.Store.Audit(r.Context(), "admin", "user.create", u.ID, detail)
	writeJSON(w, http.StatusCreated, u)
}

func (s *Server) adminListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.Store.ListUsers(r.Context(), 500)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to list users", "ServerError", 500)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *Server) adminCreateApp(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID            string          `json:"id"`
		PackageName   string          `json:"package_name"`
		DisplayName   string          `json:"display_name"`
		DeveloperName string          `json:"developer_name"`
		Description   string          `json:"description"`
		Category      string          `json:"category"`
		IconURL       string          `json:"icon_url"`
		HeroURL       string          `json:"hero_url"`
		Version       string          `json:"version"`
		VersionCode   int64           `json:"version_code"`
		Published     *bool           `json:"published"`
		Metadata      json.RawMessage `json:"metadata"`
	}
	if err := decodeJSONBody(r, &req, 2<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	if strings.TrimSpace(req.PackageName) == "" || strings.TrimSpace(req.DisplayName) == "" {
		writeAPIError(w, http.StatusBadRequest, "package_name and display_name are required", "BadRequest", 400)
		return
	}
	published := true
	if req.Published != nil {
		published = *req.Published
	}
	a, err := s.Store.CreateApp(r.Context(), store.App{
		ID: req.ID, PackageName: req.PackageName, DisplayName: req.DisplayName, DeveloperName: req.DeveloperName,
		Description: req.Description, Category: req.Category, IconURL: req.IconURL, HeroURL: req.HeroURL,
		Version: req.Version, VersionCode: req.VersionCode, Published: published, Metadata: req.Metadata,
	})
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeAPIError(w, http.StatusConflict, "app id or package_name already exists", "Conflict", 409)
			return
		}
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	detail, _ := json.Marshal(map[string]any{"package_name": a.PackageName})
	s.Store.Audit(r.Context(), "admin", "app.create", a.ID, detail)
	writeJSON(w, http.StatusCreated, a)
}

func (s *Server) adminListApps(w http.ResponseWriter, r *http.Request) {
	apps, err := s.Store.ListApps(r.Context(), false)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to list apps", "ServerError", 500)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": apps})
}

func (s *Server) adminGrantEntitlement(w http.ResponseWriter, r *http.Request) {
	userID := r.PathValue("id")
	appID := r.PathValue("appId")
	if _, err := s.Store.UserByID(r.Context(), userID); err != nil {
		writeAPIError(w, http.StatusNotFound, "user not found", "NotFound", 404)
		return
	}
	if _, err := s.Store.AppByID(r.Context(), appID); err != nil {
		writeAPIError(w, http.StatusNotFound, "app not found", "NotFound", 404)
		return
	}
	if err := s.Store.GrantEntitlement(r.Context(), userID, appID, "admin"); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to grant entitlement", "ServerError", 500)
		return
	}
	s.Store.Audit(r.Context(), "admin", "entitlement.grant", userID+"/"+appID, nil)
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) adminRevokeEntitlement(w http.ResponseWriter, r *http.Request) {
	userID := r.PathValue("id")
	appID := r.PathValue("appId")
	if err := s.Store.RevokeEntitlement(r.Context(), userID, appID); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to revoke entitlement", "ServerError", 500)
		return
	}
	s.Store.Audit(r.Context(), "admin", "entitlement.revoke", userID+"/"+appID, nil)
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) adminUploadBinary(w http.ResponseWriter, r *http.Request) {
	appID := r.PathValue("id")
	app, err := s.Store.AppByID(r.Context(), appID)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "app not found", "NotFound", 404)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.Cfg.MaxUploadBytes+64<<20)
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid multipart upload: "+err.Error(), "BadRequest", 400)
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "multipart field 'file' is required", "BadRequest", 400)
		return
	}
	defer file.Close()
	version := strings.TrimSpace(r.FormValue("version"))
	if version == "" {
		version = app.Version
	}
	versionCode := app.VersionCode + 1
	if vc := strings.TrimSpace(r.FormValue("version_code")); vc != "" {
		if parsed, err := strconv.ParseInt(vc, 10, 64); err == nil && parsed > 0 {
			versionCode = parsed
		}
	}
	sha, size, rel, err := s.Blob.Save(file)
	if err != nil {
		s.Log.Error("binary upload save failed", "err", err)
		writeAPIError(w, http.StatusInternalServerError, "failed to store upload", "ServerError", 500)
		return
	}
	b, err := s.Store.CreateBinary(r.Context(), store.Binary{
		AppID: app.ID, PackageName: app.PackageName, Version: version, VersionCode: versionCode,
		Size: size, SHA256: sha, BlobPath: rel,
	})
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to record binary", "ServerError", 500)
		return
	}
	if err := s.Store.SetAppBinary(r.Context(), app.ID, version, versionCode, b.ID); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to update app", "ServerError", 500)
		return
	}
	detail, _ := json.Marshal(map[string]any{"binary_id": b.ID, "sha256": sha, "size": size, "filename": hdr.Filename})
	s.Store.Audit(r.Context(), "admin", "binary.upload", app.ID, detail)
	b.BlobPath = "" // don't leak internal storage paths in API responses
	writeJSON(w, http.StatusCreated, b)
}

func (s *Server) adminCreateOTARelease(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, s.Cfg.MaxUploadBytes+64<<20)
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid multipart upload: "+err.Error(), "BadRequest", 400)
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	channel := strings.TrimSpace(r.FormValue("channel"))
	if channel == "" {
		channel = "stable"
	}
	version := strings.TrimSpace(r.FormValue("version"))
	if version == "" {
		writeAPIError(w, http.StatusBadRequest, "version is required", "BadRequest", 400)
		return
	}
	rollback := int64(1)
	if v := strings.TrimSpace(r.FormValue("rollback_index")); v != "" {
		if parsed, err := strconv.ParseInt(v, 10, 64); err == nil && parsed > 0 {
			rollback = parsed
		}
	}
	payload, _, err := r.FormFile("payload")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "multipart field 'payload' is required", "BadRequest", 400)
		return
	}
	defer payload.Close()
	sha, size, rel, err := s.Blob.Save(payload)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to store payload", "ServerError", 500)
		return
	}
	propsRel := ""
	if props, _, err := r.FormFile("properties"); err == nil {
		defer props.Close()
		pb, err := io.ReadAll(io.LimitReader(props, 1<<20))
		if err == nil {
			_, _, pr, err := s.Blob.SaveBytes(pb)
			if err == nil {
				propsRel = pr
			}
		}
	}
	release, err := s.Store.CreateOTARelease(r.Context(), store.OTARelease{
		Channel: channel, Version: version, BuildFingerprint: strings.TrimSpace(r.FormValue("build_fingerprint")),
		PayloadPath: rel, PayloadSize: size, PayloadSHA256: sha, PropertiesPath: propsRel,
		RollbackIndex: rollback, Published: true,
	})
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to create release: "+err.Error(), "ServerError", 500)
		return
	}
	detail, _ := json.Marshal(map[string]any{"version": version, "channel": channel, "sha256": sha, "size": size})
	s.Store.Audit(r.Context(), "admin", "ota.release.create", release.ID, detail)
	release.PayloadPath = ""
	writeJSON(w, http.StatusCreated, release)
}

func (s *Server) adminSetFlag(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "failed to read body", "BadRequest", 400)
		return
	}
	if !json.Valid(data) {
		writeAPIError(w, http.StatusBadRequest, "body must be valid JSON", "BadRequest", 400)
		return
	}
	if err := s.Store.SetFeatureFlag(r.Context(), name, data); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to store flag", "ServerError", 500)
		return
	}
	s.Store.Audit(r.Context(), "admin", "flag.set", name, data)
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "name": name})
}

func (s *Server) adminListUnknownOps(w http.ResponseWriter, r *http.Request) {
	ops, err := s.Store.ListUnknownOperations(r.Context(), 500)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to list unknown operations", "ServerError", 500)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"operations": ops})
}
