package httpapi

import (
	"bytes"
	"crypto/subtle"
	"encoding/hex"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strings"

	"github.com/quest-private/meta-backend/internal/store"
)

func (s *Server) siteAdminRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /web/admin", s.webBecomeAdmin)
	mux.HandleFunc("GET /web/admin/apps", s.webAdmin(s.webAdminApps))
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
		out = append(out, devCard(a, "owner"))
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": out})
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
