package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/store"
)

func hexHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func equalText(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// ---------- presence ----------

const (
	heartbeatSeconds = 120                // well inside store.PresenceTTL
	homeAppID        = "1031607236937163" // vrshell: the user is in Home, not in an app
)

// handleUserHeartbeat: POST /user_heartbeat. PresenceManager reports the
// foreground app and the group presence the app has set.
func (s *Server) handleUserHeartbeat(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	_ = r.ParseForm()
	p := s.authed(w, r, false)
	if p == nil {
		return
	}
	ctx := r.Context()
	status := strings.ToUpper(r.Form.Get("current_status"))
	if status == "OFFLINE" {
		if err := s.Store.EndPresence(ctx, p.User.ID); err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"seconds_until_next_call_due": heartbeatSeconds, "users_to_ping": []any{}})
		return
	}
	rich := map[string]any{}
	_ = json.Unmarshal([]byte(r.Form.Get("rich_presence_options")), &rich)
	str := func(keys ...string) string {
		for _, k := range keys {
			if v := asStringAny(rich[k]); v != "" {
				return clip(v, 2048)
			}
		}
		return ""
	}
	n := store.Presence{UserID: p.User.ID, AppID: p.AppID, Destination: str("api_name", "destination_api_name"), Lobby: str("lobby_session_id"), Match: str("match_session_id"), Deeplink: str("deeplink_message_override", "deeplink_message")}
	n.Joinable = rich["is_joinable"] == true || asStringAny(rich["is_joinable"]) == "true"
	if app := r.Form.Get("app_id_override"); app == homeAppID {
		n = store.Presence{UserID: p.User.ID}
	} else if app != "" {
		id, err := s.Graph.AppIdentity(ctx, app, r.Form.Get("panel_package_name"))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if n.AppID = id; id == "" {
			n.AppID = clip(app, 64)
		}
	}
	if err := s.setPresence(ctx, n); err != nil {
		s.fail(w, r, err)
		return
	}
	// The client pings lobby members over the LAN; addresses of other people
	// are not something this server gives out.
	writeJSON(w, http.StatusOK, map[string]any{"seconds_until_next_call_due": heartbeatSeconds, "users_to_ping": []any{}})
}

func (s *Server) setPresence(ctx context.Context, n store.Presence) error {
	old, err := s.Store.PresenceOf(ctx, n.UserID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if _, err := s.Store.SetPresence(ctx, n); err != nil {
		return err
	}
	if n.AppID != "" && (old.AppID != n.AppID || old.Destination != n.Destination || !old.Online()) {
		if _, err := s.Store.PutRecord(ctx, store.Record{Kind: "presence_history", UserID: n.UserID, Subject: n.AppID, Data: map[string]any{"destination": n.Destination, "deeplink": n.Deeplink, "lobby": n.Lobby, "match": n.Match}}, 30*24*time.Hour); err != nil {
			return err
		}
	}
	if n.Lobby == "" || n.AppID == "" || (old.Lobby == n.Lobby && old.Online()) {
		return nil
	}
	return s.Store.MeetLobby(ctx, n)
}

// handlePresence: PUT /api/v1/me/presence for clients other than the headset.
func (s *Server) handlePresence(w http.ResponseWriter, r *http.Request) {
	p := s.authed(w, r, false)
	if p == nil {
		return
	}
	if r.Method == http.MethodDelete {
		if err := s.Store.EndPresence(r.Context(), p.User.ID); err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"success": true})
		return
	}
	var req struct {
		AppID       string `json:"app_id"`
		Destination string `json:"destination"`
		Lobby       string `json:"lobby_session_id"`
		Match       string `json:"match_session_id"`
		Deeplink    string `json:"deeplink_message"`
		Joinable    bool   `json:"is_joinable"`
	}
	if err := decodeJSONBody(r, &req, 1<<16); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	if p.AppID != "" {
		req.AppID = p.AppID // an app may only speak for itself
	}
	err := s.setPresence(r.Context(), store.Presence{UserID: p.User.ID, AppID: clip(req.AppID, 64), Destination: clip(req.Destination, 500), Lobby: clip(req.Lobby, 500), Match: clip(req.Match, 500), Deeplink: clip(req.Deeplink, 2048), Joinable: req.Joinable})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "refresh_within_seconds": heartbeatSeconds})
}

// ---------- parties ----------

func (s *Server) partyJSON(ctx context.Context, p store.Party) (map[string]any, error) {
	out := map[string]any{"id": p.ID, "group_id": p.GroupID, "join_policy": p.JoinPolicy, "max_size": p.MaxSize}
	for _, st := range []string{"joined", "invited"} {
		us, err := s.Store.PartyUsers(ctx, p.ID, st)
		if err != nil {
			return nil, err
		}
		l := []map[string]any{}
		for _, u := range us {
			l = append(l, map[string]any{"id": u.OculusID, "username": u.Username, "display_name": u.DisplayName, "is_leader": u.ID == p.Leader})
		}
		out[st] = l
	}
	return out, nil
}

func (s *Server) handleParty(w http.ResponseWriter, r *http.Request) {
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	ctx := r.Context()
	var party store.Party
	var err error
	switch op := r.PathValue("op"); {
	case r.Method == http.MethodGet && op == "current":
		party, err = s.Store.CurrentParty(ctx, p.User.ID)
	case r.Method == http.MethodPost && op == "create":
		party, err = s.Graph.NewParty(ctx, p.User.ID)
	case r.Method == http.MethodPost && op == "leave":
		if err = s.Store.LeaveParty(ctx, p.User.ID); err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"success": true})
			return
		}
	default:
		err = store.ErrNotFound
	}
	if err == nil {
		var out map[string]any
		if out, err = s.partyJSON(ctx, party); err == nil {
			writeJSON(w, http.StatusOK, out)
			return
		}
	}
	s.fail(w, r, err)
}

// handlePartyJoin admits invited people, and anyone when the party is open.
func (s *Server) handlePartyJoin(w http.ResponseWriter, r *http.Request) {
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	ctx := r.Context()
	party, err := s.Store.PartyByID(ctx, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	by, err := s.Store.PartyInviter(ctx, party.ID, p.User.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	if by == "" && party.JoinPolicy != "DIRECT_JOIN" {
		writeAPIError(w, http.StatusForbidden, "an invitation is needed to join this party", "Forbidden", 403)
		return
	}
	if err := s.Store.JoinParty(ctx, party.ID, p.User.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.partyJSON(ctx, party)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ---------- messages ----------

func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	ctx, group := r.Context(), r.PathValue("id")
	role, err := s.Store.GroupRole(ctx, group, p.User.ID)
	if err != nil || (role != "admin" && role != "member") {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	if r.Method == http.MethodPost {
		var req struct {
			Body string `json:"body"`
		}
		if err := decodeJSONBody(r, &req, 64<<10); err != nil || strings.TrimSpace(req.Body) == "" {
			writeAPIError(w, http.StatusBadRequest, "body is required", "BadRequest", 400)
			return
		}
		id, err := s.Store.AddMessage(ctx, group, p.User.ID, clip(req.Body, 5000), "")
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": id})
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	ms, err := s.Store.Messages(ctx, group, p.User.ID, after, 200)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": ms})
}

// ---------- remote installs and launches ----------

var remoteOps = map[string]bool{"INSTALL": true, "UPDATE": true, "UNINSTALL": true, "CANCEL": true}

func (s *Server) handleDevices(w http.ResponseWriter, r *http.Request) {
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	ds, err := s.Store.UserDevices(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := []map[string]any{}
	for _, d := range ds {
		out = append(out, map[string]any{"id": d.ID, "serial": d.Serial, "model": d.Model, "last_seen_at": d.LastSeenAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}

// handleRemoteInstall queues an app operation that the headset's store picks
// up (xoc_app_remote_operations).
func (s *Server) handleRemoteInstall(w http.ResponseWriter, r *http.Request) {
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	var req struct {
		DeviceID  string `json:"device_id"`
		AppID     string `json:"app_id"`
		Operation string `json:"operation"`
	}
	if err := decodeJSONBody(r, &req, 1<<16); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	if req.Operation == "" {
		req.Operation = "INSTALL"
	}
	ctx := r.Context()
	d, derr := s.Store.DeviceByID(ctx, req.DeviceID)
	has, err := s.Store.UserHasEntitlement(ctx, p.User.ID, req.AppID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if derr != nil || d.UserID != p.User.ID || !remoteOps[req.Operation] || !has {
		writeAPIError(w, http.StatusBadRequest, "device_id must be your headset, app_id an app you own, operation one of INSTALL, UPDATE, UNINSTALL, CANCEL", "BadRequest", 400)
		return
	}
	rec, err := s.Store.PutRecord(ctx, store.Record{Kind: "remote_op", UserID: p.User.ID, Subject: d.ID, Status: "PENDING", Data: map[string]any{"app_id": req.AppID, "operation_type": req.Operation}}, 30*24*time.Hour)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": rec.ID, "status": rec.Status})
}

func (s *Server) handleRemoteLaunch(w http.ResponseWriter, r *http.Request) {
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	var req struct {
		AppID       string `json:"app_id"`
		Destination string `json:"destination"`
	}
	if err := decodeJSONBody(r, &req, 1<<16); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	has, err := s.Store.UserHasEntitlement(r.Context(), p.User.ID, req.AppID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !has {
		writeAPIError(w, http.StatusBadRequest, "app_id must be an app you own", "BadRequest", 400)
		return
	}
	rec, err := s.Store.PutRecord(r.Context(), store.Record{Kind: "remote_launch", UserID: p.User.ID, Subject: req.AppID, Status: "QUEUED", Data: map[string]any{"app_id": req.AppID, "destination": clip(req.Destination, 500)}}, time.Hour)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": rec.ID, "status": rec.Status})
}

func (s *Server) handleNotifications(w http.ResponseWriter, r *http.Request) {
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	rs, err := s.Store.Records(r.Context(), "notification", p.User.ID, "", 200)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := []map[string]any{}
	for _, n := range rs {
		out = append(out, map[string]any{"id": n.ID, "type": n.Subject, "status": n.Status, "title": n.Data["title"], "message": n.Data["message"], "deeplink": n.Data["deeplink"], "created_at": n.CreatedAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"notifications": out})
}
