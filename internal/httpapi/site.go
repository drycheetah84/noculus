package httpapi

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"

	"github.com/quest-private/meta-backend/internal/store"
)

// The website: store, library, headsets and, for administrators, the
// catalogue. One page that talks to /web/. The browser holds its session in a
// cookie that scripts can't read; it only counts together with the header
// webHeader, which other websites can't send.

//go:embed site
var siteFiles embed.FS

const (
	webCookie = "noculus"
	webHeader = "X-Noculus"
	webKind   = "web" // sessions of the website; only these can administer it
)

func (s *Server) siteRoutes(mux *http.ServeMux) {
	for _, p := range []string{"/{$}", "/store/{id}", "/library", "/headsets", "/signin", "/people", "/people/{name}", "/chats", "/chats/{id}", "/photos", "/notifications", "/settings", "/images", "/rules", "/reset",
		"/developer", "/developer/{id}", "/developer/{id}/{part}", "/manage", "/manage/{part}"} {
		mux.HandleFunc("GET "+p, s.handleSitePage)
	}
	for _, p := range []string{"/favicon.ico", "/apple-touch-icon.png", "/apple-touch-icon-precomposed.png"} { // asked for without looking at the page
		mux.HandleFunc("GET "+p, func(w http.ResponseWriter, r *http.Request) {
			r.SetPathValue("file", "icon.png")
			s.handleSiteFile(w, r)
		})
	}
	mux.HandleFunc("GET /site/{file}", s.handleSiteFile)
	mux.HandleFunc("GET /site/{version}/{file}", s.handleSiteFile)
	mux.HandleFunc("GET /patches.json", s.handlePatches)
	mux.HandleFunc("GET /downloads/{file}", s.handleDownload)
	mux.HandleFunc("GET /images/{sha}", s.handleSiteImage)

	mux.HandleFunc("GET /web/me", s.webMe)
	mux.HandleFunc("POST /web/session", s.webSignIn)
	mux.HandleFunc("DELETE /web/session", s.webSignOut)
	mux.HandleFunc("POST /web/account", s.webRegister)
	mux.HandleFunc("GET /web/apps", s.webApps)
	mux.HandleFunc("GET /web/apps/{id}", s.webApp)
	mux.HandleFunc("POST /web/apps/{id}/claim", s.webClaim)
	mux.HandleFunc("GET /web/library", s.webLibrary)
	mux.HandleFunc("GET /web/headsets", s.webHeadsets)
	s.siteAdminRoutes(mux)
	s.sitePeopleRoutes(mux)
	s.siteDevRoutes(mux)
	s.siteManageRoutes(mux)
}

func (s *Server) secureSite(r *http.Request) bool {
	return r.TLS != nil || strings.HasPrefix(s.Cfg.PublicBaseURL, "https://")
}

func (s *Server) handleSitePage(w http.ResponseWriter, r *http.Request) {
	b, err := siteFiles.ReadFile("site/index.html")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	pictures := "'self' https:"
	if !s.secureSite(r) {
		pictures += " http:"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; connect-src 'self'; img-src "+pictures+
		"; media-src "+pictures+"; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	page := strings.Replace(versioned(string(b)), "</head>", s.preview(r)+"</head>", 1)
	_, _ = w.Write([]byte(page))
}

// preview is what Discord and others show for a link. They don't run scripts,
// so it is part of the page. Only apps that everybody can see have their own.
func (s *Server) preview(r *http.Request) string {
	title, text, image, wide := "Noculus", "A private server for Quest headsets. Not run by or connected to Meta.", s.Cfg.PublicBaseURL+"/site/icon.png", false
	if id, ok := strings.CutPrefix(r.URL.Path, "/store/"); ok {
		if a, err := s.Store.AppByID(r.Context(), id); err == nil && a.Published && appMeta(a)["system_update"] != true {
			title, text = a.DisplayName+" on Noculus", asStringAny(webCard(a, false)["short"])
			for _, u := range []string{a.IconURL, a.HeroURL} { // the wide one if there is one
				if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
					image, wide = u, u == a.HeroURL
				}
			}
		}
	}
	card := "summary"
	if wide {
		card = "summary_large_image"
	}
	var b strings.Builder
	for _, m := range [][2]string{{"og:site_name", "Noculus"}, {"og:type", "website"}, {"og:title", title}, {"og:description", text}, {"og:url", s.Cfg.PublicBaseURL + r.URL.Path}, {"og:image", image}} {
		fmt.Fprintf(&b, "<meta property=\"%s\" content=\"%s\">\n", m[0], html.EscapeString(m[1]))
	}
	fmt.Fprintf(&b, "<meta name=\"description\" content=\"%s\">\n<meta name=\"twitter:card\" content=\"%s\">\n<meta name=\"theme-color\" content=\"#0064e0\">\n", html.EscapeString(text), card)
	return b.String()
}

// siteVersion is part of the address of every file of the website and changes
// with their content. Proxies such as Cloudflare let browsers keep scripts for
// hours whatever the server says, so a new release needs new addresses.
var siteVersion = sync.OnceValue(func() string {
	h := sha256.New()
	_ = fs.WalkDir(siteFiles, "site", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := siteFiles.ReadFile(name)
		fmt.Fprintf(h, "%s %d\n", name, len(b))
		h.Write(b)
		return err
	})
	return hex.EncodeToString(h.Sum(nil))[:12]
})

func versioned(page string) string {
	return strings.ReplaceAll(page, `="/site/`, `="/site/`+siteVersion()+"/")
}

func (s *Server) handleSiteFile(w http.ResponseWriter, r *http.Request) {
	if v := r.PathValue("version"); v != "" && v != siteVersion() {
		w.Header().Set("Cache-Control", "no-store")
		writeAPIError(w, http.StatusNotFound, "not found", "NotFound", 404)
		return
	}
	name := r.PathValue("file")
	typ := map[string]string{".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".woff2": "font/woff2", ".svg": "image/svg+xml", ".png": "image/png", ".txt": "text/plain; charset=utf-8"}[path.Ext(name)]
	b, err := siteFiles.ReadFile("site/" + name)
	if err != nil || typ == "" {
		writeAPIError(w, http.StatusNotFound, "not found", "NotFound", 404)
		return
	}
	tag := `"` + hexHash(string(b))[:24] + `"`
	w.Header().Set("Content-Type", typ)
	w.Header().Set("Cache-Control", "no-cache") // asked again each time, sent again only when changed
	if r.PathValue("version") != "" {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	w.Header().Set("ETag", tag)
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(b)
}

// ---------- session ----------

// webToken is the session of the website, "" for requests that another site
// may have caused.
func webToken(r *http.Request) string {
	if r.Header.Get(webHeader) == "" {
		return ""
	}
	c, err := r.Cookie(webCookie)
	if err != nil {
		return ""
	}
	return c.Value
}

func (s *Server) setWebCookie(w http.ResponseWriter, r *http.Request, token string, age int) {
	http.SetCookie(w, &http.Cookie{Name: webCookie, Value: token, Path: "/", MaxAge: age, HttpOnly: true, Secure: s.secureSite(r), SameSite: http.SameSiteLaxMode})
}

// phoneToken is the session of the phone app. It comes in a header that
// browsers never add by themselves.
func phoneToken(r *http.Request) string { return extractBearerToken(r.Header.Get("Authorization")) }

// person is who asks, from the website or the phone app, or nil. The developer
// portal and administration use webUser, which knows the website only.
func (s *Server) person(r *http.Request) *store.User {
	t := phoneToken(r)
	if t == "" {
		return s.webUser(r)
	}
	p, err := s.Auth.Resolve(r.Context(), t)
	if err != nil || p.Kind != "user" {
		return nil
	}
	return p.User
}

// personAuth refuses requests without a person.
func (s *Server) personAuth(w http.ResponseWriter, r *http.Request) *store.User {
	u := s.person(r)
	if u == nil {
		writeAPIError(w, http.StatusUnauthorized, "Sign in first.", "Unauthorized", 401)
	}
	return u
}

func personToken(r *http.Request) string {
	if t := phoneToken(r); t != "" {
		return t
	}
	return webToken(r)
}

// webUser is the person signed in to the website, or nil.
func (s *Server) webUser(r *http.Request) *store.User {
	t := webToken(r)
	if t == "" {
		return nil
	}
	p, err := s.Auth.Resolve(r.Context(), t)
	if err != nil || p.Kind != webKind {
		return nil
	}
	return p.User
}

// webAuth refuses requests without a signed-in person.
func (s *Server) webAuth(w http.ResponseWriter, r *http.Request) *store.User {
	u := s.webUser(r)
	if u == nil {
		writeAPIError(w, http.StatusUnauthorized, "Sign in first.", "Unauthorized", 401)
	}
	return u
}

func (s *Server) webMe(w http.ResponseWriter, r *http.Request) {
	reg := "closed"
	if s.Cfg.RegistrationOpen {
		reg = "open"
	}
	out := map[string]any{"registration": reg, "user": nil}
	if u := s.person(r); u != nil {
		out["user"] = publicUser(*u)
	}
	writeJSON(w, http.StatusOK, out)
}

// startWeb signs the browser in.
func (s *Server) startWeb(w http.ResponseWriter, r *http.Request, u store.User) {
	token, err := s.Auth.IssueUserToken(r.Context(), u.ID, "", webKind, s.Cfg.SessionTTL)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.setWebCookie(w, r, token, int(s.Cfg.SessionTTL.Seconds()))
	writeJSON(w, http.StatusOK, map[string]any{"user": publicUser(u)})
}

// fromSite refuses sign-ins that another website submits.
func fromSite(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get(webHeader) != "" {
		return true
	}
	writeAPIError(w, http.StatusForbidden, "use the website for this", "Forbidden", 403)
	return false
}

func (s *Server) webSignIn(w http.ResponseWriter, r *http.Request) {
	var req struct{ Login, Password string }
	if !fromSite(w, r) {
		return
	}
	if err := decodeJSONBody(r, &req, 1<<16); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	u, token, ok := s.login(w, r, req.Login, req.Password)
	if !ok {
		return
	}
	_ = s.Auth.Logout(r.Context(), token) // replaced by the website's own session
	s.startWeb(w, r, u)
}

func (s *Server) webRegister(w http.ResponseWriter, r *http.Request) {
	var req deviceApproval
	if !fromSite(w, r) {
		return
	}
	if err := decodeJSONBody(r, &req, 1<<16); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	if u, err := s.registerForDevice(w, r, req); err == nil {
		s.startWeb(w, r, u)
	}
}

func (s *Server) webSignOut(w http.ResponseWriter, r *http.Request) {
	if t := webToken(r); t != "" {
		_ = s.Auth.Logout(r.Context(), t)
		s.setWebCookie(w, r, "", -1)
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// ---------- store ----------

type ownedApps map[string]bool

func (s *Server) owned(r *http.Request, u *store.User) (ownedApps, error) {
	out := ownedApps{}
	if u == nil {
		return out, nil
	}
	es, err := s.Store.ListEntitlements(r.Context(), u.ID)
	for _, e := range es {
		out[e.AppID] = true
	}
	return out, err
}

func appMeta(a store.App) map[string]any {
	m := map[string]any{}
	_ = json.Unmarshal(a.Metadata, &m)
	return m
}

// webCard is an app as the lists show it. "state" is what the viewer can do:
// owned, get, soon or ask (the administrator hands it out).
func webCard(a store.App, owned bool) map[string]any {
	m, state := appMeta(a), "ask"
	switch {
	case owned:
		state = "owned"
	case m["coming_soon"] == true:
		state = "soon"
	case m["free"] == true:
		state = "get"
	}
	short := asStringAny(m["short_description"])
	if short == "" {
		short, _, _ = strings.Cut(a.Description, "\n")
	}
	return map[string]any{"id": a.ID, "name": a.DisplayName, "developer": a.DeveloperName, "category": a.Category, "short": clip(short, 200), "icon": a.IconURL, "hero": a.HeroURL,
		"version": a.Version, "state": state, "early_access": m["early_access"] == true, "added": a.CreatedAt, "installable": a.LatestBinaryID != ""}
}

// rated adds the number of ratings and their average to a card.
func rated(card map[string]any, t store.RatingTotal) map[string]any {
	card["ratings"], card["rating"] = t.Count, t.Average
	return card
}

func (s *Server) webApps(w http.ResponseWriter, r *http.Request) {
	apps, err := s.Store.ListApps(r.Context(), true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	own, err := s.owned(r, s.person(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	stars, err := s.Store.RatingTotals(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := []map[string]any{}
	for _, a := range apps {
		if appMeta(a)["system_update"] == true {
			continue // parts of the system, not something to browse
		}
		out = append(out, rated(webCard(a, own[a.ID]), stars[a.ID]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": out})
}

func (s *Server) webApp(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), s.person(r)
	a, err := s.Store.AppByID(ctx, r.PathValue("id"))
	own := false
	if err == nil && u != nil {
		own, err = s.Store.UserHasEntitlement(ctx, u.ID, a.ID)
	}
	open := []store.ReleaseChannel{}
	if err == nil && !own { // public test channels work before the app is in the Store
		open, err = s.webOpenChannels(ctx, a, u)
	}
	if err == nil && !a.Published && !own && len(open) == 0 && (u == nil || !u.IsAdmin) {
		err = store.ErrNotFound
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	m, out := appMeta(a), webCard(a, own)
	out["channel"], out["channels"] = store.Live, channelNames(open)
	if !own && !a.Published && len(open) > 0 {
		out["state"] = "test"
	}
	out["description"], out["package"], out["updated"] = a.Description, a.PackageName, a.UpdatedAt
	for _, k := range []string{"screenshots", "trailer_url", "website_url", "support_url", "privacy_policy_url", "terms_url"} {
		out[k] = m[k]
	}
	bin := a.LatestBinaryID
	if own {
		on, err := s.webChannels(ctx, a, u.ID, out)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		bin = on.LatestBinaryID
	} else if u != nil {
		asked, err := s.Store.Records(ctx, "app_request", u.ID, a.ID, 1)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		out["asked"] = len(asked) > 0
	}
	if b, err := s.Store.BinaryByID(ctx, bin); err == nil {
		out["size"], out["updated"] = b.Size, b.CreatedAt
		if own {
			out["download"] = "/binaries/download/" + b.ID
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	rs, err := s.Store.Records(ctx, "app_review", "", a.ID, 200)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reviews, sum, names, scores := []map[string]any{}, 0, map[string]string{}, [5]int{}
	for _, v := range rs {
		score := reviewScore(v.Data["score"])
		sum += score
		if score >= 1 && score <= 5 {
			scores[score-1]++
		}
		title, text := asStringAny(v.Data["title"]), asStringAny(v.Data["description"])
		if u != nil && v.UserID == u.ID {
			out["my_review"] = map[string]any{"score": score, "title": title, "text": text}
		}
		if title == "" && text == "" || len(reviews) >= 30 {
			continue
		}
		if _, ok := names[v.UserID]; !ok {
			names[v.UserID] = s.userName(ctx, v.UserID)
		}
		reviews = append(reviews, map[string]any{"score": score, "title": title, "text": text, "by": names[v.UserID], "date": v.UpdatedAt, "reply": v.Data["reply"]})
	}
	out["reviews"], out["ratings"], out["scores"] = reviews, len(rs), scores
	if len(rs) > 0 {
		out["rating"] = float64(sum) / float64(len(rs))
	}
	writeJSON(w, http.StatusOK, out)
}

func channelNames(cs []store.ReleaseChannel) []string {
	out := []string{}
	for _, c := range cs {
		if c.BinaryID != "" {
			out = append(out, c.Name)
		}
	}
	return out
}

// webChannels adds the channels that an owner of the app can pick and returns
// the app as they get it.
func (s *Server) webChannels(ctx context.Context, a store.App, user string, out map[string]any) (store.App, error) {
	cs, err := s.Store.UsableChannels(ctx, a.ID, user)
	if err != nil {
		return a, err
	}
	name, err := s.Store.ChannelOf(ctx, a.ID, user)
	if err != nil {
		return a, err
	}
	out["channel"], out["channels"] = name, channelNames(cs)
	on, err := s.Store.AppOnChannel(ctx, a, name)
	out["version"], out["installable"] = on.Version, on.LatestBinaryID != ""
	return on, err
}

// webOpenChannels lists what somebody without the app may test.
func (s *Server) webOpenChannels(ctx context.Context, a store.App, u *store.User) ([]store.ReleaseChannel, error) {
	user := ""
	if u != nil {
		user = u.ID
	}
	cs, err := s.Store.UsableChannels(ctx, a.ID, user)
	out := []store.ReleaseChannel{}
	for _, c := range cs {
		if c.BinaryID != "" {
			out = append(out, c)
		}
	}
	return out, err
}

func reviewScore(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case string:
		i, _ := strconv.Atoi(n)
		return i
	}
	return 0
}

func (s *Server) userName(ctx context.Context, id string) string {
	u, err := s.Store.UserByID(ctx, id)
	if err != nil {
		return "Former member"
	}
	if u.DisplayName != "" {
		return u.DisplayName
	}
	return u.Username
}

// webClaim adds a free app to the library, with the rules of the headset's
// Store (graphapi acquire).
func (s *Server) webClaim(w http.ResponseWriter, r *http.Request) {
	u := s.personAuth(w, r)
	if u == nil {
		return
	}
	ctx := r.Context()
	a, err := s.Store.AppByID(ctx, r.PathValue("id"))
	own := false
	if err == nil {
		own, err = s.Store.UserHasEntitlement(ctx, u.ID, a.ID)
	}
	if err == nil && !own {
		switch {
		case !a.Published:
			err = store.ErrNotFound
		case webCard(a, false)["state"] != "get":
			writeAPIError(w, http.StatusForbidden, "This app isn't free to take. Ask your admin for it.", "Forbidden", 403)
			return
		default:
			err = s.Store.GrantEntitlement(ctx, u.ID, a.ID, "store_free")
		}
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) webLibrary(w http.ResponseWriter, r *http.Request) {
	u := s.personAuth(w, r)
	if u == nil {
		return
	}
	es, err := s.Store.ListEntitlements(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	stars, err := s.Store.RatingTotals(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := []map[string]any{}
	for _, e := range es {
		if appMeta(e.App)["system_update"] != true {
			out = append(out, rated(webCard(e.App, true), stars[e.App.ID]))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": out})
}

// webHeadsets lists the user's headsets and what was sent to them lately.
func (s *Server) webHeadsets(w http.ResponseWriter, r *http.Request) {
	u := s.personAuth(w, r)
	if u == nil {
		return
	}
	ctx := r.Context()
	ds, err := s.Store.UserDevices(ctx, u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := []map[string]any{}
	for _, d := range ds {
		rs, err := s.Store.Records(ctx, "remote_op", u.ID, d.ID, 10)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		ops := []map[string]any{}
		for _, o := range rs {
			name := "an app"
			if a, err := s.Store.AppByID(ctx, asStringAny(o.Data["app_id"])); err == nil {
				name = a.DisplayName
			}
			ops = append(ops, map[string]any{"app": name, "operation": o.Data["operation_type"], "status": o.Status, "at": o.CreatedAt})
		}
		tail := d.Serial
		if len(tail) > 4 {
			tail = tail[len(tail)-4:]
		}
		out = append(out, map[string]any{"id": d.ID, "model": store.ModelName(d.Model), "serial_end": tail, "last_seen": d.LastSeenAt, "operations": ops})
	}
	writeJSON(w, http.StatusOK, map[string]any{"headsets": out})
}
