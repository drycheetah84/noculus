package httpapi

import (
	"net/http"
	"regexp"
	"time"

	"github.com/quest-private/meta-backend/internal/store"
)

// Admin side of the Platform SDK: what an app developer would set up in
// Meta's developer dashboard. {kind} is achievements, leaderboards, products
// or destinations; PUT creates or replaces one definition.

var sdkName = regexp.MustCompile(`^[^\x00-\x1f/]{1,200}$`)

func (s *Server) adminSDKRoutes(mux *http.ServeMux) {
	mux.Handle("GET /admin/v1/apps/{id}/sdk/{kind}", s.adminAuth(s.adminSDK))
	mux.Handle("PUT /admin/v1/apps/{id}/sdk/{kind}/{name}", s.adminAuth(s.adminSDK))
	mux.Handle("DELETE /admin/v1/apps/{id}/sdk/{kind}/{name}", s.adminAuth(s.adminSDK))
	mux.Handle("POST /admin/v1/apps/{id}/purchases", s.adminAuth(s.adminGrantPurchase))
	mux.Handle("DELETE /admin/v1/purchases/{id}", s.adminAuth(s.adminRevokePurchase))
	mux.Handle("GET /admin/v1/bug-reports", s.adminAuth(s.adminListBugReports))
	mux.Handle("GET /admin/v1/bug-files/{id}", s.adminAuth(s.adminBugFile))
	mux.Handle("POST /admin/v1/users/{id}/notifications", s.adminAuth(s.adminNotify))
}

func (s *Server) adminSDK(w http.ResponseWriter, r *http.Request) {
	ctx, name := r.Context(), r.PathValue("name")
	app, err := s.Store.AppByID(ctx, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	bad := func(msg string) { writeAPIError(w, http.StatusBadRequest, msg, "BadRequest", 400) }
	if r.Method != http.MethodGet && !sdkName.MatchString(name) {
		bad("invalid name")
		return
	}
	put := r.Method == http.MethodPut
	oneOf := func(v string, l ...string) bool {
		for _, e := range l {
			if v == e {
				return true
			}
		}
		return false
	}
	var out any = map[string]any{"success": true}
	switch r.PathValue("kind") {
	case "achievements":
		v := store.Achievement{Type: "SIMPLE"}
		if put {
			if err := decodeJSONBody(r, &v, 1<<20); err != nil {
				bad(err.Error())
				return
			}
			if !oneOf(v.Type, "SIMPLE", "COUNT", "BITFIELD") || v.Target < 0 || v.BitfieldLength < 0 || v.BitfieldLength > 4096 || (v.Type != "SIMPLE" && v.Target == 0) {
				bad("type must be SIMPLE, COUNT or BITFIELD; the last two need a target")
				return
			}
			v.AppID, v.APIName = app.ID, name
			out, err = v, s.Store.PutAchievement(ctx, v)
		} else if r.Method == http.MethodDelete {
			err = s.Store.DeleteAchievement(ctx, app.ID, name)
		} else {
			out, err = s.Store.Achievements(ctx, app.ID, nil)
		}
	case "leaderboards":
		var v store.Leaderboard
		if put {
			if err := decodeJSONBody(r, &v, 1<<20); err != nil {
				bad(err.Error())
				return
			}
			v.AppID, v.APIName = app.ID, name
			out, err = s.Store.PutLeaderboard(ctx, v)
		} else if r.Method == http.MethodDelete {
			err = s.Store.DeleteLeaderboard(ctx, app.ID, name)
		} else {
			out, err = s.Store.Leaderboards(ctx, app.ID, "")
		}
	case "products":
		v := store.Product{Type: "DURABLE"}
		if put {
			if err := decodeJSONBody(r, &v, 1<<20); err != nil {
				bad(err.Error())
				return
			}
			if !oneOf(v.Type, "CONSUMABLE", "DURABLE", "SUBSCRIPTION") {
				bad("type must be CONSUMABLE, DURABLE or SUBSCRIPTION")
				return
			}
			v.AppID, v.SKU = app.ID, name
			out, err = v, s.Store.PutProduct(ctx, v)
		} else if r.Method == http.MethodDelete {
			err = s.Store.DeleteProduct(ctx, app.ID, name)
		} else {
			out, err = s.Store.Products(ctx, app.ID, nil)
		}
	case "destinations":
		var v store.Destination
		if put {
			if err := decodeJSONBody(r, &v, 1<<20); err != nil {
				bad(err.Error())
				return
			}
			v.AppID, v.APIName = app.ID, name
			out, err = v, s.Store.PutDestination(ctx, v)
		} else if r.Method == http.MethodDelete {
			err = s.Store.DeleteDestination(ctx, app.ID, name)
		} else {
			out, err = s.Store.Destinations(ctx, app.ID, "")
		}
	default:
		err = store.ErrNotFound
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if r.Method != http.MethodGet {
		s.Store.Audit(ctx, "admin", "sdk."+r.PathValue("kind")+"."+r.Method, app.ID, nil)
		writeJSON(w, http.StatusOK, out)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{r.PathValue("kind"): out})
}

func (s *Server) adminGrantPurchase(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UserID    string     `json:"user_id"`
		SKU       string     `json:"sku"`
		ExpiresAt *time.Time `json:"expires_at"`
	}
	if err := decodeJSONBody(r, &req, 1<<16); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	u, err := s.Store.UserByID(r.Context(), req.UserID)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "user not found", "NotFound", 404)
		return
	}
	id, err := s.Store.GrantPurchase(r.Context(), r.PathValue("id"), req.SKU, u.ID, req.ExpiresAt)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.Store.Audit(r.Context(), "admin", "sdk.purchase.grant", id, nil)
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

func (s *Server) adminRevokePurchase(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.RevokePurchase(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	s.Store.Audit(r.Context(), "admin", "sdk.purchase.revoke", r.PathValue("id"), nil)
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) adminNotify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title    string `json:"title"`
		Message  string `json:"message"`
		Deeplink string `json:"deeplink"`
	}
	if err := decodeJSONBody(r, &req, 1<<16); err != nil || req.Title == "" {
		writeAPIError(w, http.StatusBadRequest, "title is required", "BadRequest", 400)
		return
	}
	u, err := s.Store.UserByID(r.Context(), r.PathValue("id"))
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "user not found", "NotFound", 404)
		return
	}
	if !s.Graph.Notify(r.Context(), u.ID, "ADMIN", req.Title, req.Message, req.Deeplink, nil) {
		writeAPIError(w, http.StatusInternalServerError, "notification not stored", "ServerError", 500)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"success": true})
}
