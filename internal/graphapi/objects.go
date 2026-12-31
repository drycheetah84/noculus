package graphapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/quest-private/meta-backend/internal/store"
)

// ---------- user state ----------

// stateOf loads (once per request) a user's settings document.
func (x *exec) stateOf(uid string) map[string]any {
	if m, ok := x.state[uid]; ok {
		return m
	}
	m := map[string]any{}
	raw, err := x.s.Store.UserState(x.ctx, uid)
	x.fail(err)
	for k, v := range raw {
		var a any
		if json.Unmarshal(v, &a) == nil {
			m[k] = a
		}
	}
	x.state[uid] = m
	return m
}

func (x *exec) setState(uid, key string, v any) bool {
	x.fail(x.s.Store.SetUserState(x.ctx, uid, key, v))
	delete(x.state, uid)
	return x.err == nil
}

// privacySetting describes one entry of privacy_settings_list. Values are the
// XOC privacy option enum read by SocialPlatform and SettingsPanelApp.
type privacySetting struct{ key, def, name, desc string }

var privacySettings = []privacySetting{
	{"ACTIVE_STATUS", "ON", "Active status", "Show when you are online"},
	{"CURRENT_ACTIVITY", "FOLLOWERS", "Current activity", "Who can see what you are doing"},
	{"RICH_PRESENCE", "FOLLOWERS", "Activity details", "Who can see details about what you are doing"},
	{"PRESENCE", "FOLLOWERS", "Presence", "Who can see your presence"},
	{"BIDIRECTIONAL_FOLLOWER_JOINABILITY", "ON", "Joinability", "Let people you follow who follow you back join you"},
	{"OC_VR_PRIVATE_PROFILE", "OFF", "Private profile", "Approve people before they can follow you"},
	{"IDENTITY_IN_SEARCH", "ANYONE", "Search", "Who can find you in search"},
	{"INVITE_DISCOVERABILITY", "ANYONE", "Invites", "Who can invite you"},
	{"FRIENDS", "ANYONE", "Followers list", "Who can see who follows you"},
	{"OC_VR_BIRTHDAY", "SELF", "Birthday", "Who can see your birthday"},
	{"REAL_WORLD_IDENTITY", "SELF", "Real name", "Who can see your real name"},
	{"FACEBOOK_DISCOVERABILITY", "OFF", "Facebook discoverability", "Not available on this server"},
	{"FB_PRESENCE_SHARING", "OFF", "Facebook presence sharing", "Not available on this server"},
	{"FB_MSGR_VR_DATA_SHARING", "OFF", "Messenger data sharing", "Not available on this server"},
	{"FB_MSGR_VR_DATA_OC_FRIENDS_SHARING", "OFF", "Messenger friends sharing", "Not available on this server"},
	{"PRESENCE_TWILIGHT_NOTIFICATION", "ON", "Presence notifications", "Notify your phone about friends"},
}

func (x *exec) privacy(uid, key string) string {
	if v, ok := x.stateOf(uid)["privacy."+key].(string); ok && v != "" {
		return v
	}
	for _, p := range privacySettings {
		if p.key == key {
			return p.def
		}
	}
	return ""
}

func (x *exec) privacyList(uid string, keys ...string) Obj {
	nodes := []Obj{}
	for _, p := range privacySettings {
		if len(keys) > 0 && !contains(keys, p.key) {
			continue
		}
		nodes = append(nodes, Obj{"key": p.key, "name": p.name, "description": p.desc, "selected_value": x.privacy(uid, p.key), "count": 0, "additional_info": "",
			"explanation": p.desc, "options": privacyOptions(p.key, p.def), "additional_setting_previews": []Obj{}})
	}
	return conn(nodes)
}

func contains(l []string, s string) bool {
	for _, e := range l {
		if e == s {
			return true
		}
	}
	return false
}

func (x *exec) isPrivate(uid string) bool {
	return strings.HasPrefix(x.privacy(uid, "OC_VR_PRIVATE_PROFILE"), "ON")
}

// ---------- relations ----------

type relation struct{ out, in map[string]bool }

func (x *exec) relation(target string) relation {
	if x.viewer == nil || x.viewer.ID == target {
		return relation{map[string]bool{}, map[string]bool{}}
	}
	out, in, err := x.s.Store.Relations(x.ctx, x.viewer.ID, target)
	x.fail(err)
	return relation{out, in}
}

// followStatus maps edges to GraphQLXOCHorizonProfileFollowStatus.
func (r relation) followStatus() string {
	vf, vr := r.out[store.EdgeFollow], r.out[store.EdgeFollowRequest]
	pf, pr := r.in[store.EdgeFollow], r.in[store.EdgeFollowRequest]
	switch {
	case r.out[store.EdgeBlock] || r.in[store.EdgeBlock]:
		return "VIEWER_CANNOT_REQUEST_FOLLOW"
	case vf && pf:
		return "FOLLOWS_EACH_OTHER"
	case vf && pr:
		return "VIEWER_FOLLOWS_PROFILE_PROFILE_REQUESTED_FOLLOW"
	case vf:
		return "VIEWER_FOLLOWS_PROFILE"
	case vr && pf:
		return "PROFILE_FOLLOWS_VIEWER_VIEWER_REQUESTED_FOLLOW"
	case vr && pr:
		return "MUTUAL_REQUESTED_FOLLOW"
	case vr:
		return "VIEWER_REQUESTED_FOLLOW"
	case pf:
		return "PROFILE_FOLLOWS_VIEWER"
	case pr:
		return "PROFILE_REQUESTED_FOLLOW"
	}
	return "NO_FOLLOW"
}

func (r relation) friendStatus() string {
	switch {
	case r.out[store.EdgeBlock] || r.in[store.EdgeBlock]:
		return "CANNOT_REQUEST"
	case r.out[store.EdgeFollow] && r.in[store.EdgeFollow]:
		return "ARE_FRIENDS"
	case r.out[store.EdgeFollowRequest]:
		return "OUTGOING_REQUEST"
	case r.in[store.EdgeFollowRequest]:
		return "INCOMING_REQUEST"
	}
	return "CAN_REQUEST"
}

func (r relation) contactStatus() string {
	switch {
	case r.out[store.EdgeApprovedContact] && r.in[store.EdgeApprovedContact]:
		return "APPROVED_CAN_COMMUNICATE"
	case r.out[store.EdgeApprovedContact]:
		return "APPROVED_PENDING_INVERSE_APPROVAL"
	}
	return "UNAPPROVED"
}

func (r relation) blocked() bool { return r.out[store.EdgeBlock] || r.in[store.EdgeBlock] }

func allowedBy(setting string, self bool, r relation) bool {
	if self {
		return true
	}
	switch setting {
	case "ANYONE", "ON":
		return true
	case "FOLLOWERS", "FACEBOOK_FRIENDS":
		return r.out[store.EdgeFollow]
	case "FRIENDS", "APPROVED_CONTACTS":
		return r.out[store.EdgeFollow] && r.in[store.EdgeFollow]
	}
	return false
}

// ---------- user ----------

func (x *exec) users(us []store.User, err error) []Obj {
	out := []Obj{}
	if !x.ok(err) {
		return out
	}
	for i := range us {
		out = append(out, x.userObj(us[i]))
	}
	return out
}

func (x *exec) userByUUID(id string) any {
	if id == "" {
		return nil
	}
	u, err := x.s.Store.UserByID(x.ctx, id)
	if !x.ok(err) {
		return nil
	}
	return x.userObj(u)
}

// target finds the user an operation acts on, by public id or alias.
func (x *exec) target(keys ...string) *store.User {
	id := x.str(keys...)
	if id == "" {
		return nil
	}
	return x.lookup(id)
}

func (x *exec) lookup(id string) *store.User {
	u, err := x.s.Store.UserByOculusID(x.ctx, id)
	if err != nil {
		u, err = x.s.Store.UserByUsername(x.ctx, id)
	}
	if !x.ok(err) || u.Disabled {
		return nil
	}
	return &u
}

func (x *exec) targets(keys ...string) []store.User {
	ids := x.strs(keys...)
	if len(ids) == 0 {
		return nil
	}
	if len(ids) > maxPage {
		ids = ids[:maxPage]
	}
	us, err := x.s.Store.UsersByOculusIDs(x.ctx, ids)
	x.fail(err)
	return us
}

func stateString(m map[string]any, k, def string) string {
	if s, ok := m[k].(string); ok && s != "" {
		return s
	}
	return def
}

// DefaultAvatarPath serves a neutral generated picture for users without one.
const DefaultAvatarPath = "/media/avatar/"

func (x *exec) userObj(u store.User) Obj {
	self := x.viewer != nil && x.viewer.ID == u.ID
	st := x.stateOf(u.ID)
	r := x.relation(u.ID)
	photo := stateString(st, "photo_uri", x.s.PublicBaseURL+DefaultAvatarPath+url.PathEscape(u.OculusID))
	pic := image(photo)

	o := Obj{
		"__typename": "User", "strong_id__": u.OculusID, "id": u.OculusID, "user_id": u.OculusID, "oc_id": u.OculusID, "viewer_id": u.OculusID,
		"alias": u.Username, "username": u.Username, "vr_alias": u.Username, "vr_name": u.DisplayName, "profile_username": u.Username,
		"display_name": u.DisplayName, "name": u.DisplayName, "full_name": u.DisplayName, "profile_name": u.DisplayName,
		"biography": stateString(st, "biography", ""), "proxy_user_id": u.OculusID, "possibly_blocked_real_user_id": u.OculusID,
		"is_viewer": self, "is_salsa": false, "salsa_status": false, "is_social_suspended": false, "is_active": true,
		"follow_status": r.followStatus(), "friend_status": r.friendStatus(), "approved_contact_status": r.contactStatus(),
		"is_blocked_by_viewer": r.out[store.EdgeBlock], "followed_by_viewer": r.out[store.EdgeFollow],
		"can_viewer_message": !self && !r.blocked(), "enable_follow_count_button": true,
		"profile_photo_type": stateString(st, "photo_type", "HORIZON_PHOTO"),
	}
	if x.isPrivate(u.ID) {
		o["profile_status"] = "PRIVATE_PROFILE"
	} else {
		o["profile_status"] = "PUBLIC_PROFILE"
	}
	// A blocked viewer (either direction) sees identity only.
	o["profile_photo"], o["profile_picture"], o["big_profile_picture"] = pic, pic, pic
	o["avatar_image"], o["avatar_headshot_image"], o["full_body_avatar_image"] = pic, pic, pic
	if r.blocked() {
		o["presence_status"] = "OFFLINE"
		return o
	}

	pres := x.presenceOf(u, self, r)
	o["presence_status"] = pres.status()
	o["presence"] = pres.line
	o["can_viewer_vr_call"] = "ERROR_NO_PARTY"
	if !self {
		o["can_viewer_vr_call"] = "CAN_JOIN"
	}
	o["is_presence_deeplink_joinable"] = pres.joinable
	o["can_receive_join_request"] = pres.visible && pres.online && !pres.joinable && !self
	o["is_presence_invitable_ignoring_joinable_flag"] = pres.visible && pres.online
	o["session_rich_presence"] = Obj{"last_active_time": pres.lastActive(), "online_status": pres.status(), "rich_presence_text": pres.line, "is_joinable": pres.joinable,
		"application": func() any { return x.appByID(pres.app()) }, "most_recent_presence": func() any { return pres.obj() }}
	o["most_recent_presence"] = func() any { return pres.obj() }
	o["joinable_presence"] = func() any {
		if !pres.joinable {
			return nil
		}
		return pres.obj()
	}
	rich := func() any {
		if pres.line == "" {
			return []Obj{}
		}
		return []Obj{{"content": text(pres.line), "device_type": "VR", "image": false, "video": false}}
	}
	o["rich_presence"], o["richPresence"] = rich, rich
	o["profile_contexts"] = func() any { return x.profileContexts(u, self) }
	o["mutual_context_string"] = func() any {
		if c := x.profileContexts(u, self); len(c) > 0 {
			return c[0]["content"].(Obj)["text"]
		}
		return ""
	}
	bg := stateObj(st, "background")
	o["profile_background"] = Obj{"background_type": stateString(bg, "type", "COLOR"), "contextual_color": stateString(bg, "color", "#1C2B33"), "uri": stateString(bg, "uri", "")}
	o["vr_profile_avatar_background"] = image(stateString(bg, "uri", ""))
	expr := Obj{"emotes": Obj{"pinned": nil}, "full_body_idle": nil}
	o["avatar_v3"] = Obj{"__typename": "XRAvatarV3", "id": u.OculusID + ":avatar", "revision": nil, "profile_shot": photo, "avatar_picture_uri": photo, "profile_expressions": expr,
		"oculus_people_tab_expressions": Obj{"idle_avatar": nil, "static_avatar": pic}, "messaging": Obj{"stickers": conn(nil)}, "show_off_backgrounds": conn(nil)}
	o["current_avatar_v3"] = o["avatar_v3"]
	o["avatar_pfp_editor_image"] = Obj{"avatar_headshot_uri": photo}
	o["avatars"] = conn(nil)
	o["avatar_style_2_data"] = Obj{"avatar_style_id": "STYLE_2", "has_existing_avatar": stateString(st, "avatar_id", "") != "", "is_style_2_eligible": true}
	o["avatar_style2_data"] = o["avatar_style_2_data"]
	o["mrhf_pog_avatar_artifacts"] = Obj{"idle": nil}

	seeLists := func() bool { return allowedBy(x.privacy(u.ID, "FRIENDS"), self, r) || !x.isPrivate(u.ID) }
	list := func(f func() ([]store.User, error)) func() any {
		return func() any {
			us, err := f()
			if !x.ok(err) {
				return conn(nil)
			}
			if !seeLists() {
				c := conn(nil)
				c["count"] = len(us)
				return c
			}
			return x.page(x.users(us, nil))
		}
	}
	o["followers"] = list(func() ([]store.User, error) { return x.s.Store.EdgeSources(x.ctx, u.ID, store.EdgeFollow) })
	o["follows"] = list(func() ([]store.User, error) { return x.s.Store.EdgeTargets(x.ctx, u.ID, store.EdgeFollow) })
	o["friends"] = list(func() ([]store.User, error) { return x.mutuals(u.ID) })
	o["followers_viewer_follows"] = func() any { return x.page(x.users(x.followersViewerFollows(u.ID))) }
	o["current_party"] = func() any {
		p, err := x.s.Store.CurrentParty(x.ctx, u.ID)
		if !x.ok(err) {
			return nil
		}
		return x.partyObj(p)
	}
	o["vr_current_party"] = o["current_party"]
	direct := func() any {
		if x.viewer == nil || self {
			return nil
		}
		g, err := x.s.Store.DirectGroup(x.ctx, x.viewer.ID, u.ID)
		if !x.ok(err) {
			return nil
		}
		return x.groupObj(g)
	}
	o["vr_1on1_group_with_viewer"], o["vr1on1_group_with_viewer"] = direct, direct
	o["home_instance"] = func() any { return x.homeObj(u) }
	o["profile_info"] = Obj{"modules": func() any {
		return []Obj{{"__typename": "VRProfileMutualEntitlementsModule", "mutual_entitlements": func() any { return x.mutualApps(u) }}}
	}}
	o["world_data"] = Obj{"published_worlds_lifetime_visit": "0", "published_worlds_lifetime_visit_count": 0}
	o["profile_upsell_banners"] = []Obj{}
	o["together_app_user"] = Obj{"current_world": "", "oc_voice_channel": stateString(st, "voice_channel", ""), "oc_parental_controls_enabled_for_voice_channel": false}
	if self {
		x.selfFields(u, st, o)
	}
	if x.relay {
		if self {
			x.storeUser(u, st, o)
		}
		x.setupUserFields(u, st, self, o)
	}
	return o
}

func stateObj(m map[string]any, k string) map[string]any {
	if v, ok := m[k].(map[string]any); ok {
		return v
	}
	return map[string]any{}
}

// selfFields are only ever attached to the authenticated viewer's own object.
func (x *exec) selfFields(u store.User, st map[string]any, o Obj) {
	o["email"] = func() any { return u.Email }
	o["device_secret"] = func() any { return x.deviceSecret(u) }
	o["is_developer"] = true
	o["is_handle_editable"] = true
	o["is_salsa_with_accessible_settings"] = false
	o["is_horizon_profile_identity_synced"] = false
	o["has_valid_frl_account"] = true
	o["predicted_country"] = "US"
	o["casting_proxy_user_id"] = u.OculusID
	o["duplicate_alias_cleanup_status"] = nil
	o["should_show_update_dulicate_alias_callout"] = false
	o["should_show_people_navigator_fb_nux"] = false
	o["should_show_people_navigator_instagram_nux"] = false
	o["should_show_u18_follow_request_confirmation_dialog"] = false
	o["show_requests_button"] = true
	settings := func(keys ...string) func() any {
		return func() any { return x.privacyList(u.ID, keys...) }
	}
	o["privacy_settings_list"], o["settingsList"] = settings(), settings()
	o["activeStatus"], o["active_status"] = settings("ACTIVE_STATUS"), settings("ACTIVE_STATUS")
	reqs := func() any {
		us, err := x.s.Store.EdgeSources(x.ctx, u.ID, store.EdgeFollowRequest)
		if !x.ok(err) {
			return conn(nil)
		}
		nodes := []Obj{}
		for _, f := range us {
			n := x.userObj(f)
			seen, err := x.s.Store.EdgeSeen(x.ctx, f.ID, u.ID, store.EdgeFollowRequest)
			x.fail(err)
			n["follower_request_seen_state"] = "UNKNOWN"
			if seen {
				n["follower_request_seen_state"] = "SEEN"
			}
			nodes = append(nodes, n)
		}
		return x.page(nodes)
	}
	o["follower_requests_received"] = reqs
	o["blocked_users"] = func() any { return x.page(x.users(x.s.Store.EdgeTargets(x.ctx, u.ID, store.EdgeBlock))) }
	o["approved_contacts"] = func() any { return x.page(x.users(x.s.Store.EdgeTargets(x.ctx, u.ID, store.EdgeApprovedContact))) }
	blended := func() any { return x.page(x.users(x.blendedFollows(u.ID))) }
	o["blended_followers_and_following"] = blended
	o["next_page_info"] = blended
	o["blended_following_and_suggestions"] = func() any {
		us, err := x.blendedFollows(u.ID)
		if err == nil {
			var sug []store.User
			sug, err = x.s.Store.SuggestedUsers(x.ctx, u.ID, 50)
			us = append(us, sug...)
		}
		return x.page(x.users(us, err))
	}
	o["all_invitable_users"] = func() any { return x.invitable(u) }
	o["message_threads"] = func() any {
		n, err := x.s.Store.UnreadThreads(x.ctx, u.ID)
		x.fail(err)
		return Obj{"unread_count": n}
	}
	o["invited_parties"] = func() any { return x.invitedParties(u) }
	o["current_call_group"] = func() any {
		p, err := x.s.Store.CurrentParty(x.ctx, u.ID)
		if !x.ok(err) {
			return nil
		}
		g, err := x.s.Store.GroupByID(x.ctx, p.GroupID)
		if !x.ok(err) {
			return nil
		}
		return x.groupObj(g)
	}
	roster := func() any {
		p, err := x.s.Store.PresenceOf(x.ctx, u.ID)
		if !x.ok(err) || p.Lobby == "" || !p.Online() {
			return conn(nil)
		}
		return x.page(x.users(x.s.Store.LobbyUsers(x.ctx, p.Lobby)))
	}
	o["lobby_roster"] = roster
	o["lobby_roster_admin"] = false
	o["previous_presence_and_roster_count"] = func() any {
		rs, err := x.s.Store.Records(x.ctx, "presence_history", u.ID, "", 2)
		if !x.ok(err) || len(rs) < 2 {
			return nil
		}
		return Obj{"presence": x.historyObj(rs[1]), "roster_count": 0}
	}
	o["recent_presence_history"] = func() any {
		rs, err := x.s.Store.Records(x.ctx, "presence_history", u.ID, "", 20)
		x.fail(err)
		nodes := []Obj{}
		for _, r := range rs {
			nodes = append(nodes, x.historyObj(r))
		}
		return conn(nodes)
	}
	o["latest_queued_remote_launch"] = func() any {
		rs, err := x.s.Store.Records(x.ctx, "remote_launch", u.ID, "", 20)
		x.fail(err)
		for _, r := range rs {
			if r.Status == "QUEUED" {
				return x.launchObj(r)
			}
		}
		return nil
	}
	o["application_invites"] = func() any { return x.sentInvites(u) }
	o["profile_photos"] = func() any {
		nodes := []Obj{}
		if uri := stateString(st, "photo_uri", ""); uri != "" {
			nodes = append(nodes, Obj{"id": u.OculusID, "uri": uri, "title": "Current", "selection": o["profile_photo_type"]})
		}
		return conn(nodes)
	}
	o["abuse_reports"] = func() any {
		rs, err := x.s.Store.Records(x.ctx, "abuse_report", u.ID, "", 50)
		x.fail(err)
		nodes := []Obj{}
		for _, r := range rs {
			nodes = append(nodes, Obj{"id": r.ID, "status": r.Status, "creation_time": unix(r.CreatedAt)})
		}
		return conn(nodes)
	}
	o["horizon_services_reports"] = func() any {
		rs, err := x.s.Store.Records(x.ctx, "abuse_report", u.ID, "", 50)
		x.fail(err)
		out := []Obj{}
		for _, r := range rs {
			subject := r.Subject
			out = append(out, Obj{"id": r.ID, "creation_time": unix(r.CreatedAt), "report_display_title": "Report", "report_status_display_title": "Received",
				"report_review_status_display_title": "Received", "report_review_status_display_title_short": "Received", "report_review_status_time": unix(r.UpdatedAt),
				"report_details_display_title": scalar(r.Data["reason"]), "report_disclaimer_display_titles": []any{},
				"user_or_blocked_user": func() any { return x.userByUUID(subject) }})
		}
		return out
	}
	o["app_groupings"] = func() any { return x.appGroupings(u) }
	o["foa_discoverability_settings"] = []Obj{}
	o["profile_ccve_status"] = Obj{"active_profile_violations_l7": []Obj{}, "violations": []Obj{}, "restriction_status": nil}
	o["is_user_banned_by_app"] = Obj{"is_banned": false, "title": "", "ban_description": "", "contact_description": ""}
	o["social_suspension_information"] = nil
	o["horizon_third_party_integrations"] = func() any { return x.integrations(u) }
	o["horizon_group_travel_prompt_precheck"] = nil
	o["horizon_group_travel_prompt_dialog_info"] = nil
	o["horizon_full_instance_queuing_dialog"] = nil
	o["privacy_upsells"] = nil
	o["autofollow_modal_toast"] = ""
	o["platform_subscription_details"] = nil
	o["retoastable_notifs"] = func() any { return x.pendingNotifications(u) }
	o["notification_user_app_categories_preferences"] = func() any { return x.notificationPrefs(u, "category") }
	o["notification_user_app_mediums_preferences"] = func() any { return x.notificationPrefs(u, "medium") }
	o["horizon_saved_worlds"] = func() any { return x.savedWorlds(u) }
	o["hwm_device"] = func() any { return x.managedDevice() }
	legacyUserFields(x, u, st, o)
	o["hmds"] = func() any {
		if d, err := x.s.Store.DeviceByID(x.ctx, x.device); x.device != "" && x.ok(err) {
			return conn([]Obj{{"id": d.ID, "serial": d.Serial, "device_type": d.Model}})
		}
		return conn(nil)
	}
}

// deviceSecret is a stable random per-user secret. UserServer2 mixes it into
// the key that protects the user's local storage, so it must never change. The
// companion service reads it as hex: a phone proves with it that it belongs to
// the headset's owner.
func (x *exec) deviceSecret(u store.User) any {
	if s := stateString(x.stateOf(u.ID), "device_secret", ""); s != "" {
		return s
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		x.fail(err)
		return nil
	}
	s := hex.EncodeToString(b)
	got, err := x.s.Store.InitUserState(x.ctx, u.ID, "device_secret", s)
	x.fail(err)
	return got
}

func (x *exec) mutuals(uid string) ([]store.User, error) {
	a, err := x.s.Store.EdgeTargets(x.ctx, uid, store.EdgeFollow)
	if err != nil {
		return nil, err
	}
	b, err := x.s.Store.EdgeSources(x.ctx, uid, store.EdgeFollow)
	return intersect(a, b), err
}

func intersect(a, b []store.User) []store.User {
	in := map[string]bool{}
	for _, u := range b {
		in[u.ID] = true
	}
	out := []store.User{}
	for _, u := range a {
		if in[u.ID] {
			out = append(out, u)
		}
	}
	return out
}

func (x *exec) followersViewerFollows(uid string) ([]store.User, error) {
	if x.viewer == nil {
		return nil, nil
	}
	a, err := x.s.Store.EdgeSources(x.ctx, uid, store.EdgeFollow)
	if err != nil {
		return nil, err
	}
	b, err := x.s.Store.EdgeTargets(x.ctx, x.viewer.ID, store.EdgeFollow)
	return intersect(a, b), err
}

func (x *exec) blendedFollows(uid string) ([]store.User, error) {
	a, err := x.s.Store.EdgeTargets(x.ctx, uid, store.EdgeFollow)
	if err != nil {
		return nil, err
	}
	b, err := x.s.Store.EdgeSources(x.ctx, uid, store.EdgeFollow)
	seen := map[string]bool{}
	out := []store.User{}
	for _, u := range append(a, b...) {
		if !seen[u.ID] {
			seen[u.ID] = true
			out = append(out, u)
		}
	}
	return out, err
}

func (x *exec) profileContexts(u store.User, self bool) []Obj {
	if x.viewer == nil || self {
		return []Obj{}
	}
	n, err := x.s.Store.MutualFollowCount(x.ctx, x.viewer.ID, u.ID)
	x.fail(err)
	if n == 0 {
		return []Obj{}
	}
	t := "Followed by 1 person you follow"
	if n > 1 {
		t = "Followed by " + scalar(n) + " people you follow"
	}
	return []Obj{{"content": text(t), "context_type": "FOLLOWED_BY", "device_type": "VR", "images": []Obj{}, "url": ""}}
}

func (x *exec) invitable(u store.User) Obj {
	us, err := x.blendedFollows(u.ID)
	if !x.ok(err) {
		return conn(nil)
	}
	q := strings.ToLower(x.str("query", "query_param", "search_query"))
	nodes := []Obj{}
	for _, f := range us {
		if q != "" && !strings.Contains(strings.ToLower(f.Username+" "+f.DisplayName), q) {
			continue
		}
		r := x.relation(f.ID)
		if r.blocked() || !allowedBy(x.privacy(f.ID, "INVITE_DISCOVERABILITY"), false, r) {
			continue
		}
		cat := "FOLLOWEE"
		if !r.out[store.EdgeFollow] {
			cat = "FOLLOWER"
		} else if r.in[store.EdgeFollow] {
			cat = "FRIEND"
		}
		o := x.userObj(f)
		nodes = append(nodes, Obj{"category": cat, "is_suggested": false, "label": "", "node_user": o, "user": o})
	}
	return x.page(nodes)
}

// ---------- presence ----------

type presenceView struct {
	x        *exec
	p        store.Presence
	online   bool // online and the viewer may know
	visible  bool // activity details may be shown
	joinable bool
	line     string
}

func (x *exec) presenceOf(u store.User, self bool, r relation) presenceView {
	v := presenceView{x: x}
	p, err := x.s.Store.PresenceOf(x.ctx, u.ID)
	if !x.ok(err) {
		return v
	}
	v.p = p
	if !self && x.privacy(u.ID, "ACTIVE_STATUS") != "ON" {
		return v
	}
	v.online = p.Online()
	v.visible = allowedBy(x.privacy(u.ID, "CURRENT_ACTIVITY"), self, r)
	if v.online && v.visible && p.AppID != "" {
		if a, err := x.s.Store.AppByID(x.ctx, p.AppID); x.ok(err) {
			v.line = "In " + a.DisplayName
		}
		v.joinable = p.Joinable && (self || r.out[store.EdgeFollow] && r.in[store.EdgeFollow] && x.privacy(u.ID, "BIDIRECTIONAL_FOLLOWER_JOINABILITY") == "ON")
	}
	return v
}

func (v presenceView) status() string {
	if v.online {
		return "ONLINE"
	}
	return "OFFLINE"
}

func (v presenceView) app() string {
	if v.online && v.visible {
		return v.p.AppID
	}
	return ""
}

func (v presenceView) lastActive() string {
	if v.visible && !v.p.UpdatedAt.IsZero() {
		return scalar(unix(v.p.UpdatedAt))
	}
	return ""
}

func (v presenceView) obj() any {
	if v.p.ID == "" || !v.visible {
		return nil
	}
	o := v.x.presenceObj(v.p, v.joinable)
	o["is_current"], o["presence"], o["vr_last_active_time"] = v.online, v.line, unix(v.p.UpdatedAt)
	return o
}

// presenceObj is a "deeplink target": something the viewer can travel to.
// Session ids are only exposed when the viewer may join.
func (x *exec) presenceObj(p store.Presence, joinable bool) Obj {
	o := x.targetObj(p.ID, p.AppID, p.Destination, p.Deeplink, joinable, func() any { return x.userByUUID(p.UserID) })
	o["is_joinable"] = joinable
	o["joinable_reason"] = "NONE"
	if joinable {
		o["joinable_reason"] = "DIRECT_JOIN"
		o["lobby_session_id"], o["match_session_id"] = p.Lobby, p.Match
	}
	o["joinable_start_time"] = unix(p.UpdatedAt)
	return o
}

func (x *exec) historyObj(r store.Record) Obj {
	o := x.targetObj(r.ID, r.Subject, scalar(r.Data["destination"]), scalar(r.Data["deeplink"]), false, nil)
	o["is_current"] = false
	o["lobby_session_id"], o["match_session_id"] = scalar(r.Data["lobby"]), scalar(r.Data["match"])
	return o
}

func (x *exec) targetObj(id, appID, dest, deeplink string, canTravel bool, owner func() any) Obj {
	app := func() any { return x.appByID(appID) }
	apps := func() any {
		if a, ok := app().(Obj); ok {
			return []Obj{a}
		}
		return []Obj{}
	}
	params, _ := json.Marshal(map[string]any{"deeplink_message": deeplink, "destination_api_name": dest})
	icon := func() any {
		if a, ok := app().(Obj); ok {
			return a["icon_image"]
		}
		return nil
	}
	o := Obj{"__typename": "OculusPresence", "id": id, "application_id": appID, "destination_api_name": dest, "destination_id": dest,
		"deeplink_message_for_deeplink_target": deeplink, "launch_params_as_json_string": string(params), "travel_api_supported": true,
		"name_for_deeplink_target_website": dest, "location": dest, "is_inviter_joinable": canTravel,
		"application": app, "vr_apps_for_deeplink_target": apps, "icon_image_for_deeplink_target": icon, "icon_image_for_deeplink_target_website": icon,
		"hero_image_for_deeplink_target_website": icon, "landscape_image_for_deeplink_target": icon, "square_image_for_deeplink_target": icon,
		"destination": func() any { return x.destObj(appID, dest) }, "vr_destination": func() any { return x.destObj(appID, dest) }}
	if owner != nil {
		o["owner"], o["creator"] = owner, owner
	}
	travel := func() any {
		if !canTravel {
			return nil
		}
		return o
	}
	o["if_viewer_can_travel"] = travel
	o["deeplink_target"], o["vr_deeplink_target"] = func() any { return o }, func() any { return o }
	o["travel_blocking_dialog"] = func() any {
		if canTravel {
			return nil
		}
		btn := Obj{"action": "DISMISS", "text": "OK", "deeplink_uri": "", "deeplink_package_name": "", "user_id": ""}
		return Obj{"title": "Can't join", "content": "This session isn't open to you right now.", "joinability_check_result": "INVITER_NOT_JOINABLE", "primary_button": btn, "secondary_button": nil}
	}
	return o
}

func (x *exec) destObj(appID, api string) any {
	if api == "" {
		return nil
	}
	return Obj{"__typename": "ApplicationDestination", "id": api, "api_name": api, "destination_id": api, "destination_display_name": api, "destination_name": api, "name": api,
		"application_id": appID, "last_visit_time": 0, "max_group_launch_capacity": 8, "horizon_world": nil, "horizon_event": nil,
		"image": "", "application": func() any { return x.appByID(appID) }}
}

func (x *exec) homeObj(u store.User) any {
	st := stateObj(x.stateOf(u.ID), "home")
	open, _ := st["is_open"].(bool)
	return Obj{"id": u.OculusID, "is_open": open, "environment_config": Obj{"source_environment_app": nil}, "square_image_for_deeplink_target": nil}
}

// ---------- groups and parties ----------

// canSeeGroup: members and invitees always, everyone else only when public.
func (x *exec) groupRole(g store.Group) string {
	if x.viewer == nil {
		return ""
	}
	r, err := x.s.Store.GroupRole(x.ctx, g.ID, x.viewer.ID)
	x.fail(err)
	return r
}

func isMember(role string) bool { return role == "admin" || role == "member" }

func (x *exec) groupObj(g store.Group) any {
	role := x.groupRole(g)
	if role == "banned" || (role == "" && !g.IsPublic) {
		return nil
	}
	return x.groupFields(g, role)
}

func (x *exec) groupFields(g store.Group, role string) Obj {
	member := isMember(role)
	users := func(roles ...string) func() any {
		return func() any { return conn(x.users(x.s.Store.GroupUsers(x.ctx, g.ID, roles...))) }
	}
	members := users("admin", "member")
	o := Obj{"__typename": "XOCGroup", "id": g.ID, "message_thread_id": func() any { return x.threadID(g) }, "thread_id": func() any { return x.threadID(g) }, "name": g.Name, "group_name": g.Name, "description": g.Description,
		"is_public": g.IsPublic, "is_one_to_one": g.IsDirect, "requires_approval_to_join": g.RequiresApproval, "max_call_participants": 8,
		"is_viewer_in_group": member, "is_viewer_invited_to_group": role == "invited", "has_viewer_requested_to_join": role == "pending",
		"viewer_group_status": groupStatus(role), "is_full": false, "is_approval_queue_full": false, "should_show_warning": false,
		"default_link_image_preview": g.ImageURL, "group_thread_image": image(g.ImageURL), "blocked_user_aliases": []any{},
		"users": members, "participants": members, "admins": users("admin"), "destinations": conn(nil), "home_instance": nil,
		"public_group_details": Obj{"creator_user_type": "PRODUCTION", "has_custom_image": g.ImageURL != "", "has_default_leaderboard": false, "is_mature": false,
			"application_grouping": func() any {
				if a, ok := x.appByID(g.AppID).(Obj); ok {
					return conn([]Obj{x.groupingObj(a)})
				}
				return conn(nil)
			}, "worlds": conn(nil)},
	}
	o["online_user_count"] = func() any {
		us, err := x.s.Store.GroupUsers(x.ctx, g.ID, "admin", "member")
		x.fail(err)
		n := 0
		for _, u := range us {
			if x.presenceOf(u, false, x.relation(u.ID)).online {
				n++
			}
		}
		return n
	}
	party := func() (store.Party, bool) {
		p, err := x.s.Store.PartyByGroup(x.ctx, g.ID)
		return p, x.ok(err)
	}
	o["party"] = func() any {
		if p, ok := party(); ok && member {
			return x.partyObj(p)
		}
		return nil
	}
	o["call_joinability_status"] = "ERROR_NO_PARTY"
	if member {
		o["call_joinability_status"] = "CAN_JOIN"
	}
	o["call_participants"] = func() any {
		if p, ok := party(); ok && member {
			return x.users(x.s.Store.PartyUsers(x.ctx, p.ID, "joined"))
		}
		return []Obj{}
	}
	o["has_active_member"] = func() any {
		if p, ok := party(); ok {
			us, err := x.s.Store.PartyUsers(x.ctx, p.ID, "joined")
			return x.ok(err) && len(us) > 0
		}
		return false
	}
	o["inviter"] = func() any { return x.userByUUID(g.Creator) }
	if member {
		o["shareable_link"] = x.s.link("/join/"+g.LinkHash, nil)
		o["link_hash"] = g.LinkHash
	}
	if role == "admin" {
		o["pending_users"], o["banned_users"] = users("pending"), users("banned")
		o["join_requests"] = func() any {
			out := []Obj{}
			for _, u := range x.users(x.s.Store.GroupUsers(x.ctx, g.ID, "pending")) {
				out = append(out, Obj{"new_member": u})
			}
			return out
		}
		o["join_requests_count"] = func() any {
			us, err := x.s.Store.GroupUsers(x.ctx, g.ID, "pending")
			x.fail(err)
			return len(us)
		}
	}
	return o
}

func groupStatus(role string) string {
	switch role {
	case "admin", "member":
		return "VIEWER_IS_MEMBER"
	case "invited":
		return "VIEWER_NOT_A_MEMBER_INVITED"
	case "pending":
		return "VIEWER_NOT_A_MEMBER_REQUESTED"
	}
	return "VIEWER_NOT_A_MEMBER"
}

func (x *exec) partyObj(p store.Party) any {
	if x.viewer == nil {
		return nil
	}
	g, err := x.s.Store.GroupByID(x.ctx, p.GroupID)
	if !x.ok(err) {
		return nil
	}
	list := func(state string) func() any {
		return func() any {
			c := conn(x.users(x.s.Store.PartyUsers(x.ctx, p.ID, state)))
			for _, e := range c["edges"].([]Obj) {
				e["time_invited"] = nil
			}
			return c
		}
	}
	blocked := func(state string) func() any {
		return func() any {
			us, err := x.s.Store.PartyUsers(x.ctx, p.ID, state)
			x.fail(err)
			out := []Obj{}
			for _, u := range us {
				if x.relation(u.ID).blocked() {
					out = append(out, x.userObj(u))
				}
			}
			return conn(out)
		}
	}
	o := Obj{"__typename": "Party", "id": p.ID, "join_policy": p.JoinPolicy, "vr_join_policy": p.JoinPolicy, "max_size": p.MaxSize,
		"has_anchored_home_instance": false, "anchored_home_instance": nil, "party_group_launch": nil, "party_invite_activity": nil,
		"system_route_params_mobile": "", "call_door": Obj{"id": p.ID}, // joined by the party's own ID
		"party_blocked_users": blocked("joined"), "party_blocked_invited_users": blocked("invited"),
		"party_leader": func() any { return x.userByUUID(p.Leader) }, "vr_party_leader": func() any { return x.userByUUID(p.Leader) }}
	role := x.groupRole(g)
	inviter, err := x.s.Store.PartyInviter(x.ctx, p.ID, x.viewer.ID)
	x.fail(err)
	in := isMember(role) || inviter != ""
	o["vr_can_viewer_join"] = in || p.JoinPolicy == "DIRECT_JOIN"
	o["invited_by"] = func() any { return x.userByUUID(inviter) }
	if in {
		o["group"] = func() any { return x.groupFields(g, role) }
		o["call_door"] = Obj{"id": p.ID}
		o["party_users"], o["vr_party_users"] = list("joined"), list("joined")
		o["invited_users"], o["vr_invited_users"] = list("invited"), list("invited")
	}
	return o
}

func (x *exec) invitedParties(u store.User) Obj {
	ps, err := x.s.Store.InvitedParties(x.ctx, u.ID)
	x.fail(err)
	nodes := []Obj{}
	for _, p := range ps {
		if o, ok := x.partyObj(p).(Obj); ok {
			nodes = append(nodes, o)
		}
	}
	return conn(nodes)
}
