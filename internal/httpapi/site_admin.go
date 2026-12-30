package httpapi

import (
	"bytes"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/quest-private/meta-backend/internal/store"
)

func (s *Server) siteAdminRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /web/admin", s.webBecomeAdmin)
	mux.HandleFunc("GET /web/admin/apps", s.webAdmin(s.webAdminApps))
	mux.HandleFunc("GET /web/admin/apps/{id}", s.webAdmin(s.webAdminApp))
	mux.HandleFunc("PATCH /web/admin/apps/{id}", s.webAdmin(s.adminUpdateApp))
	mux.HandleFunc("PUT /web/admin/apps/{appId}/people/{id}", s.webAdmin(s.adminGrantEntitlement))
	mux.HandleFunc("DELETE /web/admin/apps/{appId}/people/{id}", s.webAdmin(s.adminRevokeEntitlement))
	mux.HandleFunc("POST /web/admin/apk", s.webAdmin(s.webUploadAPK))
	mux.HandleFunc("POST /web/admin/images", s.webAdmin(s.webUploadImage))
}

// webAdmin lets administrators signed in to the website through. Tokens of
// headsets, apps and API clients don't count, whoever they belong to.
func (s *Server) webAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := s.webAuth(w, r)
		if u == nil {
			return
		}
		if !u.IsAdmin {
			writeAPIError(w, http.StatusForbidden, "Only administrators can do this.", "Forbidden", 403)
			return
		}
		next(w, r)
	}
}

// webBecomeAdmin makes the signed-in account an administrator if its user
// knows the server's admin token.
func (s *Server) webBecomeAdmin(w http.ResponseWriter, r *http.Request) {
	u := s.webAuth(w, r)
	if u == nil {
		return
	}
	var req struct{ Token string }
	if err := decodeJSONBody(r, &req, 1<<16); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	key := "admin|" + u.ID
	if !s.pins.Allow(key) {
		writeAPIError(w, http.StatusTooManyRequests, "Too many wrong tokens. Try again later.", "TooManyRequests", 429)
		return
	}
	if s.Cfg.AdminToken == "" || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(req.Token)), []byte(s.Cfg.AdminToken)) != 1 {
		s.pins.Fail(key)
		writeAPIError(w, http.StatusForbidden, "That isn't this server's admin token.", "Forbidden", 403)
		return
	}
	s.pins.Reset(key)
	if err := s.Store.SetUserAdmin(r.Context(), u.ID, true); err != nil {
		s.fail(w, r, err)
		return
	}
	s.Store.Audit(r.Context(), u.ID, "user.admin", u.ID, nil)
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) webAdminApps(w http.ResponseWriter, r *http.Request) {
	apps, err := s.Store.ListApps(r.Context(), false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := []map[string]any{}
	for _, a := range apps {
		c := webCard(a, false)
		c["published"], c["package"], c["system"] = a.Published, a.PackageName, appMeta(a)["system_update"] == true
		out = append(out, c)
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": out})
}

func (s *Server) webAdminApp(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a, err := s.Store.AppByID(ctx, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	users, err := s.Store.ListUsers(ctx, 500)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	has, err := s.Store.AppOwners(ctx, a.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	people := []map[string]any{}
	for _, u := range users {
		if !u.Disabled {
			people = append(people, map[string]any{"id": u.ID, "name": u.DisplayName, "username": u.Username, "has": has[u.ID]})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"app": a, "people": people})
}

// webUploadAPK takes an APK as the request body. A package that isn't in the
// catalogue yet becomes a new, unpublished app.
func (s *Server) webUploadAPK(w http.ResponseWriter, r *http.Request) {
	ctx, by := r.Context(), s.webUser(r)
	r.Body = http.MaxBytesReader(w, r.Body, s.Cfg.MaxUploadBytes)
	sha, size, rel, err := s.Blob.Save(r.Body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f, _, err := s.Blob.Open(rel)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer f.Close()
	kept := false
	defer func() {
		if !kept { // hand the refused file to the blob collector
			_, _ = s.Store.PutRecord(ctx, store.Record{ID: "release:" + sha, Kind: "blob_release", Subject: sha, Data: map[string]any{"path": rel}}, 0)
		}
	}()
	info, err := readAPK(f, size)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "This file isn't a complete APK.", "BadRequest", 400)
		return
	}
	a, err := s.Store.AppByPackage(ctx, info.Package)
	fresh := errors.Is(err, store.ErrNotFound)
	if err != nil && !fresh {
		s.fail(w, r, err)
		return
	}
	if want := r.URL.Query().Get("app"); want != "" && a.ID != want {
		writeAPIError(w, http.StatusConflict, "This APK is "+info.Package+", which is a different app.", "Conflict", 409)
		return
	}
	if fresh {
		name := info.Label
		if name == "" {
			name = info.Package[strings.LastIndexByte(info.Package, '.')+1:]
		}
		a, err = s.Store.CreateApp(ctx, store.App{PackageName: info.Package, DisplayName: name, Category: "Games", Metadata: json.RawMessage("{}")})
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if a.LatestBinaryID != "" && info.VersionCode <= a.VersionCode {
		writeAPIError(w, http.StatusConflict, "Headsets only install newer versions. Build this one with a higher version code than the current one.", "Conflict", 409)
		return
	}
	version := info.Version
	if version == "" {
		version = "Build " + strconv.FormatInt(info.VersionCode, 10)
	}
	b, err := s.Store.CreateBinary(ctx, store.Binary{AppID: a.ID, PackageName: a.PackageName, Version: version, VersionCode: info.VersionCode, Size: size, SHA256: sha, BlobPath: rel})
	if err == nil {
		kept = true
		err = s.Store.SetAppBinary(ctx, a.ID, version, info.VersionCode, b.ID)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	detail, _ := json.Marshal(map[string]any{"binary_id": b.ID, "sha256": sha, "size": size})
	s.Store.Audit(ctx, by.ID, "binary.upload", a.ID, detail)
	writeJSON(w, http.StatusCreated, map[string]any{"id": a.ID, "new": fresh, "version": version})
}

const maxPicture = 10 << 20

// webUploadImage keeps a picture for app pages. Headsets load it too, so the
// address is absolute and needs no session.
func (s *Server) webUploadImage(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPicture))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	c, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || c.Width > 8192 || c.Height > 8192 {
		writeAPIError(w, http.StatusBadRequest, "Use a PNG or JPEG picture of at most 8192 pixels a side.", "BadRequest", 400)
		return
	}
	sha, size, rel, err := s.Blob.Save(bytes.NewReader(b))
	if err == nil {
		_, err = s.Store.PutRecord(r.Context(), store.Record{ID: "img:" + sha, Kind: "site_image", Subject: sha, Data: map[string]any{"path": rel, "sha256": sha, "size": size, "mime": "image/" + format}}, 0)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"url": s.PublicURL("/images/" + sha)})
}

func (s *Server) handleSiteImage(w http.ResponseWriter, r *http.Request) {
	sha := r.PathValue("sha")
	if _, err := hex.DecodeString(sha); err != nil || len(sha) != 64 {
		writeAPIError(w, http.StatusNotFound, "not found", "NotFound", 404)
		return
	}
	m, err := s.Store.RecordByID(r.Context(), "site_image", "img:"+sha)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	s.serveBlob(w, r, asStringAny(m.Data["path"]), "", asStringAny(m.Data["mime"]), m.CreatedAt)
}
