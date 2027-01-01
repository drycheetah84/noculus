package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/quest-private/meta-backend/internal/auth"
	"github.com/quest-private/meta-backend/internal/graphapi"
	"github.com/quest-private/meta-backend/internal/store"
)

// The website's pages about people and one's own account.

type webHandler func(w http.ResponseWriter, r *http.Request, u store.User) (any, error)

// webFunc wraps a page's call: it needs a signed-in person and answers with
// what the handler returns, nil being plain success.
func (s *Server) webFunc(f webHandler) http.HandlerFunc { return s.pageFunc(s.webAuth, f) }

// personFunc is webFunc for calls that the phone app makes as well.
func (s *Server) personFunc(f webHandler) http.HandlerFunc { return s.pageFunc(s.personAuth, f) }

func (s *Server) pageFunc(who func(http.ResponseWriter, *http.Request) *store.User, f webHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := who(w, r)
		if u == nil {
			return
		}
		out, err := f(w, r, *u)
		if err != nil {
			s.webFail(w, r, err)
			return
		}
		if out == nil {
			out = map[string]any{"success": true}
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// webFail is fail with the errors that a person can do something about.
func (s *Server) webFail(w http.ResponseWriter, r *http.Request, err error) {
	var said graphapi.UserError
	var clash conflictError
	switch {
	case errors.Is(err, errAnswered):
	case errors.As(err, &clash):
		writeAPIError(w, http.StatusConflict, clash.Error(), "Conflict", 409)
	case errors.As(err, &said):
		writeAPIError(w, http.StatusBadRequest, said.Error(), "BadRequest", 400)
	case errors.Is(err, graphapi.ErrRefused):
		writeAPIError(w, http.StatusForbidden, "You can't do this.", "Forbidden", 403)
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeAPIError(w, http.StatusForbidden, "That isn't your current password.", "Forbidden", 403)
	case errors.Is(err, auth.ErrTooManyAttempts):
		writeAPIError(w, http.StatusTooManyRequests, "Too many wrong passwords. Try again later.", "TooManyRequests", 429)
	default:
		s.fail(w, r, err)
	}
}

func readWeb(r *http.Request, to any) error {
	if err := decodeJSONBody(r, to, 1<<20); err != nil {
		return graphapi.UserError("The request can't be read.")
	}
	return nil
}

func (s *Server) sitePeopleRoutes(mux *http.ServeMux) {
	on := func(pattern string, f webHandler) { mux.HandleFunc(pattern, s.personFunc(f)) }

	on("GET /web/people", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		if q := r.URL.Query().Get("q"); q != "" {
			l, err := s.Graph.FindPeople(r.Context(), u, q)
			return map[string]any{"people": l}, err
		}
		return s.Graph.People(r.Context(), u)
	})
	on("GET /web/people/{name}", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		return s.Graph.Profile(r.Context(), u, r.PathValue("name"))
	})
	on("POST /web/people/{name}/{action}", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		return s.Graph.Relate(r.Context(), u, r.PathValue("name"), r.PathValue("action"))
	})
	on("POST /web/people/{name}/report", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		var req struct{ Reason string }
		if err := readWeb(r, &req); err != nil {
			return nil, err
		}
		t, err := s.Store.UserByUsername(r.Context(), r.PathValue("name"))
		if err == nil {
			_, err = s.Store.PutRecord(r.Context(), store.Record{Kind: "abuse_report", UserID: u.ID, Subject: t.ID, Status: "RECEIVED", Data: map[string]any{"reason": clip(req.Reason, 2000), "entrypoint": "website"}}, 0)
		}
		return nil, err
	})

	// ----- party -----
	on("GET /web/party", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		return s.Graph.Parties(r.Context(), u)
	})
	on("PATCH /web/party", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		var req struct{ Open bool }
		if err := readWeb(r, &req); err != nil {
			return nil, err
		}
		return nil, s.Graph.OpenParty(r.Context(), u, req.Open)
	})
	on("POST /web/party/invite/{name}", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		return nil, s.Graph.InviteToParty(r.Context(), u, r.PathValue("name"))
	})
	on("DELETE /web/party/invited/{id}", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		return nil, s.Store.CancelPartyInvite(r.Context(), r.PathValue("id"), u.ID)
	})

	// ----- chats -----
	on("GET /web/chats", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		l, err := s.Graph.Chats(r.Context(), u)
		return map[string]any{"chats": l}, err
	})
	on("POST /web/chats", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		var req struct {
			People []string
			Name   string
		}
		if err := readWeb(r, &req); err != nil {
			return nil, err
		}
		id, err := s.Graph.StartChat(r.Context(), u, req.People, req.Name)
		return map[string]any{"id": id}, err
	})
	on("GET /web/chats/{id}", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		o, err := s.Graph.Chat(r.Context(), u, r.PathValue("id"), after)
		if err == nil {
			o["in_call"], o["calls"] = s.callOf(r.Context(), r.PathValue("id")), s.calls.Load() != nil
		}
		return o, err
	})
	on("POST /web/chats/{id}", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		var req struct{ Text string }
		if err := readWeb(r, &req); err != nil {
			return nil, err
		}
		id, err := s.Graph.Say(r.Context(), u, r.PathValue("id"), req.Text)
		return map[string]any{"id": id}, err
	})
	on("DELETE /web/chats/{id}", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		return nil, s.Graph.LeaveChat(r.Context(), u, r.PathValue("id"))
	})

	s.callRoutes(on)
	s.accountRoutes(mux, on)

	// ----- reviews and testing -----
	on("PUT /web/apps/{id}/review", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		var req struct {
			Stars       int
			Title, Text string
		}
		if err := readWeb(r, &req); err != nil {
			return nil, err
		}
		return nil, s.Graph.Rate(r.Context(), u, r.PathValue("id"), req.Stars, req.Title, req.Text)
	})
	on("DELETE /web/apps/{id}/review", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		return nil, s.Graph.Rate(r.Context(), u, r.PathValue("id"), 0, "", "")
	})
	on("POST /web/apps/{id}/ask", s.webAsk)
	on("PUT /web/apps/{id}/channel", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		var req struct{ Channel string }
		if err := readWeb(r, &req); err != nil {
			return nil, err
		}
		return nil, s.Store.UseChannel(r.Context(), r.PathValue("id"), u.ID, req.Channel)
	})
	on("DELETE /web/apps/{id}/channel/{channel}", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		return nil, s.Store.RemoveTester(r.Context(), r.PathValue("id"), r.PathValue("channel"), u.ID)
	})

	// ----- notifications -----
	on("GET /web/notifications", s.webNotifications)
	on("POST /web/notifications/read", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		rs, err := s.Store.Records(r.Context(), "notification", u.ID, "", 200)
		for _, n := range rs {
			if n.Status == "PENDING" && err == nil {
				err = s.Store.SetRecordStatus(r.Context(), "notification", n.ID, "READ")
			}
		}
		return nil, err
	})

	// ----- photos -----
	on("GET /web/photos", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		rs, err := s.Store.Records(r.Context(), "media", u.ID, "", 2000)
		if err != nil {
			return nil, err
		}
		out := []map[string]any{}
		for _, m := range rs {
			if m.Status != "FOLDER" {
				out = append(out, s.mediaJSON(r.Context(), m))
			}
		}
		used, err := s.Store.UsedBytes(r.Context(), u.ID)
		return map[string]any{"files": out, "used": used, "quota": s.Cfg.UserQuotaBytes}, err
	})
	on("POST /web/photos", s.webAddPhoto)
	on("POST /web/uploads", s.webStartUpload)
	on("PUT /web/uploads/{id}", s.webUploadChunk)
	on("POST /web/photos/share", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		var req struct{ IDs []string }
		if err := readWeb(r, &req); err != nil {
			return nil, err
		}
		link, err := s.Graph.ShareFiles(r.Context(), u, req.IDs)
		return map[string]any{"url": link}, err
	})

	// ----- account -----
	on("GET /web/settings", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		o, err := s.Graph.Settings(r.Context(), u)
		if err != nil {
			return nil, err
		}
		l, err := s.Store.SignIns(r.Context(), u.ID)
		here := hexToken(personToken(r))
		ins := []map[string]any{}
		for _, x := range l {
			ins = append(ins, map[string]any{"id": x.ID, "kind": x.Kind, "headset": x.DeviceID != "", "since": x.Created, "used": x.LastUsed, "here": x.ID == here})
		}
		o["sign_ins"], o["choices"] = ins, graphapi.PrivacyChoices()
		return o, err
	})
	on("PATCH /web/settings", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		var c graphapi.SettingsChange
		if err := readWeb(r, &c); err != nil {
			return nil, err
		}
		return nil, s.Graph.SaveSettings(r.Context(), u, c)
	})
	on("POST /web/settings/password", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		var req struct{ Current, Next string }
		if err := readWeb(r, &req); err != nil {
			return nil, err
		}
		if len(req.Next) < 8 {
			return nil, graphapi.UserError("Use a password of at least 8 characters.")
		}
		err := s.Auth.ChangePassword(r.Context(), u, req.Current, req.Next, personToken(r))
		if err == nil {
			s.Store.Audit(r.Context(), u.ID, "user.password_change", u.ID, nil)
		}
		return nil, err
	})
	on("DELETE /web/settings/sign-ins/{id}", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		return nil, s.Store.EndSignIn(r.Context(), u.ID, r.PathValue("id"))
	})
}

// hexToken is how store.SignIns names the session of a token.
func hexToken(token string) string {
	const digits = "0123456789abcdef"
	out := []byte{}
	for _, b := range auth.HashToken(token)[:8] {
		out = append(out, digits[b>>4], digits[b&15])
	}
	return string(out)
}

// webAsk tells whoever runs an app that somebody would like to have it.
func (s *Server) webAsk(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	ctx := r.Context()
	a, err := s.Store.AppByID(ctx, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if !a.Published {
		return nil, store.ErrNotFound
	}
	old, err := s.Store.Records(ctx, "app_request", u.ID, a.ID, 1)
	if err != nil || len(old) > 0 {
		return nil, err
	}
	_, err = s.Store.PutRecord(ctx, store.Record{Kind: "app_request", UserID: u.ID, Subject: a.ID, Status: "PENDING"}, 0)
	return nil, err
}

func (s *Server) webNotifications(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	ctx := r.Context()
	rs, err := s.Store.Records(ctx, "notification", u.ID, "", 100)
	if err != nil {
		return nil, err
	}
	out, fresh := []map[string]any{}, 0
	for _, n := range rs {
		if n.Subject == "TEST_INVITE" || graphapi.Brief(n.Subject) {
			continue // test invitations are listed below, the others elsewhere
		}
		if n.Status == "PENDING" {
			fresh++
		}
		link := ""
		if l := asStringAny(n.Data["web"]); len(l) > 1 && l[0] == '/' && l[1] != '/' {
			link = l
		}
		out = append(out, map[string]any{"id": n.ID, "title": n.Data["title"], "text": n.Data["message"], "at": n.CreatedAt, "new": n.Status == "PENDING", "link": link})
	}
	invites, err := s.Store.TestInvites(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	tests := []map[string]any{}
	for _, t := range invites {
		tests = append(tests, map[string]any{"app": map[string]any{"id": t.App.ID, "name": t.App.DisplayName, "icon": t.App.IconURL, "developer": t.App.DeveloperName}, "channel": t.Channel, "at": t.At})
	}
	chats, err := s.Store.UnreadThreads(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	wants, err := s.Store.EdgeSources(ctx, u.ID, store.EdgeFollowRequest)
	return map[string]any{"notifications": out, "new": fresh, "tests": tests, "unread_chats": chats, "follow_requests": len(wants)}, err
}
