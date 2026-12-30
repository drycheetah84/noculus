package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/graphapi"
	"github.com/quest-private/meta-backend/internal/store"
)

// The developer portal: everybody can make apps, test them with others through
// release channels and send them to review. Administrators of the server act as
// owners of every app and decide what gets into the Store.

const (
	maxDevApps  = 20 // per person
	maxChannels = 20 // per app
	maxAppFiles = 40 // per build
)

var (
	packageName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)
	channelName = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_-]{0,29}$`)
	fileName    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._ -]{0,199}$`)
	teamRanks   = map[string]int{"developer": 1, "admin": 2, "owner": 3}
)

type devCall struct {
	w    http.ResponseWriter
	r    *http.Request
	u    store.User
	a    store.App
	role string
}

// devFunc lets the team of app {id} through whose role is at least the given one.
func (s *Server) devFunc(role string, f func(ctx context.Context, c devCall) (any, error)) http.HandlerFunc {
	return s.webFunc(func(w http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		ctx := r.Context()
		a, err := s.Store.AppByID(ctx, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		have, err := s.Store.TeamRole(ctx, a.ID, u.ID)
		if err != nil {
			return nil, err
		}
		if u.IsAdmin {
			have = "owner"
		}
		// Updates of system apps reach every headset at once.
		if have == "" || appMeta(a)["system_update"] == true && !u.IsAdmin {
			return nil, store.ErrNotFound
		}
		if teamRanks[have] < teamRanks[role] {
			return nil, graphapi.UserError("Ask an owner or admin of the team to do this.")
		}
		return f(ctx, devCall{w, r, u, a, have})
	})
}

func (s *Server) siteDevRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /web/dev/apps", s.webFunc(s.devApps))
	mux.HandleFunc("POST /web/dev/apps", s.webFunc(s.devCreate))
	mux.HandleFunc("POST /web/dev/images", s.webFunc(s.devImage))
	// An APK is enough to make an app, or to release a new version of one.
	mux.HandleFunc("POST /web/dev/apk", s.webFunc(func(w http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		return s.takeAPK(w, r, u, "", store.Live)
	}))
	on := func(method, path, role string, f func(ctx context.Context, c devCall) (any, error)) {
		mux.HandleFunc(method+" /web/dev/apps/{id}"+path, s.devFunc(role, f))
	}
	on("GET", "", "developer", s.devApp)
	on("PATCH", "", "admin", s.devPage)
	on("DELETE", "", "owner", s.devDelete)
	on("POST", "/submit", "admin", s.devSubmit)
	on("DELETE", "/submit", "admin", s.devWithdraw)
	on("GET", "/stats", "developer", s.devStats)

	on("POST", "/builds", "developer", s.devUpload)
	on("DELETE", "/builds/{build}", "admin", s.devDeleteBuild)
	on("POST", "/builds/{build}/files", "developer", s.devAddFile)

	on("POST", "/channels", "admin", s.devAddChannel)
	on("PATCH", "/channels/{channel}", "developer", s.devSetChannel)
	on("DELETE", "/channels/{channel}", "admin", s.devDeleteChannel)
	on("GET", "/channels/{channel}/testers", "developer", s.devTesters)
	on("PUT", "/channels/{channel}/testers/{name}", "admin", s.devInvite)
	on("DELETE", "/channels/{channel}/testers/{name}", "admin", func(ctx context.Context, c devCall) (any, error) {
		t, err := s.Store.UserByUsername(ctx, c.r.PathValue("name"))
		if err != nil {
			return nil, err
		}
		return nil, s.Store.RemoveTester(ctx, c.a.ID, c.r.PathValue("channel"), t.ID)
	})

	on("GET", "/reviews", "developer", s.devReviews)
	on("PUT", "/reviews/{review}/reply", "admin", s.devReply)

	on("GET", "/people", "admin", s.devPeople)
	on("PUT", "/people/{name}", "admin", s.devGive)
	on("DELETE", "/people/{name}", "admin", s.devTake)

	on("GET", "/team", "developer", s.devTeam)
	on("PUT", "/team/{name}", "owner", s.devTeamSet)
	on("DELETE", "/team/{name}", "developer", s.devTeamLeave)

	sdk := s.devFunc("developer", func(_ context.Context, c devCall) (any, error) {
		s.adminSDK(c.w, c.r)
		return nil, errAnswered
	})
	mux.HandleFunc("GET /web/dev/apps/{id}/sdk/{kind}", sdk)
	mux.HandleFunc("PUT /web/dev/apps/{id}/sdk/{kind}/{name}", sdk)
	mux.HandleFunc("DELETE /web/dev/apps/{id}/sdk/{kind}/{name}", sdk)
}

func devCard(a store.App, role string) map[string]any {
	return map[string]any{"id": a.ID, "name": a.DisplayName, "package": a.PackageName, "icon": a.IconURL, "version": a.Version, "role": role, "review": a.Review, "published": a.Published, "system": appMeta(a)["system_update"] == true, "updated": a.UpdatedAt}
}

func (s *Server) devApps(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	apps, err := s.Store.AppsOfTeam(r.Context(), u.ID)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, a := range apps {
		role, err := s.Store.TeamRole(r.Context(), a.ID, u.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, devCard(a, role))
	}
	used, err := s.Store.BuildBytes(r.Context(), u.ID)
	return map[string]any{"apps": out, "used": used, "quota": s.Cfg.UserQuotaBytes}, err
}

// checkPackage refuses names that aren't a developer's to use.
func checkPackage(u store.User, pkg string) error {
	if len(pkg) > 200 || !packageName.MatchString(pkg) {
		return graphapi.UserError("A package name looks like com.yourname.game: letters, digits and underscores in at least two parts, each starting with a letter.")
	}
	if !u.IsAdmin && graphapi.ReservedPackage(pkg) {
		return graphapi.UserError("This package name belongs to the headset's own apps. Build your app with a name of your own.")
	}
	return nil
}

func (s *Server) newDevApp(ctx context.Context, u store.User, pkg, name string) (store.App, error) {
	if err := checkPackage(u, pkg); err != nil {
		return store.App{}, err
	}
	if !u.IsAdmin {
		mine, err := s.Store.AppsOfTeam(ctx, u.ID)
		if err != nil {
			return store.App{}, err
		}
		if len(mine) >= maxDevApps {
			return store.App{}, graphapi.UserError("You have " + strconv.Itoa(maxDevApps) + " apps, which is the most one person can have.")
		}
	}
	a, err := s.Store.CreateApp(ctx, store.App{PackageName: pkg, DisplayName: clip(name, 100), DeveloperName: firstOf(u.DisplayName, u.Username), Category: "Games", Metadata: json.RawMessage("{}")})
	if errors.Is(err, store.ErrConflict) {
		return a, graphapi.UserError("An app with this package name is already here.")
	}
	if err != nil {
		return a, err
	}
	s.Store.Audit(ctx, u.ID, "app.create", a.ID, nil)
	return a, s.Store.SetTeamRole(ctx, a.ID, u.ID, "owner")
}

func firstOf(l ...string) string {
	for _, s := range l {
		if s != "" {
			return s
		}
	}
	return ""
}

func (s *Server) devCreate(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	var req struct{ Name, Package string }
	if err := readWeb(r, &req); err != nil {
		return nil, err
	}
	if req.Name = strings.TrimSpace(req.Name); req.Name == "" {
		return nil, graphapi.UserError("Give the app a name.")
	}
	a, err := s.newDevApp(r.Context(), u, strings.TrimSpace(req.Package), req.Name)
	return map[string]any{"id": a.ID}, err
}

func (s *Server) devImage(w http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	if !u.IsAdmin {
		if l, err := s.Store.AppsOfTeam(r.Context(), u.ID); err != nil || len(l) == 0 {
			return nil, errors.Join(graphapi.ErrRefused, err)
		}
	}
	s.webUploadImage(w, r)
	return nil, errAnswered
}

// devMissing lists what an app still needs before it can go to review.
func devMissing(a store.App) []string {
	m, out := appMeta(a), []string{}
	shots, _ := m["screenshots"].([]any)
	for _, c := range []struct {
		ok   bool
		name string
	}{
		{a.LatestBinaryID != "", "build"}, {strings.TrimSpace(a.Description) != "", "description"}, {asStringAny(m["short_description"]) != "", "summary"},
		{a.IconURL != "", "icon"}, {a.HeroURL != "", "cover"}, {len(shots) > 0, "screenshots"},
	} {
		if !c.ok {
			out = append(out, c.name)
		}
	}
	return out
}

func (s *Server) devApp(ctx context.Context, c devCall) (any, error) {
	a := c.a
	cs, err := s.Store.ReleaseChannels(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	on := map[string][]string{}
	if a.LatestBinaryID != "" {
		on[a.LatestBinaryID] = []string{store.Live}
	}
	channels := []map[string]any{{"name": store.Live, "build": a.LatestBinaryID, "public": true}}
	for _, x := range cs {
		channels = append(channels, map[string]any{"name": x.Name, "build": x.BinaryID, "public": x.Public, "testers": x.Testers, "own": !contains([]string{"RC", "BETA", "ALPHA"}, x.Name)})
		if x.BinaryID != "" {
			on[x.BinaryID] = append(on[x.BinaryID], x.Name)
		}
	}
	bs, err := s.Store.Builds(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	builds, names := []map[string]any{}, map[string]string{"": ""}
	for _, b := range bs {
		if _, ok := names[b.UploadedBy]; !ok {
			names[b.UploadedBy] = s.userName(ctx, b.UploadedBy)
		}
		fs, err := s.Store.AssetsByBinary(ctx, b.ID)
		if err != nil {
			return nil, err
		}
		files := []map[string]any{}
		for _, f := range fs {
			files = append(files, map[string]any{"name": f.Filename, "size": f.Size, "expansion": f.Kind == "obb"})
		}
		builds = append(builds, map[string]any{"id": b.ID, "version": b.Version, "code": b.VersionCode, "size": b.Size, "at": b.CreatedAt, "notes": b.Notes, "by": names[b.UploadedBy],
			"channels": append([]string{}, on[b.ID]...), "files": files, "download": "/binaries/download/" + b.ID})
	}
	m := appMeta(a)
	page := map[string]any{"name": a.DisplayName, "developer": a.DeveloperName, "category": a.Category, "description": a.Description, "icon": a.IconURL, "hero": a.HeroURL}
	for _, k := range devMetaKeys {
		page[k] = m[k]
	}
	card := devCard(a, c.role)
	card["review_note"], card["missing"], card["page"], card["channels"], card["builds"] = a.ReviewNote, devMissing(a), page, channels, builds
	return card, nil
}

func contains(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

// What developers can set on their page besides the app's own fields.
var devMetaKeys = []string{"short_description", "screenshots", "trailer_url", "website_url", "support_url", "privacy_policy_url", "terms_url", "free", "coming_soon", "early_access"}

func (s *Server) devPage(ctx context.Context, c devCall) (any, error) {
	req := map[string]any{}
	if err := readWeb(c.r, &req); err != nil {
		return nil, err
	}
	a, m := c.a, appMeta(c.a)
	own := s.PublicURL("/images/")
	link := func(v string, picture bool) error {
		switch {
		case v == "" || strings.HasPrefix(v, own):
			return nil
		case len(v) > 2000 || !strings.HasPrefix(v, "https://") && !strings.HasPrefix(v, "http://"):
			return graphapi.UserError("Links start with https://")
		case picture && !c.u.IsAdmin:
			// Pictures elsewhere would tell their host who looks at the Store.
			return graphapi.UserError("Upload the picture here instead of linking to it.")
		}
		return nil
	}
	for k, v := range req {
		text, isText := v.(string)
		text = strings.TrimSpace(text)
		on, isBool := v.(bool)
		var err error
		bad := graphapi.UserError("The value of " + k + " can't be used.")
		switch k {
		case "name", "developer", "category", "description", "icon", "hero":
			limit, to := 100, map[string]*string{"name": &a.DisplayName, "developer": &a.DeveloperName, "category": &a.Category, "description": &a.Description, "icon": &a.IconURL, "hero": &a.HeroURL}[k]
			if k == "description" {
				limit = 10000
			}
			if k == "icon" || k == "hero" {
				limit, err = 2000, nil
				if text != *to { // what an administrator set may stay
					err = link(text, true)
				}
			}
			if !isText || k == "name" && text == "" {
				err = bad
			}
			if err != nil {
				return nil, err
			}
			*to = clip(text, limit)
		case "short_description", "trailer_url", "website_url", "support_url", "privacy_policy_url", "terms_url":
			if v == nil || text == "" && isText {
				delete(m, k)
				continue
			}
			if !isText {
				return nil, bad
			}
			if k != "short_description" && text != asStringAny(m[k]) {
				if err := link(text, k == "trailer_url"); err != nil {
					return nil, err
				}
			}
			m[k] = clip(text, 2000)
		case "free", "coming_soon", "early_access":
			if v != nil && !isBool {
				return nil, bad
			}
			if on {
				m[k] = true
			} else {
				delete(m, k)
			}
		case "screenshots":
			l, ok := v.([]any)
			if !ok && v != nil || len(l) > 20 {
				return nil, bad
			}
			had := map[string]bool{}
			old, _ := m[k].([]any)
			for _, x := range old {
				had[asStringAny(x)] = true
			}
			for _, x := range l {
				if u := asStringAny(x); u == "" || !had[u] && link(u, true) != nil {
					return nil, graphapi.UserError("Upload the screenshots here instead of linking to them.")
				}
			}
			if len(l) == 0 {
				delete(m, k)
			} else {
				m[k] = l
			}
		default:
			return nil, bad
		}
	}
	var err error
	if a.Metadata, err = json.Marshal(m); err != nil {
		return nil, err
	}
	_, err = s.Store.UpdateApp(ctx, a)
	s.Store.Audit(ctx, c.u.ID, "app.update", a.ID, nil)
	return nil, err
}

func (s *Server) devDelete(ctx context.Context, c devCall) (any, error) {
	if c.a.Review == "approved" && !c.u.IsAdmin {
		return nil, graphapi.UserError("People have this app. Ask an administrator to delete it.")
	}
	s.Store.Audit(ctx, c.u.ID, "app.delete", c.a.ID, nil)
	return nil, s.Store.DeleteApp(ctx, c.a.ID)
}

func (s *Server) devSubmit(ctx context.Context, c devCall) (any, error) {
	if c.a.Review == "approved" && c.a.Published || c.a.Review == "pending" {
		return nil, nil
	}
	if l := devMissing(c.a); len(l) > 0 {
		return nil, graphapi.UserError("Still missing: " + strings.Join(l, ", ") + ".")
	}
	if err := s.Store.SetReview(ctx, c.a.ID, "pending", ""); err != nil {
		return nil, err
	}
	s.Store.Audit(ctx, c.u.ID, "app.submit", c.a.ID, nil)
	us, err := s.Store.ListUsers(ctx, 500)
	for _, u := range us {
		if u.IsAdmin && !u.Disabled && u.ID != c.u.ID {
			s.Graph.Notify(ctx, u.ID, "REVIEW", c.a.DisplayName+" waits for review", "Sent by "+firstOf(c.u.DisplayName, c.u.Username)+".", "", map[string]any{"web": "/manage/review"})
		}
	}
	return nil, err
}

// devWithdraw takes an app back from review, or out of the Store.
func (s *Server) devWithdraw(ctx context.Context, c devCall) (any, error) {
	s.Store.Audit(ctx, c.u.ID, "app.withdraw", c.a.ID, nil)
	return nil, s.Store.SetReview(ctx, c.a.ID, "", "")
}

func (s *Server) devStats(ctx context.Context, c devCall) (any, error) {
	st, err := s.Store.AppStats(ctx, c.a.ID)
	if err != nil {
		return nil, err
	}
	stars, err := s.Store.RatingTotals(ctx)
	return map[string]any{"stats": st, "ratings": stars[c.a.ID].Count, "rating": stars[c.a.ID].Average}, err
}

// ---------- builds and channels ----------

// takeAPK stores an APK as a build and puts it on a channel. want is the app
// it has to belong to, "" to find or make the app of its package.
func (s *Server) takeAPK(w http.ResponseWriter, r *http.Request, u store.User, want, channel string) (map[string]any, error) {
	ctx := r.Context()
	body, done, err := s.webFile(w, r, u)
	if err != nil {
		return nil, err
	}
	defer done()
	sha, size, rel, err := s.Blob.Save(body)
	if err != nil {
		return nil, err
	}
	f, _, err := s.Blob.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	kept := false
	defer func() {
		if !kept { // hand the refused file to the blob collector
			_, _ = s.Store.PutRecord(context.WithoutCancel(ctx), store.Record{ID: "release:" + sha, Kind: "blob_release", Subject: sha, Data: map[string]any{"path": rel}}, 0)
		}
	}()
	info, err := readAPK(f, size)
	if err != nil {
		return nil, graphapi.UserError("This file isn't a complete APK.")
	}
	if err := s.checkBuildQuota(ctx, u, size); err != nil {
		return nil, err
	}
	a, err := s.Store.AppByPackage(ctx, info.Package)
	fresh := errors.Is(err, store.ErrNotFound)
	if err != nil && !fresh {
		return nil, err
	}
	if want != "" && a.ID != want {
		return nil, conflict("This APK is " + info.Package + ", which is a different app.")
	}
	if want == "" && !fresh && !u.IsAdmin { // devFunc checked the others
		if role, err := s.Store.TeamRole(ctx, a.ID, u.ID); err != nil || teamRanks[role] < teamRanks["admin"] || appMeta(a)["system_update"] == true {
			return nil, errors.Join(conflict("An app with the package name "+info.Package+" is already here."), err)
		}
	}
	if fresh {
		if a, err = s.newDevApp(ctx, u, info.Package, firstOf(info.Label, info.Package[strings.LastIndexByte(info.Package, '.')+1:])); err != nil {
			return nil, err
		}
	}
	bs, err := s.Store.Builds(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	for _, b := range bs {
		if b.VersionCode == info.VersionCode {
			return nil, conflict("There is a build with version code " + strconv.FormatInt(b.VersionCode, 10) + " already. Give every build a higher one.")
		}
	}
	version := firstOf(info.Version, "Build "+strconv.FormatInt(info.VersionCode, 10))
	b := store.Binary{AppID: a.ID, PackageName: a.PackageName, Version: version, VersionCode: info.VersionCode, Size: size, SHA256: sha, BlobPath: rel, Notes: clip(r.URL.Query().Get("notes"), 2000), UploadedBy: u.ID}
	if channel != "" {
		if err := s.fitsChannel(ctx, a, b, channel); err != nil {
			return nil, err
		}
	}
	if b, err = s.Store.CreateBinary(ctx, b); err != nil {
		return nil, err
	}
	kept = true
	if channel != "" {
		if err := s.putOnChannel(ctx, a, b, channel); err != nil {
			return nil, err
		}
	}
	detail, _ := json.Marshal(map[string]any{"binary_id": b.ID, "sha256": sha, "size": size, "channel": channel})
	s.Store.Audit(ctx, u.ID, "binary.upload", a.ID, detail)
	return map[string]any{"id": a.ID, "new": fresh, "version": version, "build": b.ID}, nil
}

// conflict is a mistake answered with 409.
type conflictError struct{ graphapi.UserError }

func conflict(text string) error { return conflictError{graphapi.UserError(text)} }

func (s *Server) checkBuildQuota(ctx context.Context, u store.User, n int64) error {
	if s.checkDisk(n) != nil {
		return graphapi.UserError("The server is out of space.")
	}
	if u.IsAdmin || s.Cfg.UserQuotaBytes <= 0 {
		return nil
	}
	used, err := s.Store.BuildBytes(ctx, u.ID)
	if err == nil && used+n > s.Cfg.UserQuotaBytes {
		err = graphapi.UserError("Your builds would take more space than you have. Delete old ones first.")
	}
	return err
}

// fitsChannel makes sure a channel's version only goes up, because Android
// refuses to install an older version over a newer one.
func (s *Server) fitsChannel(ctx context.Context, a store.App, b store.Binary, channel string) error {
	now := a.LatestBinaryID
	if channel != store.Live {
		c, err := s.Store.ReleaseChannel(ctx, a.ID, channel)
		if err != nil {
			return err
		}
		now = c.BinaryID
	}
	if now == "" || now == b.ID {
		return nil
	}
	old, err := s.Store.BinaryByID(ctx, now)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err == nil && b.VersionCode < old.VersionCode {
		err = conflict("Headsets only install newer versions, and " + channel + " already has version code " + strconv.FormatInt(old.VersionCode, 10) + ".")
	}
	return err
}

func (s *Server) putOnChannel(ctx context.Context, a store.App, b store.Binary, channel string) error {
	if channel == store.Live {
		return s.Store.SetAppBinary(ctx, a.ID, b.Version, b.VersionCode, b.ID)
	}
	return s.Store.SetChannelBuild(ctx, a.ID, channel, b.ID)
}

// mayRelease keeps developers without an admin's role off the build that
// everybody gets.
func mayRelease(c devCall, channel string) error {
	if channel == store.Live && teamRanks[c.role] < teamRanks["admin"] {
		return graphapi.UserError("Only owners and admins of the team release to LIVE.")
	}
	return nil
}

func (s *Server) devUpload(ctx context.Context, c devCall) (any, error) {
	channel := c.r.URL.Query().Get("channel")
	if err := mayRelease(c, channel); err != nil {
		return nil, err
	}
	return s.takeAPK(c.w, c.r, c.u, c.a.ID, channel)
}

func (s *Server) build(ctx context.Context, a store.App, id string) (store.Binary, error) {
	b, err := s.Store.BinaryByID(ctx, id)
	if err == nil && b.AppID != a.ID {
		err = store.ErrNotFound
	}
	return b, err
}

func (s *Server) devDeleteBuild(ctx context.Context, c devCall) (any, error) {
	err := s.Store.DeleteBuild(ctx, c.a.ID, c.r.PathValue("build"))
	if errors.Is(err, store.ErrConflict) {
		err = conflict("A release channel uses this build. Put another one there first.")
	}
	return nil, err
}

// devAddFile adds an expansion file (.obb) or another file that the headset
// downloads together with the build.
func (s *Server) devAddFile(ctx context.Context, c devCall) (any, error) {
	b, err := s.build(ctx, c.a, c.r.PathValue("build"))
	if err != nil {
		return nil, err
	}
	name := c.r.URL.Query().Get("name")
	if !fileName.MatchString(name) {
		return nil, graphapi.UserError("File names have letters, digits, dots, dashes, spaces and underscores.")
	}
	old, err := s.Store.AssetsByBinary(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	kind := "asset"
	if strings.HasSuffix(strings.ToLower(name), ".obb") {
		kind = "obb"
	}
	for _, f := range old {
		if f.Filename == name || kind == "obb" && f.Kind == "obb" {
			return nil, conflict("This build has that file already.")
		}
	}
	if len(old) >= maxAppFiles {
		return nil, graphapi.UserError("This build has as many files as it can have.")
	}
	body, done, err := s.webFile(c.w, c.r, c.u)
	if err != nil {
		return nil, err
	}
	defer done()
	sha, size, rel, err := s.Blob.Save(body)
	if err != nil {
		return nil, err
	}
	if err = s.checkBuildQuota(ctx, c.u, size); err == nil {
		_, err = s.Store.CreateAsset(ctx, store.AppAsset{AppID: c.a.ID, BinaryID: b.ID, Kind: kind, Filename: name, Size: size, SHA256: sha, BlobPath: rel})
	}
	if err != nil {
		_ = s.Graph.ReleaseBlob(ctx, sha, rel)
	}
	return nil, err
}

func (s *Server) devAddChannel(ctx context.Context, c devCall) (any, error) {
	var req struct{ Name string }
	if err := readWeb(c.r, &req); err != nil {
		return nil, err
	}
	req.Name = strings.ToUpper(strings.TrimSpace(req.Name))
	if !channelName.MatchString(req.Name) || req.Name == store.Live {
		return nil, graphapi.UserError("Channel names have up to 30 letters, digits, dashes and underscores.")
	}
	cs, err := s.Store.ReleaseChannels(ctx, c.a.ID)
	if err != nil {
		return nil, err
	}
	if len(cs) >= maxChannels {
		return nil, graphapi.UserError("This app has as many channels as it can have.")
	}
	if err = s.Store.AddReleaseChannel(ctx, c.a.ID, req.Name); errors.Is(err, store.ErrConflict) {
		err = conflict("This channel exists already.")
	}
	return nil, err
}

func (s *Server) devSetChannel(ctx context.Context, c devCall) (any, error) {
	var req struct {
		Build  *string
		Public *bool
	}
	if err := readWeb(c.r, &req); err != nil {
		return nil, err
	}
	name := c.r.PathValue("channel")
	if req.Build != nil {
		if err := mayRelease(c, name); err != nil {
			return nil, err
		}
		b, err := s.build(ctx, c.a, *req.Build)
		if err == nil {
			err = s.fitsChannel(ctx, c.a, b, name)
		}
		if err == nil {
			err = s.putOnChannel(ctx, c.a, b, name)
		}
		if err != nil {
			return nil, err
		}
		detail, _ := json.Marshal(map[string]any{"binary_id": b.ID, "channel": name})
		s.Store.Audit(ctx, c.u.ID, "channel.build", c.a.ID, detail)
	}
	if req.Public != nil {
		if teamRanks[c.role] < teamRanks["admin"] {
			return nil, graphapi.UserError("Ask an owner or admin of the team to do this.")
		}
		if name == store.Live {
			return nil, graphapi.UserError("LIVE is for everybody who has the app.")
		}
		if _, err := s.Store.ReleaseChannel(ctx, c.a.ID, name); err != nil {
			return nil, err
		}
		return nil, s.Store.SetChannelPublic(ctx, c.a.ID, name, *req.Public)
	}
	return nil, nil
}

func (s *Server) devDeleteChannel(ctx context.Context, c devCall) (any, error) {
	name := c.r.PathValue("channel")
	if contains([]string{store.Live, "RC", "BETA", "ALPHA"}, name) {
		return nil, graphapi.UserError("Every app has this channel.")
	}
	if _, err := s.Store.ReleaseChannel(ctx, c.a.ID, name); err != nil {
		return nil, err
	}
	return nil, s.Store.DeleteReleaseChannel(ctx, c.a.ID, name)
}

func webPerson(u store.User) map[string]any {
	return map[string]any{"username": u.Username, "name": firstOf(u.DisplayName, u.Username)}
}

func (s *Server) devTesters(ctx context.Context, c devCall) (any, error) {
	l, err := s.Store.Testers(ctx, c.a.ID, c.r.PathValue("channel"))
	out := []map[string]any{}
	for _, t := range l {
		p := webPerson(t.User)
		p["state"] = t.State
		out = append(out, p)
	}
	return map[string]any{"testers": out}, err
}

// invitee finds the person a team member wants to add. Those who blocked the
// member don't exist for them.
func (s *Server) invitee(ctx context.Context, by store.User, name string) (store.User, error) {
	t, err := s.Store.UserByUsername(ctx, strings.TrimPrefix(name, "@"))
	if err == nil {
		if e, err := s.Store.HasEdge(ctx, t.ID, by.ID, store.EdgeBlock); err != nil || e {
			return t, errors.Join(graphapi.UserError("Nobody here has this username."), err)
		}
	}
	if errors.Is(err, store.ErrNotFound) || err == nil && t.Disabled {
		return t, graphapi.UserError("Nobody here has this username.")
	}
	return t, err
}

func (s *Server) devInvite(ctx context.Context, c devCall) (any, error) {
	name := c.r.PathValue("channel")
	if _, err := s.Store.ReleaseChannel(ctx, c.a.ID, name); err != nil {
		return nil, err
	}
	t, err := s.invitee(ctx, c.u, c.r.PathValue("name"))
	if err != nil {
		return nil, err
	}
	fresh, err := s.Store.InviteTester(ctx, c.a.ID, name, t.ID)
	if err == nil && fresh {
		s.Graph.Notify(ctx, t.ID, "TEST_INVITE", "Test "+c.a.DisplayName, firstOf(c.u.DisplayName, c.u.Username)+" invites you to try "+name+" builds. Answer on the website.", "", map[string]any{"web": "/notifications"})
	}
	return nil, err
}

// ---------- reviews, people and team ----------

func (s *Server) devReviews(ctx context.Context, c devCall) (any, error) {
	rs, err := s.Store.Records(ctx, "app_review", "", c.a.ID, 500)
	out := []map[string]any{}
	for _, v := range rs {
		out = append(out, map[string]any{"id": v.ID, "score": reviewScore(v.Data["score"]), "title": v.Data["title"], "text": v.Data["description"], "by": s.userName(ctx, v.UserID), "date": v.UpdatedAt, "reply": v.Data["reply"]})
	}
	return map[string]any{"reviews": out}, err
}

func (s *Server) devReply(ctx context.Context, c devCall) (any, error) {
	var req struct{ Text string }
	if err := readWeb(c.r, &req); err != nil {
		return nil, err
	}
	v, err := s.Store.RecordByID(ctx, "app_review", c.r.PathValue("review"))
	if err == nil && v.Subject != c.a.ID {
		err = store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	reply := clip(strings.TrimSpace(req.Text), 5000)
	if err := s.Store.SetRecordReply(ctx, v.ID, reply, time.Now().Unix()); err != nil || reply == "" {
		return nil, err
	}
	s.Graph.Notify(ctx, v.UserID, "REVIEW_REPLY", c.a.DisplayName+" replied to your review", clip(reply, 200), "", map[string]any{"web": "/store/" + c.a.ID})
	return nil, nil
}

func (s *Server) devPeople(ctx context.Context, c devCall) (any, error) {
	has, err := s.Store.AppOwners(ctx, c.a.ID)
	if err != nil {
		return nil, err
	}
	us, err := s.Store.ListUsers(ctx, 500)
	if err != nil {
		return nil, err
	}
	asked, err := s.Store.Records(ctx, "app_request", "", c.a.ID, 500)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, a := range asked {
		want[a.UserID] = true
	}
	owners, wants := []map[string]any{}, []map[string]any{}
	for _, u := range us {
		if u.Disabled {
			continue
		}
		if has[u.ID] {
			owners = append(owners, webPerson(u))
		} else if want[u.ID] {
			wants = append(wants, webPerson(u))
		}
	}
	return map[string]any{"owners": owners, "requests": wants}, nil
}

func (s *Server) devGive(ctx context.Context, c devCall) (any, error) {
	if !c.a.Published && !c.u.IsAdmin {
		return nil, graphapi.UserError("Invite testers to a channel until the app is in the Store.")
	}
	t, err := s.invitee(ctx, c.u, c.r.PathValue("name"))
	if err != nil {
		return nil, err
	}
	if has, err := s.Store.UserHasEntitlement(ctx, t.ID, c.a.ID); err != nil || has {
		return nil, err
	}
	if err := s.Store.GrantEntitlement(ctx, t.ID, c.a.ID, "developer"); err != nil {
		return nil, err
	}
	if err := s.Store.ForgetAppRequest(ctx, t.ID, c.a.ID); err != nil {
		return nil, err
	}
	s.Store.Audit(ctx, c.u.ID, "entitlement.grant", t.ID+"/"+c.a.ID, nil)
	s.Graph.Notify(ctx, t.ID, "APP_GRANTED", c.a.DisplayName+" is in your library", "", "", map[string]any{"web": "/store/" + c.a.ID})
	return nil, nil
}

func (s *Server) devTake(ctx context.Context, c devCall) (any, error) {
	t, err := s.Store.UserByUsername(ctx, c.r.PathValue("name"))
	if err != nil {
		return nil, err
	}
	if has, err := s.Store.UserHasEntitlement(ctx, t.ID, c.a.ID); err != nil {
		return nil, err
	} else if !has { // a request that is turned down
		return nil, s.Store.ForgetAppRequest(ctx, t.ID, c.a.ID)
	}
	s.Store.Audit(ctx, c.u.ID, "entitlement.revoke", t.ID+"/"+c.a.ID, nil)
	return nil, s.Store.RevokeEntitlement(ctx, t.ID, c.a.ID)
}

func (s *Server) devTeam(ctx context.Context, c devCall) (any, error) {
	l, err := s.Store.Team(ctx, c.a.ID)
	out := []map[string]any{}
	for _, t := range l {
		p := webPerson(t.User)
		p["role"], p["you"] = t.Role, t.User.ID == c.u.ID
		out = append(out, p)
	}
	return map[string]any{"team": out}, err
}

func (s *Server) devTeamSet(ctx context.Context, c devCall) (any, error) {
	var req struct{ Role string }
	if err := readWeb(c.r, &req); err != nil {
		return nil, err
	}
	if teamRanks[req.Role] == 0 {
		return nil, graphapi.UserError("Pick a role.")
	}
	t, err := s.invitee(ctx, c.u, c.r.PathValue("name"))
	if err != nil {
		return nil, err
	}
	had, err := s.Store.TeamRole(ctx, c.a.ID, t.ID)
	if err != nil {
		return nil, err
	}
	if had == "owner" && req.Role != "owner" {
		l, err := s.Store.Team(ctx, c.a.ID)
		n := 0
		for _, x := range l {
			if x.Role == "owner" {
				n++
			}
		}
		if err != nil || n < 2 {
			return nil, errors.Join(graphapi.UserError("An app needs an owner. Make somebody else one first."), err)
		}
	}
	if err := s.Store.SetTeamRole(ctx, c.a.ID, t.ID, req.Role); err != nil {
		return nil, err
	}
	s.Store.Audit(ctx, c.u.ID, "team.set", c.a.ID+"/"+t.ID, nil)
	if had == "" && t.ID != c.u.ID {
		s.Graph.Notify(ctx, t.ID, "TEAM", "You work on "+c.a.DisplayName+" now", firstOf(c.u.DisplayName, c.u.Username)+" added you to the team.", "", map[string]any{"web": "/developer/" + c.a.ID})
	}
	return nil, nil
}

// devTeamLeave removes somebody from the team, which owners may do with
// everybody and others with themselves.
func (s *Server) devTeamLeave(ctx context.Context, c devCall) (any, error) {
	t, err := s.Store.UserByUsername(ctx, c.r.PathValue("name"))
	if err != nil {
		return nil, err
	}
	if t.ID != c.u.ID && c.role != "owner" {
		return nil, graphapi.UserError("Ask an owner of the team to do this.")
	}
	if role, err := s.Store.TeamRole(ctx, c.a.ID, t.ID); err != nil || role == "owner" {
		return nil, errors.Join(graphapi.UserError("Give an owner another role before removing them."), err)
	}
	s.Store.Audit(ctx, c.u.ID, "team.remove", c.a.ID+"/"+t.ID, nil)
	return nil, s.Store.LeaveTeam(ctx, c.a.ID, t.ID)
}
