package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/quest-private/meta-backend/internal/store"
)

func (s *Server) adminOpsRoutes(mux *http.ServeMux) {
	mux.Handle("PATCH /admin/v1/apps/{id}", s.adminAuth(s.adminUpdateApp))
	mux.Handle("GET /admin/v1/reports", s.adminAuth(s.adminRecords("abuse_report", "reports")))
	mux.Handle("GET /admin/v1/app-requests", s.adminAuth(s.adminRecords("app_request", "app_requests")))
	mux.Handle("GET /admin/v1/operations", s.adminAuth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"operations": s.Graph.CatalogStatus()})
	}))
}

// adminUpdateApp changes the given fields of an app. Metadata keys are merged;
// a key set to null is removed.
func (s *Server) adminUpdateApp(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		DisplayName   *string        `json:"display_name"`
		DeveloperName *string        `json:"developer_name"`
		Description   *string        `json:"description"`
		Category      *string        `json:"category"`
		IconURL       *string        `json:"icon_url"`
		HeroURL       *string        `json:"hero_url"`
		Published     *bool          `json:"published"`
		Metadata      map[string]any `json:"metadata"`
	}
	if err := decodeJSONBody(r, &req, 2<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	a, err := s.Store.AppByID(ctx, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, f := range []struct{ from, to *string }{{req.DisplayName, &a.DisplayName}, {req.DeveloperName, &a.DeveloperName}, {req.Description, &a.Description},
		{req.Category, &a.Category}, {req.IconURL, &a.IconURL}, {req.HeroURL, &a.HeroURL}} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	if a.DisplayName == "" {
		writeAPIError(w, http.StatusBadRequest, "display_name can't be empty", "BadRequest", 400)
		return
	}
	if req.Published != nil {
		a.Published = *req.Published
	}
	m := map[string]any{}
	_ = json.Unmarshal(a.Metadata, &m)
	for k, v := range req.Metadata {
		if v == nil {
			delete(m, k)
		} else {
			m[k] = v
		}
	}
	if a.Metadata, err = json.Marshal(m); err != nil {
		s.fail(w, r, err)
		return
	}
	if a, err = s.Store.UpdateApp(ctx, a); err != nil {
		s.fail(w, r, err)
		return
	}
	s.Store.Audit(ctx, "admin", "app.update", a.ID, []byte("{}"))
	writeJSON(w, http.StatusOK, a)
}

// adminRecords lists the newest records of one kind.
func (s *Server) adminRecords(kind, field string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rs, err := s.Store.Records(r.Context(), kind, "", "", 500)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		out := []map[string]any{}
		for _, b := range rs {
			out = append(out, map[string]any{"id": b.ID, "user_id": b.UserID, "subject": b.Subject, "status": b.Status, "created_at": b.CreatedAt, "data": b.Data})
		}
		writeJSON(w, http.StatusOK, map[string]any{field: out})
	}
}

// trainUpdates lists the system apps that OSUpdater should install between OS
// updates: catalogue apps whose metadata has "system_update": true, optionally
// limited to one "update_channel". The headset skips versions it already has.
func (s *Server) trainUpdates(r *http.Request, channel string) ([]map[string]any, error) {
	apps, err := s.Store.ListApps(r.Context(), false)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	var newest int64
	for _, a := range apps {
		m := map[string]any{}
		_ = json.Unmarshal(a.Metadata, &m)
		if ch := asStringAny(m["update_channel"]); m["system_update"] != true || ch != "" && ch != channel {
			continue
		}
		b, err := s.Store.LatestBinary(r.Context(), a.ID)
		if err == store.ErrNotFound {
			continue
		} else if err != nil {
			return nil, err
		}
		newest = max(newest, b.CreatedAt.Unix())
		out = append(out, map[string]any{"application_id": a.ID, "application_name": a.DisplayName, "release_channel_id": channel, "release_channel_name": channel,
			"download_uri": s.PublicURL("/binaries/download/" + b.ID), "file_size": b.Size, "version_code": b.VersionCode, "version_name": b.Version,
			"package_name": a.PackageName, "reboot_required": m["reboot_required"] == true})
	}
	for _, o := range out { // one train: the client reads its version as a number
		o["train_id"], o["train_version"] = newest, strconv.FormatInt(newest, 10)
	}
	return out, nil
}
