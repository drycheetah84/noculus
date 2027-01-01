package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/auth"
	"github.com/quest-private/meta-backend/internal/graphapi"
	"github.com/quest-private/meta-backend/internal/store"
)

// Deleting an account, and links with which an administrator lets somebody
// choose a new password. The server sends no mail, so the administrator
// passes the link on.

const resetLife = 24 * time.Hour

func (s *Server) accountRoutes(mux *http.ServeMux, on func(string, webHandler)) {
	on("POST /web/settings/delete", func(w http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		var req struct{ Password string }
		if err := readWeb(r, &req); err != nil {
			return nil, err
		}
		if err := s.Auth.CheckPassword(r.Context(), u, req.Password); err != nil {
			return nil, err
		}
		apps, err := s.Store.SoleOwnerOf(r.Context(), u.ID)
		if err != nil {
			return nil, err
		}
		if len(apps) > 0 {
			return nil, graphapi.UserError("You're the only owner of " + strings.Join(apps, ", ") + ". Delete that first, or make somebody else an owner.")
		}
		if err := s.Store.DeleteUser(r.Context(), u.ID); err != nil {
			return nil, err
		}
		s.Store.Audit(r.Context(), "", "user.delete", u.ID, nil)
		http.SetCookie(w, &http.Cookie{Name: webCookie, Path: "/", MaxAge: -1, HttpOnly: true})
		return nil, nil
	})
	mux.HandleFunc("POST /web/admin/users/{id}/reset", s.webAdmin(s.webFunc(func(_ http.ResponseWriter, r *http.Request, by store.User) (any, error) {
		u, err := s.Store.UserByID(r.Context(), r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		code := randomHex(20)
		if _, err := s.Store.PutRecord(r.Context(), store.Record{ID: "reset:" + resetKey(code), Kind: "password_reset", UserID: u.ID}, resetLife); err != nil {
			return nil, err
		}
		s.Store.Audit(r.Context(), by.ID, "user.reset_link", u.ID, nil)
		// Behind a #, so that it isn't sent to anybody by opening the page.
		return map[string]any{"url": s.PublicURL("/reset") + "#" + code}, nil
	})))
	mux.HandleFunc("POST /web/reset", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(webHeader) == "" {
			writeAPIError(w, http.StatusForbidden, "Use the website.", "Forbidden", 403)
			return
		}
		var req struct{ Code, Password string }
		err := readWeb(r, &req)
		if err == nil && len(req.Password) < 8 {
			err = graphapi.UserError("Use a password of at least 8 characters.")
		}
		ip := "reset|" + clientIP(r)
		if err == nil && !s.codes.Allow(ip) {
			err = auth.ErrTooManyAttempts
		}
		if err == nil {
			var rec store.Record
			rec, err = s.Store.TakeRecord(r.Context(), "password_reset", "reset:"+resetKey(req.Code))
			if errors.Is(err, store.ErrNotFound) {
				s.codes.Fail(ip)
				err = graphapi.UserError("This link was used already or is too old. Ask for a new one.")
			}
			if err == nil {
				var hash string
				if hash, err = auth.HashPassword(req.Password); err == nil {
					err = s.Store.ChangePassword(r.Context(), rec.UserID, hash, nil)
				}
				if err == nil {
					s.Store.Audit(r.Context(), rec.UserID, "user.password_reset", rec.UserID, nil)
				}
			}
		}
		if err != nil {
			s.webFail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"success": true})
	})
	mux.HandleFunc("GET /web/admin/log", s.webAdmin(func(w http.ResponseWriter, _ *http.Request) {
		lines := []logLine{}
		if h, ok := s.Log.Handler().(*LastLog); ok {
			lines = h.lines()
		}
		writeJSON(w, http.StatusOK, map[string]any{"lines": lines})
	}))
}

// resetKey is what the database keeps of a link: nothing that opens it.
func resetKey(code string) string { return hexToken(strings.TrimSpace(code)) }
