package graphapi

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/quest-private/meta-backend/internal/store"
)

// What the website shows of people, with the rules that the headset's apps
// get: blocks, private profiles and who may see what somebody is doing.

// ErrRefused is an action that the other person's settings don't allow.
var ErrRefused = errors.New("not allowed")

// UserError is a mistake in what somebody typed, in words for them.
type UserError string

func (e UserError) Error() string { return string(e) }

func (s *Service) webExec(ctx context.Context, u store.User) *exec {
	return &exec{ctx: ctx, s: s, op: "website", req: &Request{}, args: map[string]any{}, viewer: &u, state: map[string]map[string]any{}}
}

func (x *exec) photo(u store.User) string {
	return stateString(x.stateOf(u.ID), "photo_uri", x.s.PublicBaseURL+DefaultAvatarPath+url.PathEscape(u.OculusID))
}

// person is a line in a list of people. The key "you" says how the viewer
// relates to them: self, friends, following, requested, blocked or "".
func (x *exec) person(u store.User) Obj {
	self, r := u.ID == x.viewer.ID, x.relation(u.ID)
	o := Obj{"id": u.OculusID, "username": u.Username, "name": firstNonEmpty(u.DisplayName, u.Username), "photo": x.photo(u), "you": "",
		"follows_you": r.in[store.EdgeFollow], "wants_to_follow": r.in[store.EdgeFollowRequest], "private": x.isPrivate(u.ID), "online": false, "activity": ""}
	switch {
	case self:
		o["you"] = "self"
	case r.out[store.EdgeBlock]:
		o["you"] = "blocked"
	case r.out[store.EdgeFollow] && r.in[store.EdgeFollow]:
		o["you"] = "friends"
	case r.out[store.EdgeFollow]:
		o["you"] = "following"
	case r.out[store.EdgeFollowRequest]:
		o["you"] = "requested"
	}
	if !r.blocked() {
		p := x.presenceOf(u, self, r)
		o["online"], o["activity"] = p.online, p.line
	}
	return o
}

func (x *exec) people(us []store.User, err error) []Obj {
	out := []Obj{}
	if x.ok(err) {
		for _, u := range us {
			out = append(out, x.person(u))
		}
	}
	return out
}

// People is everybody the user has to do with.
func (s *Service) People(ctx context.Context, u store.User) (Obj, error) {
	x, st := s.webExec(ctx, u), s.Store
	o := Obj{
		"friends":   x.people(x.mutuals(u.ID)),
		"following": x.people(st.EdgeTargets(ctx, u.ID, store.EdgeFollow)),
		"followers": x.people(st.EdgeSources(ctx, u.ID, store.EdgeFollow)),
		"requests":  x.people(st.EdgeSources(ctx, u.ID, store.EdgeFollowRequest)),
		"requested": x.people(st.EdgeTargets(ctx, u.ID, store.EdgeFollowRequest)),
		"blocked":   x.people(st.EdgeTargets(ctx, u.ID, store.EdgeBlock)),
		"suggested": x.people(x.findable(st.SuggestedUsers(ctx, u.ID, 30))),
	}
	x.fail(st.MarkRequestsSeen(ctx, u.ID))
	return o, x.err
}

// findable leaves out people who don't want to be found in a search.
func (x *exec) findable(us []store.User, err error) ([]store.User, error) {
	out := []store.User{}
	for _, u := range us {
		if allowedBy(x.privacy(u.ID, "IDENTITY_IN_SEARCH"), false, x.relation(u.ID)) {
			out = append(out, u)
		}
	}
	return out, err
}

func (s *Service) FindPeople(ctx context.Context, u store.User, q string) ([]Obj, error) {
	x := s.webExec(ctx, u)
	return x.people(x.findable(s.Store.SearchUsers(ctx, u.ID, strings.TrimPrefix(strings.TrimSpace(q), "@"), 30))), x.err
}

// known finds somebody by username or public id. People who blocked the
// viewer don't exist for them.
func (x *exec) known(name string) (store.User, error) {
	t := x.lookup(name)
	if x.err != nil {
		return store.User{}, x.err
	}
	if t == nil || x.relation(t.ID).in[store.EdgeBlock] {
		return store.User{}, store.ErrNotFound
	}
	return *t, x.err
}

// Profile is one person's page.
func (s *Service) Profile(ctx context.Context, u store.User, name string) (Obj, error) {
	x := s.webExec(ctx, u)
	t, err := x.known(name)
	if err != nil {
		return nil, err
	}
	o, self, r := x.person(t), t.ID == u.ID, x.relation(t.ID)
	o["joined"], o["apps"], o["lists"] = t.CreatedAt, []Obj{}, false
	if r.blocked() {
		return o, x.err
	}
	o["biography"] = stateString(x.stateOf(t.ID), "biography", "")
	followers, err := s.Store.EdgeSources(ctx, t.ID, store.EdgeFollow)
	x.fail(err)
	following, err := s.Store.EdgeTargets(ctx, t.ID, store.EdgeFollow)
	x.fail(err)
	o["followers"], o["following"] = len(followers), len(following)
	if !self {
		mine, err := s.Store.ListEntitlements(ctx, u.ID)
		x.fail(err)
		theirs, err := s.Store.AppIDsOf(ctx, t.ID)
		x.fail(err)
		apps := []Obj{}
		for _, e := range mine {
			if theirs[e.AppID] && meta(e.App)["system_update"] != true {
				apps = append(apps, Obj{"id": e.App.ID, "name": e.App.DisplayName, "icon": e.App.IconURL})
			}
		}
		o["apps"] = apps
	}
	if allowedBy(x.privacy(t.ID, "FRIENDS"), self, r) && (self || !x.isPrivate(t.ID) || r.out[store.EdgeFollow]) {
		o["lists"], o["follower_list"], o["following_list"] = true, x.people(followers, nil), x.people(following, nil)
	}
	return o, x.err
}

// Relate changes how the user stands to somebody.
func (s *Service) Relate(ctx context.Context, u store.User, name, action string) (Obj, error) {
	x, st := s.webExec(ctx, u), s.Store
	t, err := x.known(name)
	if err != nil {
		return nil, err
	}
	if t.ID == u.ID {
		return nil, ErrRefused
	}
	drop := func(from, to, kind string) {
		_, err := st.RemoveEdge(ctx, from, to, kind)
		x.fail(err)
	}
	switch action {
	case "follow":
		if !x.requestFollow(&u, t) && x.err == nil {
			return nil, ErrRefused
		}
	case "unfollow":
		drop(u.ID, t.ID, store.EdgeFollow)
		drop(u.ID, t.ID, store.EdgeFollowRequest)
	case "accept":
		x.acceptFollow(&u, t)
	case "decline":
		drop(t.ID, u.ID, store.EdgeFollowRequest)
	case "remove":
		drop(t.ID, u.ID, store.EdgeFollow)
	case "hide":
		x.fail(st.AddEdge(ctx, u.ID, t.ID, store.EdgeHideSuggestion))
	case "block":
		x.fail(st.Block(ctx, u.ID, t.ID))
	case "unblock":
		drop(u.ID, t.ID, store.EdgeBlock)
	default:
		return nil, store.ErrNotFound
	}
	if x.err != nil {
		return nil, x.err
	}
	return x.person(t), x.err
}

// ---------- parties ----------

func (x *exec) partyView(p store.Party) Obj {
	return Obj{"id": p.ID, "chat": p.GroupID, "open": p.JoinPolicy == "DIRECT_JOIN", "size": p.MaxSize, "leads": p.Leader == x.viewer.ID,
		"people": x.people(x.s.Store.PartyUsers(x.ctx, p.ID, "joined")), "invited": x.people(x.s.Store.PartyUsers(x.ctx, p.ID, "invited"))}
}

// Parties is the party the user is in, and those they were invited to.
func (s *Service) Parties(ctx context.Context, u store.User) (Obj, error) {
	x := s.webExec(ctx, u)
	o := Obj{"current": nil, "invited": []Obj{}}
	if p, err := s.Store.CurrentParty(ctx, u.ID); x.ok(err) {
		o["current"] = x.partyView(p)
	}
	ps, err := s.Store.InvitedParties(ctx, u.ID)
	x.fail(err)
	in := []Obj{}
	for _, p := range ps {
		v := x.partyView(p)
		delete(v, "invited")
		if by, err := s.Store.PartyInviter(ctx, p.ID, u.ID); err == nil && by != "" {
			if t, err := s.Store.UserByID(ctx, by); err == nil {
				v["by"] = x.person(t)
			}
		}
		in = append(in, v)
	}
	o["invited"] = in
	return o, x.err
}

// InviteToParty asks somebody into the user's party, starting one if needed.
func (s *Service) InviteToParty(ctx context.Context, u store.User, name string) error {
	x := s.webExec(ctx, u)
	t, err := x.known(name)
	if err != nil {
		return err
	}
	r := x.relation(t.ID)
	if t.ID == u.ID || r.blocked() || !allowedBy(x.privacy(t.ID, "INVITE_DISCOVERABILITY"), false, r) {
		return ErrRefused
	}
	p, err := s.Store.CurrentParty(ctx, u.ID)
	if errors.Is(err, store.ErrNotFound) {
		p, err = s.NewParty(ctx, u.ID)
	}
	if err != nil {
		return err
	}
	return s.inviteToParty(ctx, p.ID, t, u.ID)
}

// OpenParty lets everybody join the party that the user leads, or only those
// who were invited.
func (s *Service) OpenParty(ctx context.Context, u store.User, open bool) error {
	p, err := s.Store.CurrentParty(ctx, u.ID)
	if err != nil {
		return err
	}
	if p.Leader != u.ID {
		return ErrRefused
	}
	policy := "INVITE_ONLY"
	if open {
		policy = "DIRECT_JOIN"
	}
	return s.Store.SetPartyJoinPolicy(ctx, p.ID, policy)
}

// ---------- chats ----------

func (x *exec) chatView(g store.Group) Obj {
	us, err := x.s.Store.GroupUsers(x.ctx, g.ID, "admin", "member")
	people := x.people(us, err)
	name, picture := g.Name, g.ImageURL
	others := []string{}
	for _, p := range people {
		if p["you"] != "self" {
			others = append(others, p["name"].(string))
			if picture == "" && g.IsDirect {
				picture = p["photo"].(string)
			}
		}
	}
	if name == "" {
		name = strings.Join(others, ", ")
	}
	return Obj{"id": g.ID, "name": firstNonEmpty(name, "Just you"), "picture": picture, "direct": g.IsDirect, "people": people}
}

func (s *Service) Chats(ctx context.Context, u store.User) ([]Obj, error) {
	x := s.webExec(ctx, u)
	cs, err := s.Store.Chats(ctx, u.ID)
	x.fail(err)
	out := []Obj{}
	for _, c := range cs {
		v := x.chatView(c.Group)
		text := c.Last.Body
		if text == "" && c.Last.StickerID != "" {
			text = s.inPlaceOfText(ctx, c.Last.StickerID)
		}
		v["last"], v["mine"], v["at"], v["unread"] = clip(text, 200), c.Last.Sender == u.OculusID, c.Last.CreatedAt, c.Unread
		out = append(out, v)
	}
	return out, x.err
}

func (x *exec) myChat(id string) (store.Group, error) {
	g, err := x.s.Store.GroupByID(x.ctx, id)
	if err == nil && !isMember(x.groupRole(g)) {
		err = store.ErrNotFound
	}
	if err == nil {
		err = x.err
	}
	return g, err
}

// Chat is a conversation with its latest messages, or those after one.
func (s *Service) Chat(ctx context.Context, u store.User, id string, after int64) (Obj, error) {
	x := s.webExec(ctx, u)
	g, err := x.myChat(id)
	if err != nil {
		return nil, err
	}
	var ms []store.Message
	if after > 0 {
		ms, err = s.Store.Messages(ctx, id, u.ID, after, 200)
	} else {
		ms, err = s.Store.RecentMessages(ctx, id, u.ID, 200)
	}
	x.fail(err)
	o := x.chatView(g)
	type message struct {
		store.Message
		Files []ChatFile `json:"files,omitempty"`
	}
	list := make([]message, len(ms))
	for i, m := range ms {
		list[i] = message{m, s.ChatFiles(ctx, m.StickerID)}
		if len(list[i].Files) > 0 && m.Body == "" { // for clients that only know text
			list[i].Body = s.inPlaceOfText(ctx, m.StickerID)
		}
	}
	o["messages"], o["closed"] = list, x.closed(g)
	return o, x.err
}

// closed is whether a 1:1 chat ended because one side blocked the other.
func (x *exec) closed(g store.Group) bool {
	if !g.IsDirect {
		return false
	}
	us, err := x.s.Store.GroupUsers(x.ctx, g.ID, "admin", "member")
	x.fail(err)
	for _, t := range us {
		if x.relation(t.ID).blocked() {
			return true
		}
	}
	return false
}

func (s *Service) Say(ctx context.Context, u store.User, id, text string) (int64, error) {
	x := s.webExec(ctx, u)
	g, err := x.myChat(id)
	if err != nil {
		return 0, err
	}
	if strings.TrimSpace(text) == "" {
		return 0, UserError("Write something first.")
	}
	if x.closed(g) || x.err != nil {
		return 0, errors.Join(ErrRefused, x.err)
	}
	return s.send(ctx, g, u.ID, clip(text, 5000), "")
}

// StartChat opens the 1:1 chat with one person, or a new group with several.
func (s *Service) StartChat(ctx context.Context, u store.User, names []string, title string) (string, error) {
	x := s.webExec(ctx, u)
	in := []string{}
	for _, n := range names {
		t, err := x.known(n)
		if err != nil {
			return "", err
		}
		r := x.relation(t.ID)
		if t.ID == u.ID || contains(in, t.ID) {
			continue
		}
		if r.blocked() || !allowedBy(x.privacy(t.ID, "INVITE_DISCOVERABILITY"), false, r) {
			return "", ErrRefused
		}
		in = append(in, t.ID)
	}
	if len(in) == 0 || len(in) > 50 {
		return "", UserError("Pick between 1 and 50 people.")
	}
	title = clip(strings.TrimSpace(title), 100)
	direct := len(in) == 1 && title == ""
	if direct {
		if g, err := s.Store.DirectGroup(ctx, u.ID, in[0]); err == nil || !errors.Is(err, store.ErrNotFound) {
			return g.ID, err
		}
	}
	g, err := s.Store.CreateGroup(ctx, store.Group{Name: title, IsDirect: direct, Creator: u.ID}, in)
	return g.ID, err
}

// LeaveChat takes the user out of a group; 1:1 chats stay.
func (s *Service) LeaveChat(ctx context.Context, u store.User, id string) error {
	g, err := s.webExec(ctx, u).myChat(id)
	if err != nil {
		return err
	}
	if g.IsDirect {
		return ErrRefused
	}
	if err := s.Store.RemoveGroupMember(ctx, id, u.ID); err != nil {
		return err
	}
	left, err := s.Store.GroupUsers(ctx, id, "admin", "member")
	if err != nil {
		return err
	}
	if len(left) == 0 {
		return s.Store.DeleteGroup(ctx, id)
	}
	for _, t := range left { // a group keeps somebody who can manage it
		if r, err := s.Store.GroupRole(ctx, id, t.ID); err != nil || r == "admin" {
			return err
		}
	}
	return s.Store.SetGroupRole(ctx, id, left[0].ID, "admin", "")
}

// ---------- settings ----------

// The privacy settings that do something on this server.
var webPrivacy = []string{"OC_VR_PRIVATE_PROFILE", "ACTIVE_STATUS", "CURRENT_ACTIVITY", "BIDIRECTIONAL_FOLLOWER_JOINABILITY", "INVITE_DISCOVERABILITY", "IDENTITY_IN_SEARCH", "FRIENDS"}

func (s *Service) Settings(ctx context.Context, u store.User) (Obj, error) {
	x := s.webExec(ctx, u)
	privacy := map[string]string{}
	for _, k := range webPrivacy {
		privacy[k] = x.privacy(u.ID, k)
	}
	return Obj{"name": u.DisplayName, "username": u.Username, "email": u.Email, "photo": x.photo(u), "own_photo": stateString(x.stateOf(u.ID), "photo_uri", "") != "",
		"biography": stateString(x.stateOf(u.ID), "biography", ""), "privacy": privacy}, x.err
}

// SettingsChange has the settings to change; nil ones stay.
type SettingsChange struct {
	Name, Username, Biography *string
	Photo                     *string // one of the user's pictures, "" for none
	Privacy                   map[string]string
}

func (s *Service) SaveSettings(ctx context.Context, u store.User, c SettingsChange) error {
	x := s.webExec(ctx, u)
	name, username := "", ""
	if c.Name != nil {
		if name = strings.TrimSpace(*c.Name); name == "" || utf8.RuneCountInString(name) > 60 {
			return UserError("Use a name of 1 to 60 characters.")
		}
	}
	if c.Username != nil && *c.Username != u.Username {
		if username = *c.Username; !ValidAlias(username) {
			return UserError("A username has 3 to 30 letters, digits, dots, dashes or underscores, and starts and ends with a letter or digit.")
		}
	}
	for k, v := range c.Privacy {
		if !contains(webPrivacy, k) || !contains(privacyValues(k), v) {
			return UserError("That isn't one of the choices.")
		}
	}
	if c.Biography != nil && utf8.RuneCountInString(*c.Biography) > 500 {
		return UserError("Keep the text about you under 500 characters.")
	}
	photo := ""
	if c.Photo != nil && *c.Photo != "" {
		if photo = x.publish(*c.Photo); photo == "" {
			return errors.Join(UserError("Pick one of your own pictures."), x.err)
		}
	}
	if name != "" || username != "" {
		if err := s.Store.UpdateUserNames(ctx, u.ID, username, name); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return UserError("Somebody else has this username.")
			}
			return err
		}
	}
	if c.Biography != nil {
		x.setState(u.ID, "biography", strings.TrimSpace(*c.Biography))
	}
	if c.Photo != nil {
		x.setState(u.ID, "photo_uri", photo)
	}
	for k, v := range c.Privacy {
		x.setState(u.ID, "privacy."+k, v)
	}
	return x.err
}

func privacyValues(key string) []string {
	switch key {
	case "OC_VR_PRIVATE_PROFILE", "ACTIVE_STATUS", "BIDIRECTIONAL_FOLLOWER_JOINABILITY":
		return []string{"ON", "OFF"}
	}
	return []string{"ANYONE", "FOLLOWERS", "FRIENDS", "SELF"}
}

// ---------- reviews and files ----------

// Rate stores the user's rating of an app they have; stars 0 removes it.
func (s *Service) Rate(ctx context.Context, u store.User, app string, stars int, title, text string) error {
	id := reviewID(app, u.OculusID)
	if stars == 0 {
		_, err := s.Store.DeleteRecord(ctx, "app_review", u.ID, id)
		return err
	}
	if stars < 1 || stars > 5 {
		return UserError("Pick 1 to 5 stars.")
	}
	has, err := s.Store.UserHasEntitlement(ctx, u.ID, app)
	if err != nil {
		return err
	}
	if !has {
		return ErrRefused
	}
	_, err = s.Store.PutRecord(ctx, store.Record{ID: id, Kind: "app_review", UserID: u.ID, Subject: app, Status: "PUBLISHED",
		Data: map[string]any{"score": stars, "title": clip(strings.TrimSpace(title), 200), "description": clip(strings.TrimSpace(text), 5000)}}, 0)
	return err
}

// ShareFiles makes a link that shows some of the user's files for 30 days.
func (s *Service) ShareFiles(ctx context.Context, u store.User, ids []string) (string, error) {
	x := s.webExec(ctx, u)
	l := []any{}
	for _, id := range ids {
		l = append(l, id)
	}
	x.args["media_ids"] = l
	o, _ := x.shareMedia(&u).(Obj)
	if x.err != nil {
		return "", x.err
	}
	if o == nil {
		return "", store.ErrNotFound
	}
	return o["link_sharing_url"].(string), nil
}

// ReservedPackage is whether a package name belongs to the system, so that
// only the administrator may publish under it.
func ReservedPackage(pkg string) bool {
	if systemPackages[pkg] {
		return true
	}
	for _, p := range []string{"android", "com.android", "com.oculus", "com.meta", "com.facebook", "com.whatsapp", "com.instagram", "com.qualcomm", "com.google.android", "oculus", "horizonos"} {
		if pkg == p || strings.HasPrefix(pkg, p+".") {
			return true
		}
	}
	return false
}

// PrivacyChoices lists what the website lets people set, in order.
func PrivacyChoices() []Obj {
	out := []Obj{}
	for _, k := range webPrivacy {
		for _, p := range privacySettings {
			if p.key == k {
				out = append(out, Obj{"key": k, "name": p.name, "about": p.desc, "values": privacyValues(k)})
			}
		}
	}
	return out
}
