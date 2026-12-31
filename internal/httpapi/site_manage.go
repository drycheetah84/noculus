package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/quest-private/meta-backend/internal/auth"
	"github.com/quest-private/meta-backend/internal/graphapi"
	"github.com/quest-private/meta-backend/internal/store"
)

// Running the server from the website: app reviews, accounts, reports,
// firmware releases and the server's state.

func (s *Server) siteManageRoutes(mux *http.ServeMux) {
	on := func(pattern string, f webHandler) { mux.HandleFunc(pattern, s.webAdmin(s.webFunc(f))) }

	on("GET /web/admin/review", func(_ http.ResponseWriter, r *http.Request, _ store.User) (any, error) {
		apps, err := s.Store.AppsInReview(r.Context())
		out := []map[string]any{}
		for _, a := range apps {
			out = append(out, devCard(a, "owner"))
		}
		return map[string]any{"apps": out}, err
	})
	on("POST /web/admin/review/{id}", s.webDecide)

	on("GET /web/admin/users", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		us, err := s.Store.ListUsers(r.Context(), 500)
		out := []map[string]any{}
		for _, x := range us {
			p := webPerson(x)
			p["id"], p["email"], p["admin"], p["disabled"], p["joined"], p["you"] = x.ID, x.Email, x.IsAdmin, x.Disabled, x.CreatedAt, x.ID == u.ID
			out = append(out, p)
		}
		return map[string]any{"users": out}, err
	})
	on("POST /web/admin/users", s.webMakeUser)
	on("PATCH /web/admin/users/{id}", s.webChangeUser)

	on("GET /web/admin/reports", s.webReports)
	on("POST /web/admin/reports/{kind}/{id}/close", func(_ http.ResponseWriter, r *http.Request, _ store.User) (any, error) {
		kind := map[string]string{"abuse": "abuse_report", "bug": "bug_report"}[r.PathValue("kind")]
		return nil, s.Store.SetRecordStatus(r.Context(), kind, r.PathValue("id"), "CLOSED")
	})
	mux.HandleFunc("GET /web/admin/bug-files/{id}", s.webAdminLink(s.adminBugFile))

	mux.HandleFunc("GET /web/admin/ota", s.webAdmin(s.adminListOTAReleases))
	mux.HandleFunc("PATCH /web/admin/ota/{id}", s.webAdmin(s.adminUpdateOTARelease))
	mux.HandleFunc("DELETE /web/admin/ota/{id}", s.webAdmin(s.adminDeleteOTARelease))
	mux.HandleFunc("GET /web/admin/unknown", s.webAdmin(s.adminListUnknownOps))
	on("DELETE /web/admin/unknown", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		s.mu.Lock()
		clear(s.unknownPaths) // each is recorded once until then
		s.mu.Unlock()
		return nil, s.Store.ClearUnknownOperations(r.Context())
	})
}

// webAdminLink is webAdmin for downloads: a link can't send the header, so
// the cookie alone counts. It must only guard calls that change nothing.
func (s *Server) webAdminLink(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set(webHeader, "1")
		s.webAdmin(next)(w, r)
	}
}

// webDecide approves an app, which puts it into the Store, or sends it back.
func (s *Server) webDecide(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	var req struct {
		Approve bool
		Note    string
	}
	if err := readWeb(r, &req); err != nil {
		return nil, err
	}
	ctx := r.Context()
	a, err := s.Store.AppByID(ctx, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	review, title, note := "approved", a.DisplayName+" is in the Store", strings.TrimSpace(clip(req.Note, 2000))
	if !req.Approve {
		if review, title = "rejected", a.DisplayName+" needs changes"; note == "" {
			return nil, graphapi.UserError("Tell the team what to change.")
		}
	} else if a.LatestBinaryID == "" {
		return nil, graphapi.UserError("The app has no build on LIVE.")
	}
	if err := s.Store.SetReview(ctx, a.ID, review, note); err != nil {
		return nil, err
	}
	s.Store.Audit(ctx, u.ID, "app.review."+review, a.ID, nil)
	team, err := s.Store.Team(ctx, a.ID)
	for _, t := range team {
		if t.User.ID != u.ID {
			s.Graph.Notify(ctx, t.User.ID, "REVIEW", title, note, "", map[string]any{"web": "/developer/" + a.ID})
		}
	}
	return nil, err
}

func (s *Server) webMakeUser(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	var req struct{ Email, Username, Name, Password string }
	if err := readWeb(r, &req); err != nil {
		return nil, err
	}
	req.Email = strings.TrimSpace(req.Email)
	if !graphapi.ValidAlias(req.Username) || !strings.Contains(req.Email, "@") || len(req.Password) < 8 {
		return nil, graphapi.UserError("Use a real e-mail address, a username of 3 to 30 letters and digits, and a password of at least 8 characters.")
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		return nil, err
	}
	n, err := s.Store.CreateUser(r.Context(), req.Email, req.Username, firstOf(strings.TrimSpace(clip(req.Name, 60)), req.Username), hash, false)
	if errors.Is(err, store.ErrConflict) {
		return nil, conflict("Somebody has this e-mail address or username already.")
	}
	if err == nil {
		s.Store.Audit(r.Context(), u.ID, "user.create", n.ID, nil)
	}
	return map[string]any{"id": n.ID}, err
}

// webChangeUser locks an account, makes it an administrator or gives it a new
// password. Nobody can do that to their own account, so one administrator
// always stays.
func (s *Server) webChangeUser(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	var req struct {
		Disabled, Admin *bool
		Password        *string
	}
	if err := readWeb(r, &req); err != nil {
		return nil, err
	}
	ctx := r.Context()
	t, err := s.Store.UserByID(ctx, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if t.ID == u.ID {
		return nil, graphapi.UserError("You can't do this to your own account.")
	}
	if req.Password != nil {
		if len(*req.Password) < 8 {
			return nil, graphapi.UserError("Use a password of at least 8 characters.")
		}
		hash, err := auth.HashPassword(*req.Password)
		if err == nil {
			err = s.Store.ChangePassword(ctx, t.ID, hash, nil)
		}
		if err != nil {
			return nil, err
		}
	}
	if req.Disabled != nil {
		if err := s.Store.SetUserDisabled(ctx, t.ID, *req.Disabled); err != nil {
			return nil, err
		}
	}
	if req.Admin != nil {
		if err := s.Store.SetUserAdmin(ctx, t.ID, *req.Admin); err != nil {
			return nil, err
		}
	}
	detail, _ := json.Marshal(map[string]any{"disabled": req.Disabled, "admin": req.Admin, "password": req.Password != nil})
	s.Store.Audit(ctx, u.ID, "user.change", t.ID, detail)
	return nil, nil
}

func (s *Server) webReports(_ http.ResponseWriter, r *http.Request, _ store.User) (any, error) {
	ctx := r.Context()
	abuse, err := s.Store.Records(ctx, "abuse_report", "", "", 200)
	if err != nil {
		return nil, err
	}
	bugs, err := s.Store.Records(ctx, "bug_report", "", "", 200)
	if err != nil {
		return nil, err
	}
	people, bugsOut := []map[string]any{}, []map[string]any{}
	for _, a := range abuse {
		people = append(people, map[string]any{"id": a.ID, "by": s.userName(ctx, a.UserID), "about": s.reported(ctx, a), "reason": strings.TrimSpace(asStringAny(a.Data["reason"]) + "\n" + asStringAny(a.Data["details"])), "at": a.CreatedAt, "closed": a.Status == "CLOSED"})
	}
	for _, b := range bugs {
		fs, err := s.Store.Records(ctx, "bug_file", "", b.ID, bugMaxParts)
		if err != nil {
			return nil, err
		}
		files := []map[string]any{}
		for _, f := range fs {
			files = append(files, map[string]any{"name": firstOf(asStringAny(f.Data["name"]), asStringAny(f.Data["field"])), "size": f.Data["size"], "url": "/web/admin/bug-files/" + f.ID})
		}
		bugsOut = append(bugsOut, map[string]any{"id": b.ID, "by": s.userName(ctx, b.UserID), "text": bugText(b.Data), "at": b.CreatedAt, "closed": b.Status == "CLOSED", "files": files})
	}
	return map[string]any{"people": people, "bugs": bugsOut}, nil
}

// reported names what an abuse report is about.
func (s *Server) reported(ctx context.Context, a store.Record) string {
	if u, err := s.Store.UserByID(ctx, a.Subject); err == nil {
		return firstOf(u.DisplayName, u.Username)
	}
	if u, err := s.Store.UserByOculusID(ctx, a.Subject); err == nil {
		return firstOf(u.DisplayName, u.Username)
	}
	if x, err := s.Store.AppByID(ctx, a.Subject); err == nil {
		return x.DisplayName
	}
	return a.Subject
}

func bugText(d map[string]any) string {
	for _, k := range []string{"description", "user_description", "message", "text", "title"} {
		if t := asStringAny(d[k]); t != "" {
			return clip(t, 5000)
		}
	}
	return ""
}
