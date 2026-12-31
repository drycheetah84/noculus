package graphapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/auth"
	"github.com/quest-private/meta-backend/internal/store"
)

// Platform SDK REST API (graph.oculus.com), as called for games by
// HorizonPlatformProviders and by libovrplatform.so in Horizon.apk:
// users, achievements, leaderboards, challenges, group presence and in-app
// products. Calls look like GET /me/friends?fields=id,alias and are made with
// an app token (see /authenticate_application), which names both the user and
// the app. "application/..." means the token's own app.

type apiError struct {
	status, code int
	message      string
}

func (e *apiError) Error() string { return e.message }

func bad(format string, a ...any) error {
	return &apiError{http.StatusBadRequest, 100, fmt.Sprintf(format, a...)}
}

var (
	errNoApp    = &apiError{http.StatusBadRequest, 100, "An application access token is required"}
	errNotFound = &apiError{http.StatusNotFound, 803, "Object does not exist or is not visible to this user"}
	errDenied   = &apiError{http.StatusForbidden, 200, "Permission denied"}
	errNoMedia  = &apiError{http.StatusNotImplemented, 2, "Real-time relay services are not provided by this server"}
	errRetired  = &apiError{http.StatusNotImplemented, 2, "The rooms and matchmaking APIs were retired by Meta and are not provided"}
)

// call is one SDK request.
type call struct {
	*exec
	u     *store.User
	app   *store.App
	id    string
	query url.Values // for paging links
	path  string
}

type sdkFunc func(c *call) (any, error)

// ServeSDK answers a Platform SDK call and reports whether the path is one.
func (s *Service) ServeSDK(w http.ResponseWriter, r *http.Request) bool {
	segs := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	fn, id := s.sdkRoute(r.Method, segs)
	if fn == nil {
		return false
	}
	params, err := restParams(r)
	if err != nil {
		s.writeSDKError(w, r, bad("%v", err))
		return true
	}
	token := RequestToken(r, params)
	ctx := s.withToken(r.Context(), token)
	req := &Request{Variables: params, AccessToken: token, AppHint: truncate(r.UserAgent(), 160)}
	c := &call{exec: s.newExec(ctx, r.Method+" "+r.URL.Path, req), id: id, query: r.URL.Query(), path: r.URL.Path}
	c.exec.args = params
	if c.u = c.viewer; c.u == nil {
		s.writeSDKError(w, r, auth.ErrUnauthorized)
		return true
	}
	if p := PrincipalFrom(ctx); p.AppID != "" {
		if a, err := s.Store.AppByID(ctx, p.AppID); err == nil {
			c.app = &a
		}
	}
	v, err := fn(c)
	if err == nil {
		err = c.err
	}
	if err != nil {
		s.writeSDKError(w, r, err)
		return true
	}
	var fields []selection
	if f := c.str("fields"); f != "" {
		if fields, err = parseFields(f); err != nil {
			s.writeSDKError(w, r, bad("Invalid fields: %v", err))
			return true
		}
	}
	var out any
	if l, ok := v.(list); ok {
		out = map[string]any{"data": c.pick(l.items, fields, true, 0), "paging": l.paging, "summary": map[string]any{"total_count": l.total}}
	} else {
		out = c.pick(v, fields, true, 0)
	}
	if c.err != nil {
		s.writeSDKError(w, r, c.err)
		return true
	}
	s.implOps.Add(1)
	s.writeJSON(w, http.StatusOK, out)
	return true
}

func (s *Service) writeSDKError(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apiError
	switch {
	case errors.As(err, &ae):
	case errors.Is(err, auth.ErrUnauthorized):
		ae = &apiError{http.StatusUnauthorized, 190, "Invalid OAuth access token"}
	case errors.Is(err, store.ErrNotFound):
		ae = errNotFound
	case errors.Is(err, store.ErrLimit):
		ae = &apiError{http.StatusBadRequest, 100, "This application has too many automatically created entries; define them in the admin API"}
	case errors.Is(err, errQueryTooLarge):
		ae = &apiError{http.StatusBadRequest, 1, err.Error()}
	default:
		s.Log.Error("platform sdk call failed", "path", r.URL.Path, "err", err)
		ae = &apiError{http.StatusInternalServerError, 2, "Internal server error"}
	}
	s.writeJSON(w, ae.status, map[string]any{"error": map[string]any{"message": ae.message, "type": "OAuthException", "code": ae.code, "is_transient": ae.status >= 500 && ae.status != 501}})
}

// restParams merges query, form and JSON body; list-valued parameters arrive
// as JSON text and are decoded.
func restParams(r *http.Request) (map[string]any, error) {
	out := map[string]any{}
	add := func(vs url.Values) {
		for k, v := range vs {
			if len(v) == 0 {
				continue
			}
			s := v[len(v)-1]
			var l []any
			if t := strings.TrimSpace(s); strings.HasPrefix(t, "[") {
				d := json.NewDecoder(strings.NewReader(t))
				d.UseNumber()
				if d.Decode(&l) == nil {
					out[k] = l
					continue
				}
			}
			out[k] = s
		}
	}
	add(r.URL.Query())
	if r.Body == nil {
		return out, nil
	}
	const limit = 1 << 20
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct == "multipart/form-data" {
		if err := r.ParseMultipartForm(limit); err != nil {
			return nil, errors.New("invalid multipart body")
		}
		defer func() { _ = r.MultipartForm.RemoveAll() }()
		add(r.MultipartForm.Value)
		return out, nil
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil || len(b) > limit {
		return nil, errors.New("request body too large")
	}
	if t := strings.TrimSpace(string(b)); strings.HasPrefix(t, "{") {
		d := json.NewDecoder(strings.NewReader(t))
		d.UseNumber()
		var m map[string]any
		if err := d.Decode(&m); err != nil {
			return nil, errors.New("invalid JSON body")
		}
		for k, v := range m {
			out[k] = v
		}
	} else if t != "" {
		vs, err := url.ParseQuery(t)
		if err != nil {
			return nil, errors.New("invalid form body")
		}
		add(vs)
	}
	return out, nil
}

// RequestToken finds the access token of a REST call: header, then parameter.
func RequestToken(r *http.Request, params map[string]any) string {
	if t := firstNonEmpty(bearerToken(r.Header.Get("Authorization")), r.Header.Get("X-Access-Token")); t != "" {
		return t
	}
	if t := strings.TrimSpace(r.URL.Query().Get("access_token")); t != "" {
		return t
	}
	return strings.TrimSpace(scalar(params["access_token"]))
}

// ---------- routing ----------

var sdkRoutes = map[string]sdkFunc{
	"GET me":                             func(c *call) (any, error) { return c.sdkUser(*c.u), nil },
	"GET me/friends":                     sdkFriends,
	"GET me/recently_met_users":          sdkRecentlyMet,
	"GET me/application_invitable_users": sdkInvitable,
	"GET me/invitable_users":             sdkInvitable,
	"GET me/sent_application_invites":    sdkSentInvites,
	"POST me/send_application_invites":   sdkSendInvites,
	"GET me/sdk_accounts":                sdkAccounts,
	"GET me/achievements":                sdkProgress,
	"POST me/achievements":               sdkAdvance,
	"GET me/room_invite_notifications":   emptyList,
	"GET me/current_room":                emptyList,
	"GET user_get_blocked_users":         sdkBlocked,
	"GET me/blocked_users":               sdkBlocked,
	"POST user_nonce_generate":           sdkNonce,
	"POST user_nonce_validate":           sdkNonceValidate,
	"POST age_category_report":           sdkAgeReport,

	"GET {app}/achievement_definitions": sdkDefinitions,
	"GET {app}/destinations":            sdkDestinations,
	"GET {app}/available_purchases":     sdkProducts,
	"GET {app}/viewer_purchases":        sdkPurchases,
	"POST {app}/consume_entitlement":    sdkConsume,
	"GET {app}/leaderboards":            sdkLeaderboards,
	"GET {app}/challenges":              sdkChallenges,
	"POST {app}/challenges":             sdkCreateChallenge,
	"GET {app}/moderated_rooms":         emptyList,
	"GET {app}/named_rooms":             emptyList,

	"GET leaderboard_entries":             sdkEntries,
	"POST leaderboard_submit_entry":       sdkSubmit,
	"POST leaderboard_remove_all_entries": sdkReset,

	"GET {id}/entries":         sdkChallengeEntries,
	"POST {id}/join":           challengeState("joined"),
	"POST {id}/leave":          challengeState(""),
	"POST {id}/decline_invite": challengeState("declined"),
	"POST {id}/invite":         sdkChallengeInvite,
	"POST {id}/invite_users":   sdkChallengeInvite,

	"POST {id}/triggered_notifs_with_text_map": sdkTriggerNotification,
	"GET {id}":    sdkObject,
	"POST {id}":   sdkUpdateChallenge,
	"DELETE {id}": sdkDeleteChallenge,

	"POST party_create":                       sdkPartyCreate,
	"POST party_gather_in_application":        sdkPartyGather,
	"POST client_sdk_test_user":               sdkTestUser,
	"POST client_sdk_test_user_make_friends":  sdkTestUser,
	"POST networking_send_blob":               failWith(errNoMedia),
	"POST networking_discover_turn":           failWith(errNoMedia),
	"GET networking_discover_turn":            failWith(errNoMedia),
	"POST rtc/connections":                    failWith(errNoMedia),
	"POST verts/connect":                      failWith(errNoMedia),
	"POST verts/net_sync_connect":             failWith(errNoMedia),
	"POST verts/log":                          okay,
	"POST verts/net_sync_log":                 okay,
	"POST matchmaking_report_pings":           failWith(errRetired),
	"POST matchmaking_report_result_insecure": failWith(errRetired),
}

func failWith(err error) sdkFunc     { return func(*call) (any, error) { return nil, err } }
func okay(*call) (any, error)        { return Obj{"success": true}, nil }
func emptyList(c *call) (any, error) { return c.slice(nil), nil }
func isRoomCall(p string) bool {
	return strings.HasPrefix(p, "room_") || strings.HasPrefix(p, "matchmaking_")
}

var idRE = regexp.MustCompile(`^[0-9]{5,20}$`)

func (s *Service) sdkRoute(method string, segs []string) (sdkFunc, string) {
	if method == http.MethodHead {
		method = http.MethodGet
	}
	if f := sdkRoutes[method+" "+strings.Join(segs, "/")]; f != nil {
		return f, ""
	}
	if len(segs) == 1 && isRoomCall(segs[0]) {
		return failWith(errRetired), ""
	}
	isID := idRE.MatchString(segs[0])
	switch len(segs) {
	case 1:
		if isID || segs[0] == "application" {
			return sdkRoutes[method+" {id}"], segs[0]
		}
	case 2:
		if !isID && segs[0] != "application" {
			// Notification templates have symbolic ids, app ids may be chosen by the admin.
			if segs[1] != "triggered_notifs_with_text_map" && s.Store != nil {
				if _, err := s.Store.AppByID(context.Background(), segs[0]); err != nil {
					return nil, ""
				}
			}
		}
		if f := sdkRoutes[method+" {app}/"+segs[1]]; f != nil {
			return onApp(f), segs[0]
		}
		return sdkRoutes[method+" {id}/"+segs[1]], segs[0]
	}
	return nil, ""
}

// onApp selects the app named in the path. A client knows its app under the
// id Meta gave it; when that id is not in this catalog the token's app is meant.
func onApp(f sdkFunc) sdkFunc {
	return func(c *call) (any, error) {
		if c.id != "application" {
			if a, err := c.s.Store.AppByID(c.ctx, c.id); err == nil {
				if !c.visible(a) {
					return nil, errNotFound
				}
				c.app = &a
			}
		}
		if c.app == nil {
			return nil, errNoApp
		}
		return f(c)
	}
}

// ---------- lists ----------

type list struct {
	items  []Obj
	total  int
	paging map[string]any
}

const sdkMaxPage = 100

func (c *call) limit() int {
	n := c.integer(25, "limit")
	return min(max(n, 1), sdkMaxPage)
}

// window turns after/before cursors into an offset. start applies to the
// first page.
func (c *call) window(start int) (off, limit int) {
	limit = c.limit()
	dec := func(k string) (int, bool) {
		b, err := base64.RawURLEncoding.DecodeString(c.str(k))
		if err != nil || len(b) == 0 {
			return 0, false
		}
		n, err := strconv.Atoi(string(b))
		return n, err == nil && n >= 0
	}
	if n, ok := dec("after"); ok {
		return n, limit
	}
	if n, ok := dec("before"); ok {
		if n < limit {
			return 0, max(n, 1)
		}
		return n - limit, limit
	}
	return max(start, 0), limit
}

func (c *call) pages(off, n, total int) map[string]any {
	cur := func(i int) string { return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(i))) }
	p := map[string]any{"cursors": map[string]any{"before": cur(off), "after": cur(off + n)}}
	link := func(k string, i int) string {
		q := url.Values{}
		for name, v := range c.query {
			if name != "access_token" && name != "after" && name != "before" {
				q[name] = v
			}
		}
		q.Set(k, cur(i))
		return c.s.link(c.path, q)
	}
	if off+n < total && n > 0 {
		p["next"] = link("after", off+n)
	}
	if off > 0 {
		p["previous"] = link("before", off)
	}
	return p
}

func (c *call) slice(items []Obj) list {
	off, limit := c.window(0)
	total := len(items)
	off = min(off, total)
	part := items[off:min(off+limit, total)]
	if part == nil {
		part = []Obj{}
	}
	return list{part, total, c.pages(off, len(part), total)}
}

func data(items []Obj) Obj { return Obj{"data": items} }

// ---------- users ----------

func (c *call) sdkUser(u store.User) Obj {
	self := u.ID == c.u.ID
	r := c.relation(u.ID)
	photo := stateString(c.stateOf(u.ID), "photo_uri", c.s.PublicBaseURL+DefaultAvatarPath+url.PathEscape(u.OculusID))
	o := Obj{"id": u.OculusID, "alias": u.Username, "display_name": u.DisplayName, "profile_url": photo, "profile_url_small": photo, "current_room": nil, "token": "",
		"presence": "", "presence_status": "UNKNOWN", "presence_deeplink_message": "", "presence_destination_api_name": "", "presence_lobby_session_id": "", "presence_match_session_id": ""}
	o["org_scoped_id"] = func() any { return c.orgScopedID(u) }
	if self {
		o["managed_info"] = nil // not a managed (work) account
		o["age_category"] = stateString(c.stateOf(u.ID), "age_category", "UNKNOWN")
		o["detailed_age_category"] = o["age_category"]
		o["current_party"] = func() any { return c.sdkParty(u) }
	}
	if r.blocked() {
		return o
	}
	v := c.presenceOf(u, self, r)
	o["presence"], o["presence_status"] = v.line, v.status()
	if v.online && v.visible {
		o["presence_destination_api_name"] = v.p.Destination
		if self || v.joinable {
			o["presence_deeplink_message"], o["presence_lobby_session_id"], o["presence_match_session_id"] = v.p.Deeplink, v.p.Lobby, v.p.Match
		}
	}
	return o
}

func (c *call) sdkUsers(us []store.User, err error) []Obj {
	out := []Obj{}
	if !c.ok(err) {
		return out
	}
	for _, u := range us {
		out = append(out, c.sdkUser(u))
	}
	return out
}

func (c *call) sdkUserByUUID(id string) any {
	u, err := c.s.Store.UserByID(c.ctx, id)
	if !c.ok(err) {
		return nil
	}
	return c.sdkUser(u)
}

// orgScopedID is stable for one user and developer, and unlinkable across
// developers.
func (c *call) orgScopedID(u store.User) any {
	org := "none"
	if c.app != nil {
		org = firstNonEmpty(c.app.DeveloperName, c.app.ID)
	}
	key, err := c.s.secret(c.ctx, "org_scoped_id")
	if !c.ok(err) {
		return nil
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte(org + "\x00" + u.ID))
	return strconv.FormatUint(1e16+binary.BigEndian.Uint64(m.Sum(nil))%(9e16), 10)
}

func sdkFriends(c *call) (any, error) {
	us, err := c.mutuals(c.u.ID)
	return c.slice(c.sdkUsers(us, err)), nil
}

func sdkRecentlyMet(c *call) (any, error) {
	us, err := c.recentlyMet(c.u.ID)
	return c.slice(c.sdkUsers(us, err)), nil
}

// invitables are friends, then recently met people.
func (c *call) invitables() ([]store.User, error) {
	us, err := c.mutuals(c.u.ID)
	if err != nil {
		return nil, err
	}
	met, err := c.recentlyMet(c.u.ID)
	if err != nil {
		return nil, err
	}
	seen, out := map[string]bool{c.u.ID: true}, []store.User{}
	for _, u := range append(us, met...) {
		if !seen[u.ID] && !u.Disabled {
			seen[u.ID] = true
			out = append(out, u)
		}
	}
	return out, nil
}

func sdkInvitable(c *call) (any, error) {
	us, err := c.invitables()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{c.u.ID: true}
	for _, u := range us {
		seen[u.ID] = true
	}
	front := []store.User{}
	for _, u := range c.targets("suggested_user_ids") {
		if !seen[u.ID] && !c.relation(u.ID).blocked() {
			seen[u.ID] = true
			front = append(front, u)
		}
	}
	return c.slice(c.sdkUsers(append(front, us...), nil)), nil
}

func sdkBlocked(c *call) (any, error) {
	us, err := c.s.Store.EdgeTargets(c.ctx, c.u.ID, store.EdgeBlock)
	if err != nil {
		return nil, err
	}
	out := []Obj{}
	for _, u := range us {
		out = append(out, Obj{"id": u.OculusID})
	}
	return c.slice(out), nil
}

func sdkAccounts(c *call) (any, error) {
	return c.slice([]Obj{{"account_type": "OCULUS", "user_id": c.u.OculusID}}), nil
}

var ageCategories = []string{"CH", "TN", "AD", "UNKNOWN"}

// sdkAgeReport stores what the app says about its own user's age group; it
// does not change the account.
func sdkAgeReport(c *call) (any, error) {
	if c.app == nil {
		return nil, errNoApp
	}
	v := strings.ToUpper(c.str("age_category"))
	if !contains(ageCategories, v) {
		return nil, bad("Unknown age_category")
	}
	_, err := c.s.Store.PutRecord(c.ctx, store.Record{ID: "age:" + c.u.ID + ":" + c.app.ID, Kind: "age_report", UserID: c.u.ID, Subject: c.app.ID, Status: v}, 0)
	return Obj{"success": true}, err
}

const nonceTTL = 10 * time.Minute

// sdkNonce lets a game prove its user's identity to the game's own backend,
// which checks it with user_nonce_validate.
func sdkNonce(c *call) (any, error) {
	app := ""
	if c.app != nil {
		app = c.app.ID
	}
	nonce := randomHex(32)
	_, err := c.s.Store.PutRecord(c.ctx, store.Record{ID: "nonce:" + hashText(nonce), Kind: "user_nonce", UserID: c.u.ID, Subject: app}, nonceTTL)
	return Obj{"nonce": nonce}, err
}

func sdkNonceValidate(c *call) (any, error) {
	r, err := c.s.Store.TakeRecord(c.ctx, "user_nonce", "nonce:"+hashText(c.str("nonce")))
	if errors.Is(err, store.ErrNotFound) {
		return Obj{"is_valid": false}, nil
	}
	if err != nil {
		return nil, err
	}
	t := c.target("user_id")
	return Obj{"is_valid": t != nil && t.ID == r.UserID}, nil
}

func hashText(s string) string {
	h := sha256.Sum256([]byte(s))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// secret returns a random key that is generated once per server.
func (s *Service) secret(ctx context.Context, purpose string) ([]byte, error) {
	r, err := s.Store.InitRecord(ctx, store.Record{ID: "secret:" + purpose, Kind: "server_secret", Data: map[string]any{"key": randomHex(32)}})
	if err != nil {
		return nil, err
	}
	k := scalar(r.Data["key"])
	if len(k) < 32 {
		return nil, errors.New("server secret is damaged")
	}
	return []byte(k), nil
}

// ---------- achievements ----------

var sdkNameRE = regexp.MustCompile(`^[^\x00-\x1f]{1,200}$`)

func sdkDefinitions(c *call) (any, error) {
	defs, err := c.s.Store.Achievements(c.ctx, c.app.ID, c.strs("api_names"))
	if err != nil {
		return nil, err
	}
	out := []Obj{}
	for _, d := range defs {
		out = append(out, Obj{"api_name": d.APIName, "achievement_type": d.Type, "target": strconv.FormatInt(d.Target, 10), "bitfield_length": d.BitfieldLength,
			"name": firstNonEmpty(d.Title, d.APIName), "title": d.Title, "description": d.Description, "image_url": d.ImageURL})
	}
	return c.slice(out), nil
}

func sdkProgress(c *call) (any, error) {
	if c.app == nil {
		return nil, errNoApp
	}
	ps, err := c.s.Store.AchievementProgress(c.ctx, c.app.ID, c.u.ID, c.strs("api_names"))
	if err != nil {
		return nil, err
	}
	out := []Obj{}
	for _, p := range ps {
		o := Obj{"api_name": p.APIName, "definition": Obj{"api_name": p.APIName}, "bitfield_progress": p.Bits, "count_progress": strconv.FormatInt(p.Count, 10), "is_unlocked": p.UnlockedAt != nil, "unlock_time": int64(0)}
		if p.UnlockedAt != nil {
			o["unlock_time"] = p.UnlockedAt.Unix()
		}
		out = append(out, o)
	}
	return c.slice(out), nil
}

func sdkAdvance(c *call) (any, error) {
	if c.app == nil {
		return nil, errNoApp
	}
	name, bits := c.str("api_name"), c.str("add_bits")
	if !sdkNameRE.MatchString(name) {
		return nil, bad("api_name is required")
	}
	var add uint64
	if s := c.str("add_count"); s != "" {
		var err error
		if add, err = strconv.ParseUint(s, 10, 63); err != nil {
			return nil, bad("add_count must be a positive number")
		}
	}
	if len(bits) > 4096 || strings.Trim(bits, "01") != "" {
		return nil, bad("add_bits must be a string of 0 and 1")
	}
	unlock := c.boolean(false, "force_unlock")
	if !unlock && add == 0 && bits == "" {
		return nil, bad("One of force_unlock, add_count and add_bits is required")
	}
	just, err := c.s.Store.AdvanceAchievement(c.ctx, c.app.ID, c.u.ID, name, unlock, int64(add), bits)
	return Obj{"api_name": name, "just_unlocked": just}, err
}

// ---------- leaderboards ----------

func (c *call) boardObj(l store.Leaderboard) Obj {
	return Obj{"id": l.ID, "api_name": l.APIName, "destination": func() any {
		if l.Destination == "" {
			return nil
		}
		return c.destination(l.AppID, l.Destination)
	}}
}

func sdkLeaderboards(c *call) (any, error) {
	ls, err := c.s.Store.Leaderboards(c.ctx, c.app.ID, c.str("api_name"))
	if err != nil {
		return nil, err
	}
	out := []Obj{}
	for _, l := range ls {
		out = append(out, c.boardObj(l))
	}
	return c.slice(out), nil
}

func (c *call) board() (store.Leaderboard, error) {
	if c.app == nil {
		return store.Leaderboard{}, errNoApp
	}
	name := c.str("api_name", "leaderboard_api_name")
	if !sdkNameRE.MatchString(name) {
		return store.Leaderboard{}, bad("api_name is required")
	}
	ls, err := c.s.Store.Leaderboards(c.ctx, c.app.ID, name)
	if err != nil {
		return store.Leaderboard{}, err
	}
	if len(ls) == 0 {
		return store.Leaderboard{APIName: name, AppID: c.app.ID}, nil // no scores yet
	}
	return ls[0], nil
}

func sdkEntries(c *call) (any, error) {
	l, err := c.board()
	if err != nil {
		return nil, err
	}
	return c.entries(l.ID, l.LowerIsBetter)
}

// entries lists scores. Ranks are positions within the requested filter.
func (c *call) entries(board string, lower bool) (any, error) {
	q := store.ScoreQuery{Board: board, LowerIsBetter: lower}
	switch f := c.str("filter"); f {
	case "", "NONE", "UNKNOWN":
	case "FRIENDS":
		us, err := c.mutuals(c.u.ID)
		if err != nil {
			return nil, err
		}
		q.Users = append(ids(us), c.u.ID)
	case "USER_IDS":
		q.Users = append([]string{}, ids(c.targets("user_ids"))...)
	default:
		return nil, bad("Unknown filter %q", clip(f, 40))
	}
	if c.err != nil {
		return nil, c.err
	}
	start := 0
	switch at := c.str("start_at"); at {
	case "", "TOP", "UNKNOWN":
	case "OFFSET":
		start = c.integer(0, "offset")
	case "CENTERED_ON_VIEWER", "CENTERED_ON_VIEWER_OR_TOP":
		rank, err := c.s.Store.RankOf(c.ctx, q, c.u.ID)
		if err != nil {
			return nil, err
		}
		if rank == 0 && at == "CENTERED_ON_VIEWER" {
			return list{[]Obj{}, 0, c.pages(0, 0, 0)}, nil
		}
		start = rank - 1 - c.limit()/2
	default:
		return nil, bad("Unknown start_at %q", clip(at, 40))
	}
	q.Offset, q.Limit = c.window(start)
	rows, total, err := c.s.Store.Scores(c.ctx, q)
	if err != nil {
		return nil, err
	}
	out := []Obj{}
	for _, r := range rows {
		o := Obj{"id": r.ID, "rank": r.Rank, "score": strconv.FormatInt(r.Score, 10), "display_score": strconv.FormatInt(r.Score, 10), "timestamp": r.UpdatedAt.Unix(),
			"extra_data_base64": r.ExtraData, "extra_data": r.ExtraData, "user": func() any { return c.sdkUserByUUID(r.UserID) }}
		if r.Metric != nil {
			o["supplementary_metric"] = Obj{"id": r.ID, "metric": *r.Metric}
		}
		out = append(out, o)
	}
	return list{out, total, c.pages(q.Offset, len(out), total)}, nil
}

func sdkSubmit(c *call) (any, error) {
	l, err := c.board()
	if err != nil {
		return nil, err
	}
	score, err := strconv.ParseInt(c.str("score"), 10, 64)
	if err != nil {
		return nil, bad("score must be a 64-bit integer")
	}
	var metric *int64
	if s := c.str("supplementary_metric"); s != "" {
		m, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return nil, bad("supplementary_metric must be a 64-bit integer")
		}
		metric = &m
	}
	extra := c.str("extra_data_base64")
	if b, err := base64.StdEncoding.DecodeString(extra); err != nil || len(b) > 2048 {
		return nil, bad("extra_data_base64 must be base64 of at most 2048 bytes")
	}
	if l.ID == "" {
		if l, err = c.s.Store.EnsureLeaderboard(c.ctx, l.AppID, l.APIName); err != nil {
			return nil, err
		}
	}
	did, changed, err := c.s.Store.SubmitScore(c.ctx, l, c.u.ID, score, metric, extra, c.boolean(false, "force_update"))
	if err != nil {
		return nil, err
	}
	return Obj{"success": true, "did_update": did, "updated_challenge_ids": append([]string{}, changed...)}, nil
}

// sdkReset clears a whole leaderboard. Meta allows it for app developers;
// here that is the server's administrators.
func sdkReset(c *call) (any, error) {
	if !c.u.IsAdmin {
		return nil, errDenied
	}
	l, err := c.board()
	if err != nil {
		return nil, err
	}
	return Obj{"success": true}, c.s.Store.ClearScores(c.ctx, l.ID)
}

// ---------- challenges ----------

func (c *call) challengeObj(ch store.Challenge) Obj {
	o := Obj{"id": ch.ID, "creation_type": ch.CreationType, "title": ch.Title, "description": ch.Description, "visibility": ch.Visibility,
		"start_date": ch.Start.Unix(), "end_date": int64(0), "leaderboard": c.boardObj(ch.Board)}
	if ch.End != nil {
		o["end_date"] = ch.End.Unix()
	}
	o["invited_users"] = func() any { return c.dataOf(c.s.Store.ChallengeUsers(c.ctx, ch.ID, "invited")) }
	o["participants"] = func() any { return c.dataOf(c.s.Store.ChallengeUsers(c.ctx, ch.ID, "joined")) }
	return o
}

// userData is a nested {"data":[users]} connection; the selection written for
// it applies to the users inside.
type userData []Obj

func (c *call) dataOf(us []store.User, err error) any { return userData(c.sdkUsers(us, err)) }

func (c *call) challenge() (store.Challenge, error) {
	return c.s.Store.ChallengeByID(c.ctx, c.id, c.u.ID)
}

func sdkChallenges(c *call) (any, error) {
	viewer := c.str("viewer_filter")
	switch viewer {
	case "", "ALL_VISIBLE", "PARTICIPATING", "INVITED", "PARTICIPATING_OR_INVITED":
	default:
		return nil, bad("Unknown viewer_filter")
	}
	chs, err := c.s.Store.Challenges(c.ctx, store.ChallengeQuery{App: c.app.ID, User: c.u.ID, Leaderboard: c.str("leaderboard_api_name"), Viewer: viewer,
		Past: c.boolean(false, "include_past_challenges"), Active: c.boolean(true, "include_active_challenges"), Future: c.boolean(false, "include_future_challenges")})
	if err != nil {
		return nil, err
	}
	out := []Obj{}
	for _, ch := range chs {
		out = append(out, c.challengeObj(ch))
	}
	return c.slice(out), nil
}

func (c *call) challengeOptions(ch *store.Challenge) error {
	if v := c.str("visibility"); v != "" {
		if v != "INVITE_ONLY" && v != "PUBLIC" && v != "PRIVATE" {
			return bad("Unknown visibility")
		}
		ch.Visibility = v
	}
	date := func(k string) (*time.Time, error) {
		s := c.str(k)
		if s == "" {
			return nil, nil
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 0 || n > 1<<40 {
			return nil, bad("%s must be a unix time", k)
		}
		t := time.Unix(n, 0)
		return &t, nil
	}
	start, err := date("start_date")
	if err != nil {
		return err
	}
	end, err := date("end_date")
	if err != nil {
		return err
	}
	if start != nil {
		ch.Start = *start
	}
	if end != nil {
		ch.End = end
	}
	if ch.End != nil && !ch.End.After(ch.Start) {
		return bad("end_date must be after start_date")
	}
	return nil
}

func sdkCreateChallenge(c *call) (any, error) {
	l, err := c.board()
	if err != nil {
		return nil, err
	}
	ch := store.Challenge{Creator: c.u.ID, CreationType: "USER_CREATED", Title: clip(c.str("title"), 200), Description: clip(c.str("description"), 2000), Visibility: "INVITE_ONLY", Start: time.Now()}
	if err := c.challengeOptions(&ch); err != nil {
		return nil, err
	}
	if l.ID == "" {
		if l, err = c.s.Store.EnsureLeaderboard(c.ctx, l.AppID, l.APIName); err != nil {
			return nil, err
		}
	}
	ch.LeaderboardID = l.ID
	if ch, err = c.s.Store.AddChallenge(c.ctx, ch); err != nil {
		return nil, err
	}
	return c.challengeObj(ch), nil
}

func (c *call) ownChallenge() (store.Challenge, error) {
	ch, err := c.challenge()
	if err == nil && ch.Creator != c.u.ID && !c.u.IsAdmin {
		err = errDenied
	}
	return ch, err
}

func sdkUpdateChallenge(c *call) (any, error) {
	ch, err := c.ownChallenge()
	if err != nil {
		return nil, err
	}
	if err := c.challengeOptions(&ch); err != nil {
		return nil, err
	}
	if err := c.s.Store.UpdateChallenge(c.ctx, ch); err != nil {
		return nil, err
	}
	return c.challengeObj(ch), nil
}

func sdkDeleteChallenge(c *call) (any, error) {
	if _, err := c.ownChallenge(); err != nil {
		return nil, err
	}
	return Obj{"success": true}, c.s.Store.DeleteChallenge(c.ctx, c.id)
}

// challengeState joins, leaves or declines. Public challenges are open;
// others need an invitation.
func challengeState(state string) sdkFunc {
	return func(c *call) (any, error) {
		ch, err := c.challenge()
		if err != nil {
			return nil, err
		}
		if state == "joined" && ch.End != nil && ch.End.Before(time.Now()) {
			return nil, bad("This challenge has ended")
		}
		if state == "joined" && ch.Visibility != "PUBLIC" && ch.State == "" && ch.Creator != c.u.ID {
			return nil, errDenied
		}
		o := c.challengeObj(ch)
		if state == "declined" && ch.State != "invited" {
			return o, nil
		}
		return o, c.s.Store.SetChallengeState(c.ctx, ch.ID, c.u.ID, state)
	}
}

func sdkChallengeInvite(c *call) (any, error) {
	ch, err := c.challenge()
	if err != nil {
		return nil, err
	}
	if ch.Creator != c.u.ID && (ch.Visibility == "PRIVATE" || ch.State != "joined") {
		return nil, errDenied
	}
	for _, t := range c.targets("invitees", "user_ids") {
		if t.ID == c.u.ID || c.relation(t.ID).blocked() {
			continue
		}
		if err := c.s.Store.SetChallengeState(c.ctx, ch.ID, t.ID, "invited"); err != nil {
			return nil, err
		}
	}
	return c.challengeObj(ch), nil
}

func sdkChallengeEntries(c *call) (any, error) {
	ch, err := c.challenge()
	if err != nil {
		return nil, err
	}
	return c.entries(ch.ID, ch.Board.LowerIsBetter)
}

// ---------- group presence ----------

func (c *call) destination(app, name string) any {
	if name == "" {
		return nil
	}
	d := store.Destination{AppID: app, APIName: name, DisplayName: name}
	if ds, err := c.s.Store.Destinations(c.ctx, app, name); c.ok(err) && len(ds) > 0 {
		d = ds[0]
	}
	return c.destinationObj(d)
}

func (c *call) destinationObj(d store.Destination) Obj {
	q := url.Values{"app_id": {d.AppID}, "destination": {d.APIName}}
	return Obj{"api_name": d.APIName, "display_name": firstNonEmpty(d.DisplayName, d.APIName), "deeplink_message": d.DeeplinkMessage, "shareable_uri": c.s.link("/launch", q)}
}

func sdkDestinations(c *call) (any, error) {
	ds, err := c.s.Store.Destinations(c.ctx, c.app.ID, "")
	if err != nil {
		return nil, err
	}
	out := []Obj{}
	for _, d := range ds {
		out = append(out, c.destinationObj(d))
	}
	return c.slice(out), nil
}

func (c *call) inviteObj(r store.Record) Obj {
	return Obj{"id": r.ID, "is_active": r.Status == "SENT", "lobby_session_id": scalar(r.Data["lobby"]), "match_session_id": scalar(r.Data["match"]),
		"destination": func() any { return c.destination(scalar(r.Data["app_id"]), scalar(r.Data["destination"])) },
		"recipient":   func() any { return c.sdkUserByUUID(r.Subject) }}
}

func sdkSentInvites(c *call) (any, error) {
	if c.app == nil {
		return nil, errNoApp
	}
	rs, err := c.s.Store.Records(c.ctx, "invite", c.u.ID, "", maxPage)
	if err != nil {
		return nil, err
	}
	out := []Obj{}
	for _, r := range rs {
		if scalar(r.Data["app_id"]) == c.app.ID {
			out = append(out, c.inviteObj(r))
		}
	}
	return c.slice(out), nil
}

// sdkSendInvites invites friends or recently met people to the caller's
// current destination in this app.
func sdkSendInvites(c *call) (any, error) {
	if c.app == nil {
		return nil, errNoApp
	}
	p, err := c.s.Store.PresenceOf(c.ctx, c.u.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if !p.Online() || p.AppID != c.app.ID || !p.Joinable {
		return nil, bad("Group presence must be set and joinable before inviting")
	}
	can, err := c.invitables()
	if err != nil {
		return nil, err
	}
	allowed := ids(can)
	to := []store.User{}
	for _, t := range c.targets("recipient_ids", "user_ids") {
		if contains(allowed, t.ID) && len(to) < 50 {
			to = append(to, t)
		}
	}
	link, _ := json.Marshal(map[string]string{"destination": p.Destination, "lobby_session_id": p.Lobby, "match_session_id": p.Match, "deeplink_message": p.Deeplink})
	invites := []Obj{}
	if len(to) > 0 {
		l, ok := c.put("group_launch", c.u.ID, c.app.ID, "", map[string]any{"destination": p.Destination, "deeplink": string(link), "invited": ids(to)})
		if !ok {
			return nil, c.err
		}
		for _, t := range to {
			r, ok := c.put("invite", c.u.ID, t.ID, "SENT", map[string]any{"launch_id": l.ID, "app_id": c.app.ID, "destination": p.Destination, "lobby": p.Lobby, "match": p.Match})
			if !ok {
				return nil, c.err
			}
			invites = append(invites, c.inviteObj(r))
		}
	}
	return Obj{"invites": userData(invites)}, nil
}

// sdkTriggerNotification delivers an app-defined notification. The text lives
// in Meta's developer dashboard, so recipients see who sent it and from where.
func sdkTriggerNotification(c *call) (any, error) {
	if c.app == nil {
		return nil, errNoApp
	}
	can, err := c.invitables()
	if err != nil {
		return nil, err
	}
	allowed := append(ids(can), c.u.ID)
	n := 0
	for _, t := range c.targets("recipient_ids", "user_ids") {
		has, err := c.s.Store.UserHasEntitlement(c.ctx, t.ID, c.app.ID)
		if err != nil {
			return nil, err
		}
		if !has || !contains(allowed, t.ID) || n >= 50 {
			continue
		}
		if n++; !c.s.Notify(c.ctx, t.ID, "APP_TRIGGERED", c.app.DisplayName, c.u.DisplayName+" sent you a notification", "", map[string]any{"app_id": c.app.ID, "template": clip(c.id, 200)}) {
			return nil, errors.New("notification could not be stored")
		}
	}
	return Obj{"success": n > 0}, nil
}

// Notify queues a notification for the headset's next poll.
func (s *Service) Notify(ctx context.Context, user, kind, title, message, deeplink string, extra map[string]any) bool {
	d := map[string]any{"title": clip(title, 200), "message": clip(message, 1000), "deeplink": deeplink}
	for k, v := range extra {
		d[k] = v
	}
	_, err := s.Store.PutRecord(ctx, store.Record{Kind: "notification", UserID: user, Subject: kind, Status: "PENDING", Data: d}, 30*24*time.Hour)
	if err != nil {
		s.Log.Error("notification not stored", "err", err)
	}
	return err == nil
}

// ---------- in-app products ----------

// Products are defined and granted by the administrator. Nothing is sold
// here, so every offer is shown with a price of zero.
func sdkProducts(c *call) (any, error) {
	ps, err := c.s.Store.Products(c.ctx, c.app.ID, splitList(c.args["skus"]))
	if err != nil {
		return nil, err
	}
	out := []Obj{}
	for _, p := range ps {
		price := Obj{"currency": "USD", "amount_in_hundredths": 0, "formatted": "$0.00"}
		out = append(out, Obj{"sku": p.SKU, "type": p.Type, "short_description": p.Description, "icon_url": p.IconURL, "cover_url": p.IconURL,
			"current_offer": Obj{"name": p.Name, "description": p.Description, "price": price}, "name": p.Name, "description": p.Description, "content_rating": nil, "billing_plans": nil})
	}
	return c.slice(out), nil
}

// splitList accepts ["a","b"] and a,b.
func splitList(v any) []string {
	if l, ok := v.([]any); ok {
		return objStrings2(map[string]any{"v": l}, "v")
	}
	out := []string{}
	for _, s := range strings.Split(scalar(v), ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func purchaseObj(p store.Purchase) Obj {
	o := Obj{"id": p.ID, "sku": p.SKU, "type": p.Type, "grant_time": p.GrantedAt.Unix(), "expiration_time": int64(0), "developer_payload": "", "reporting_id": p.ID, "item": Obj{"sku": p.SKU, "iap_type": p.Type}}
	if p.ExpiresAt != nil {
		o["expiration_time"] = p.ExpiresAt.Unix()
	}
	return o
}

func sdkPurchases(c *call) (any, error) {
	ps, err := c.s.Store.Purchases(c.ctx, c.app.ID, c.u.ID)
	if err != nil {
		return nil, err
	}
	out := []Obj{}
	for _, p := range ps {
		out = append(out, purchaseObj(p))
	}
	return c.slice(out), nil
}

func sdkConsume(c *call) (any, error) {
	sku := c.str("sku")
	if sku == "" {
		return nil, bad("sku is required")
	}
	return Obj{"success": true}, c.s.Store.ConsumePurchase(c.ctx, c.app.ID, sku, c.u.ID)
}

// ---------- objects ----------

func sdkObject(c *call) (any, error) {
	app := func(a store.App) Obj {
		can := c.entitled(a.ID)
		return Obj{"id": a.ID, "display_name": a.DisplayName, "canonical_name": a.PackageName, "package_name": a.PackageName, "description": a.Description,
			"can_viewer_rate_and_review": can, "can_viewer_be_prompted_to_rate_and_review": can}
	}
	if c.id == "application" {
		if c.app == nil {
			return nil, errNoApp
		}
		return app(*c.app), nil
	}
	st := c.s.Store
	if u, err := st.UserByOculusID(c.ctx, c.id); err == nil && !u.Disabled {
		return c.sdkUser(u), nil
	}
	if a, err := st.AppByID(c.ctx, c.id); err == nil && c.visible(a) {
		return app(a), nil
	}
	if ch, err := c.challenge(); err == nil {
		return c.challengeObj(ch), nil
	}
	if l, err := st.LeaderboardByID(c.ctx, c.id); err == nil {
		return c.boardObj(l), nil
	}
	if r, err := st.RecordByID(c.ctx, "invite", c.id); err == nil && (r.UserID == c.u.ID || r.Subject == c.u.ID) {
		return c.inviteObj(r), nil
	}
	return nil, errNotFound
}

// ---------- parties ----------

func (c *call) sdkParty(u store.User) any {
	p, err := c.s.Store.CurrentParty(c.ctx, u.ID)
	if !c.ok(err) {
		return nil
	}
	return c.partyFields(p)
}

func (c *call) partyFields(p store.Party) Obj {
	return Obj{"id": p.ID, "room": nil,
		"leader": func() any { return c.sdkUserByUUID(p.Leader) }, "owner": func() any { return c.sdkUserByUUID(p.Leader) },
		"users":         func() any { return c.dataOf(c.s.Store.PartyUsers(c.ctx, p.ID, "joined")) },
		"invited_users": func() any { return c.dataOf(c.s.Store.PartyUsers(c.ctx, p.ID, "invited")) }}
}

func sdkPartyCreate(c *call) (any, error) {
	p, err := c.s.NewParty(c.ctx, c.u.ID)
	if err != nil {
		return nil, err
	}
	return c.partyFields(p), nil
}

// NewParty puts the user into a fresh party of their own.
func (s *Service) NewParty(ctx context.Context, user string) (store.Party, error) {
	g, err := s.Store.CreateGroup(ctx, store.Group{Creator: user}, nil)
	if err != nil {
		return store.Party{}, err
	}
	p, err := s.Store.EnsureParty(ctx, g.ID, user)
	if err != nil {
		return p, err
	}
	return p, s.Store.JoinParty(ctx, p.ID, user)
}

// sdkPartyGather asks everyone in the caller's party to open an app.
func sdkPartyGather(c *call) (any, error) {
	p, err := c.s.Store.CurrentParty(c.ctx, c.u.ID)
	if err != nil {
		return nil, err
	}
	if p.ID != c.str("party_id") {
		return nil, errDenied
	}
	a, err := c.s.Store.AppByID(c.ctx, c.str("application_id", "app_id"))
	if err != nil {
		return nil, err
	}
	us, err := c.s.Store.PartyUsers(c.ctx, p.ID, "joined")
	if err != nil {
		return nil, err
	}
	c.createLaunch(c.u, a.ID, "", p.GroupID, us)
	return Obj{"success": true}, nil
}

// ---------- developer test users ----------

const maxTestUsers = 20

// sdkTestUser creates throwaway accounts for the calling developer. It is
// only available while the server lets anyone register.
func sdkTestUser(c *call) (any, error) {
	if !c.s.OpenRegistration {
		return nil, &apiError{http.StatusForbidden, 200, "Test users need open registration"}
	}
	n, err := c.s.Store.Records(c.ctx, "test_user", c.u.ID, "", maxTestUsers)
	if err != nil {
		return nil, err
	}
	friends := strings.HasSuffix(c.path, "make_friends")
	want := 1
	if friends {
		want = 2
	}
	if len(n)+want > maxTestUsers {
		return nil, bad("At most %d test users per developer", maxTestUsers)
	}
	pw := c.str("password")
	if pw == "" {
		pw = randomHex(12)
	}
	mk := func() (store.User, string, error) {
		name := "test_" + randomHex(6)
		u, tok, err := c.s.Auth.Register(c.ctx, name+"@test.invalid", name, name, pw)
		if err == nil {
			c.put("test_user", c.u.ID, u.ID, "ACTIVE", nil)
		}
		return u, tok, err
	}
	u, tok, err := mk()
	if err != nil {
		return nil, bad("%v", err)
	}
	o := Obj{"user_id": u.OculusID, "user_alias": u.Username, "user_access_token": tok, "access_token": tok, "app_access_array": []any{}, "fb_app_access_array": []any{}, "friend_app_access_array": []any{}}
	if friends {
		f, ftok, err := mk()
		if err != nil {
			return nil, bad("%v", err)
		}
		for _, e := range [][2]string{{u.ID, f.ID}, {f.ID, u.ID}} {
			if err := c.s.Store.AddEdge(c.ctx, e[0], e[1], store.EdgeFollow); err != nil {
				return nil, err
			}
		}
		o["friend_user_id"], o["friend_user_alias"], o["friend_access_token"] = f.OculusID, f.Username, ftok
	}
	return o, c.err
}
