package graphapi

import (
	"encoding/base64"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/quest-private/meta-backend/internal/store"
)

// onUser builds a mutation that acts on one other user.
func onUser(keys []string, f func(x *exec, u, t *store.User) any) rootFunc {
	return authed(func(x *exec, u *store.User) any {
		if x.str(keys...) == "" {
			return x.unresolved("target user")
		}
		t := x.target(keys...)
		if t == nil || t.ID == u.ID {
			return nil
		}
		return f(x, u, t)
	})
}

var (
	requesterKeys = []string{"follow_requester", "requester_id", "target_user_id", "user_id"}
	blockKeys     = []string{"oc_user_id", "blocked_user_id", "blockee_id", "user_id", "target_user_id", "userId", "userID"}
	hideKeys      = []string{"user_id", "target_user_id", "hidden_user_id", "userId"}
	contactKeys   = []string{"targetId", "target_id", "target_user_id", "user_id"}
)

func (x *exec) requestFollow(u *store.User, t store.User) bool {
	r := x.relation(t.ID)
	if x.err != nil || r.blocked() || r.out[store.EdgeFollow] {
		return x.err == nil && !r.blocked()
	}
	kind := store.EdgeFollow
	if x.isPrivate(t.ID) {
		kind = store.EdgeFollowRequest
	}
	x.fail(x.s.Store.AddEdge(x.ctx, u.ID, t.ID, kind))
	if x.err != nil {
		return false
	}
	name := firstNonEmpty(u.DisplayName, u.Username)
	switch {
	case r.out[kind]: // asked before
	case kind == store.EdgeFollowRequest:
		x.s.brief(x.ctx, t, "FOLLOW_REQUEST", u.ID, name, "Wants to follow you", peopleLink)
	case r.in[store.EdgeFollow]:
		x.s.Notify(x.ctx, t.ID, "FOLLOW", name, "Follows you back. You’re friends now.", peopleLink, map[string]any{"web": "/people/" + u.Username})
	default:
		x.s.Notify(x.ctx, t.ID, "FOLLOW", name, "Follows you now", peopleLink, map[string]any{"web": "/people/" + u.Username})
	}
	return true
}

const peopleLink = "systemux://aui-people-blended"

// acceptFollow lets t follow u, if t asked to.
func (x *exec) acceptFollow(u *store.User, t store.User) bool {
	asked := x.relation(t.ID).in[store.EdgeFollowRequest]
	if !x.ok(x.s.Store.PromoteEdge(x.ctx, t.ID, u.ID, store.EdgeFollowRequest, store.EdgeFollow)) {
		return false
	}
	if asked {
		x.s.Notify(x.ctx, t.ID, "FOLLOW_ACCEPTED", firstNonEmpty(u.DisplayName, u.Username), "Accepted your follow request", peopleLink, map[string]any{"web": "/people/" + u.Username})
	}
	return true
}

func (x *exec) forEachTarget(u *store.User, keys []string, f func(t store.User) bool) any {
	if len(x.strs(keys...)) == 0 {
		return x.unresolved("target users")
	}
	out := []Obj{}
	for _, t := range x.targets(keys...) {
		if t.ID != u.ID && f(t) {
			out = append(out, x.userObj(t))
		}
	}
	return out
}

var aliasRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,28}[A-Za-z0-9]$`)

// ValidAlias reports whether a name may be used as a username.
func ValidAlias(name string) bool { return aliasRE.MatchString(name) }

func (x *exec) saveNames(u *store.User, username, display string) bool {
	x.fail(x.s.Store.UpdateUserNames(x.ctx, u.ID, username, display))
	if x.err != nil {
		return false
	}
	fresh, err := x.s.Store.UserByID(x.ctx, u.ID)
	if x.ok(err) {
		*u = fresh
	}
	return x.err == nil
}

func (x *exec) savePhoto(u *store.User) {
	// Only pictures hosted here: never point other clients at a foreign URL.
	id := x.str("oid", "profile_photo_id", "photo_id", "media_id")
	if p, ok := strings.CutPrefix(x.str("uri", "profile_photo_uri"), x.s.PublicBaseURL+"/media/"); ok {
		id, _, _ = strings.Cut(p, "?")
	}
	uri := x.publish(id)
	if uri == "" {
		x.unresolved("profile photo")
		return
	}
	x.setState(u.ID, "photo_uri", uri)
}

var socialRoots = map[string]rootFunc{
	// ----- follows -----
	"xoc_follow_requests_send": authed(func(x *exec, u *store.User) any {
		return Obj{"sent_follow_requestees": x.forEachTarget(u, []string{"follow_requestee", "follow_requestees", "target_user_id", "targetId", "user_ids"}, func(t store.User) bool { return x.requestFollow(u, t) })}
	}),
	"xoc_follow_request_cancel_list": authed(func(x *exec, u *store.User) any {
		return Obj{"profiles_with_canceled_follow_requests": x.forEachTarget(u, []string{"ids_with_follow_requests_to_cancel", "follow_requestees", "follow_requestee", "userIds", "target_user_id"}, func(t store.User) bool {
			_, err := x.s.Store.RemoveEdge(x.ctx, u.ID, t.ID, store.EdgeFollowRequest)
			return x.ok(err)
		})}
	}),
	"xoc_unfollow_list": authed(func(x *exec, u *store.User) any {
		return Obj{"unfollowed": x.forEachTarget(u, []string{"followed_users", "followed_user", "followed", "target_user_id", "user_ids"}, func(t store.User) bool {
			_, err := x.s.Store.RemoveEdge(x.ctx, u.ID, t.ID, store.EdgeFollow)
			return x.ok(err)
		})}
	}),
	"xoc_follow_request_accept": onUser(requesterKeys, func(x *exec, u, t *store.User) any {
		if !x.acceptFollow(u, *t) {
			return nil
		}
		o := Obj{"sent_follow_requestee": nil}
		if x.boolean(false, "should_follow_back_requestee", "follow_back") && x.requestFollow(u, *t) {
			o["sent_follow_requestee"] = x.userObj(*t)
		}
		o["accepted_follow_requester"] = x.userObj(*t)
		return o
	}),
	"xoc_follow_request_reject": onUser(requesterKeys, func(x *exec, u, t *store.User) any {
		_, err := x.s.Store.RemoveEdge(x.ctx, t.ID, u.ID, store.EdgeFollowRequest)
		x.fail(err)
		return Obj{"rejected_follow_requester": x.userObj(*t)}
	}),
	// The client names the follower being removed "followed_user".
	"xoc_follower_remove": onUser([]string{"followed_user", "follower", "follower_id", "target_user_id", "user_id"}, func(x *exec, u, t *store.User) any {
		_, err := x.s.Store.RemoveEdge(x.ctx, t.ID, u.ID, store.EdgeFollow)
		x.fail(err)
		return Obj{"removed_follower": x.userObj(*t)}
	}),
	"follower_requests_set_all_seen": authed(func(x *exec, u *store.User) any {
		x.fail(x.s.Store.MarkRequestsSeen(x.ctx, u.ID))
		return x.viewerResult()
	}),
	"xoc_oc_user_follower_requests_subscribe": authed(func(x *exec, u *store.User) any { return Obj{"user": x.userObj(*u)} }),
	"fetch__XOCFollowRequestsSocialContext":   authed(func(x *exec, u *store.User) any { return Obj{"user": x.userObj(*u)} }),
	"fetch__XOCFollowsTabSocialContext":       authed(func(x *exec, u *store.User) any { return Obj{"user": x.userObj(*u)} }),
	"fetch__XOCNearbyTabSocialContext":        authed(func(x *exec, u *store.User) any { return Obj{"user": x.userObj(*u)} }),
	"xoc_autofollow_modal_enable_autofollow":  authed(func(x *exec, u *store.User) any { x.setState(u.ID, "autofollow", true); return x.viewerResult() }),
	"should_show_outbound_warning":            constant(false),
	"increment_u18_follow_confirm_seen_times": authed(func(x *exec, u *store.User) any { return x.viewerResult() }),

	// ----- approved contacts -----
	"xoc_create_youth_social_connection_request": onUser(contactKeys, func(x *exec, u, t *store.User) any {
		if x.relation(t.ID).blocked() {
			return nil
		}
		x.fail(x.s.Store.AddEdge(x.ctx, u.ID, t.ID, store.EdgeApprovedContact))
		return Obj{"youth_social_connection_request": Obj{"target": x.userObj(*t)}}
	}),
	"xoc_cancel_youth_social_connection_pending_request": onUser(contactKeys, func(x *exec, u, t *store.User) any {
		_, err := x.s.Store.RemoveEdge(x.ctx, u.ID, t.ID, store.EdgeApprovedContact)
		x.fail(err)
		return Obj{"youth_social_connection_request": Obj{"target": x.userObj(*t)}}
	}),
	"xoc_remove_approved_contacts": authed(func(x *exec, u *store.User) any {
		removed := x.forEachTarget(u, []string{"target_user_id", "approved_contacts", "user_ids"}, func(t store.User) bool {
			_, err := x.s.Store.RemoveEdge(x.ctx, u.ID, t.ID, store.EdgeApprovedContact)
			return x.ok(err)
		})
		return Obj{"removed_approved_contacts": removed, "vr_profile_with_approved_contacts": x.userObj(*u)}
	}),

	// ----- blocks -----
	"user_block":      onUser(blockKeys, blockUser),
	"fb_block":        onUser(blockKeys, blockUser),
	"messenger_block": onUser(blockKeys, blockUser),
	"user_unblock":    onUser(blockKeys, unblockUser),
	"fb_unblock":      onUser(blockKeys, unblockUser),

	// ----- suggestions -----
	"people_you_may_know_hide_user": onUser(hideKeys, func(x *exec, u, t *store.User) any {
		x.fail(x.s.Store.AddEdge(x.ctx, u.ID, t.ID, store.EdgeHideSuggestion))
		return Obj{"hidden_user": x.userObj(*t)}
	}),
	"xoc_dismiss_recently_met_user": onUser(hideKeys, func(x *exec, u, t *store.User) any {
		x.fail(x.s.Store.AddEdge(x.ctx, u.ID, t.ID, store.EdgeHideMet))
		return success
	}),
	"xoc_dismiss_people_navigator_nux": authed(func(x *exec, u *store.User) any { x.setState(u.ID, "seen.people_nux", true); return x.viewerResult() }),

	// ----- profile -----
	"set_biography_user": authed(func(x *exec, u *store.User) any {
		bio, ok := x.args["biography"].(string)
		if !ok {
			return x.unresolved("biography")
		}
		if utf8.RuneCountInString(bio) > 500 {
			bio = string([]rune(bio)[:500])
		}
		x.setState(u.ID, "biography", bio)
		return Obj{"user": func() any { return x.userObj(*u) }}
	}),
	"change_handle_user": authed(func(x *exec, u *store.User) any {
		name := strings.TrimSpace(x.str("handle", "display_name", "name"))
		if name == "" || utf8.RuneCountInString(name) > 60 {
			return x.unresolved("handle")
		}
		x.saveNames(u, "", name)
		return x.viewerResult()
	}),
	"user_username_change": authed(func(x *exec, u *store.User) any {
		name := x.str("username", "alias")
		if !aliasRE.MatchString(name) {
			return x.unresolved("username")
		}
		x.saveNames(u, name, "")
		return x.viewerResult()
	}),
	"update_duplicate_alias_status": authed(func(x *exec, u *store.User) any { return Obj{"user": x.userObj(*u)} }),
	"user_profile_photo_change":     authed(func(x *exec, u *store.User) any { x.savePhoto(u); return x.viewerResult() }),
	"premade_profile_photos": func(x *exec) any {
		if x.relay {
			return []Obj{}
		}
		return conn(nil)
	},
	"user_profile_background_change_temporary": authed(func(x *exec, u *store.User) any {
		if h := x.str("temporary_file_handle"); h != "" {
			if uri := x.publish(h); uri != "" {
				x.setState(u.ID, "background", map[string]any{"type": "IMAGE", "uri": uri, "color": "#1C2B33"})
			}
		}
		return Obj{"user": x.userObj(*u)}
	}),
	"xoc_id_from_user_alias": func(x *exec) any {
		if x.user() == nil {
			return nil
		}
		if t := x.target("username", "alias", "profile", "user_alias"); t != nil {
			return t.OculusID
		}
		return nil
	},
	"xoc_create_mr_profile_nux": authed(func(x *exec, u *store.User) any {
		n := stateObj(x.stateOf(u.ID), "profile_nux")
		if t := x.str("nux_type"); t != "" {
			n[t] = x.str("interaction_type")
			x.setState(u.ID, "profile_nux", n)
		}
		return Obj{"mr_profile_nux": func() any { return x.profileNux(u.ID) }}
	}),
	"add_favorites_vr_profile_with_favorite_lists":    authed(func(x *exec, u *store.User) any { return x.favorite(u, true) }),
	"remove_favorites_vr_profile_with_favorite_lists": authed(func(x *exec, u *store.User) any { return x.favorite(u, false) }),
	"xoc_set_avatar_pose_type_vr_profile_with_avatar_features": authed(func(x *exec, u *store.User) any {
		x.setState(u.ID, "avatar_pose", x.str("pose_type", "avatar_pose_type", "pose"))
		return Obj{"vr_profile_with_avatar_features": x.userObj(*u)}
	}),
	"assign_avatar": authed(func(x *exec, u *store.User) any {
		id := x.str("avatar_id", "avatarId", "id")
		if id == "" {
			return x.unresolved("avatar_id")
		}
		x.setState(u.ID, "avatar_id", id)
		return success
	}),
	"community_standards_and_legal_policies_strings": constant(Obj{"standard_and_policy_links": []Obj{}}),

	// ----- privacy -----
	"privacy_concept_set_privacy": authed(func(x *exec, u *store.User) any {
		key, val := x.str("privacy_concept", "concept"), x.str("base_state", "selected_value")
		known := false
		for _, p := range privacySettings {
			known = known || p.key == key
		}
		if !known || val == "" {
			return x.unresolved("privacy_concept/base_state")
		}
		x.setState(u.ID, "privacy."+key, val)
		me := func() Obj {
			o := x.userObj(*u)
			// These aliases select one privacy setting each.
			o["rich_presence"] = x.privacyList(u.ID, "CURRENT_ACTIVITY")
			return o
		}
		v, _ := x.viewerObj().(Obj)
		return Obj{"salsa_request_denied": nil, "user": func() any { return me() }, "viewer": v}
	}),
	"xoc_user_privacy_update_subscribe": authed(func(x *exec, u *store.User) any { return x.viewerResult() }),
	"activeStatus":                      authed(func(x *exec, u *store.User) any { return x.privacyList(u.ID, "ACTIVE_STATUS") }),
	"mark_privacy_banner_impression_vr_profile_with_privacy_settings": authed(func(x *exec, u *store.User) any {
		x.setState(u.ID, "seen.privacy_banner", true)
		return x.viewerResult()
	}),
	"mark_privacy_upsell_impression_vr_profile_with_privacy_settings": authed(func(x *exec, u *store.User) any {
		x.setState(u.ID, "seen.privacy_upsell", true)
		return x.viewerResult()
	}),

	// ----- lookups -----
	"user_or_blocked_user": lookupUser, "user": lookupUser, "user_by_id": lookupUser, "userByScopedID": lookupUser,
	"users_by_ids": authed(func(x *exec, u *store.User) any { return x.users(x.targets("user_ids", "userIds", "ids"), nil) }),
	"user_or_blocked_users": authed(func(x *exec, u *store.User) any {
		return x.users(x.targets("user_ids", "userIds", "ids", "participantIDs"), nil)
	}),
	"xoc_oc_from_proxy_user": authed(func(x *exec, u *store.User) any {
		return Obj{"users": conn(x.users(x.targets("userID", "user_ids", "proxy_user_ids", "ids"), nil))}
	}),
	"xoc_oc_or_blocked_from_proxy_user": authed(func(x *exec, u *store.User) any {
		return x.users(x.targets("participantIDs", "proxy_user_ids", "user_ids", "ids"), nil)
	}),
	"messenger_contacts": authed(func(x *exec, u *store.User) any { return x.page(x.search(u)) }),
	"userSearch": authed(func(x *exec, u *store.User) any {
		nodes := []Obj{}
		for _, o := range x.search(u) {
			nodes = append(nodes, Obj{"user": o})
		}
		return Obj{"results": x.page(nodes)}
	}),
	"node": authed(func(x *exec, u *store.User) any {
		return x.node(x.str("node_id", "id", "user_id", "userId", "app_id", "group_id"))
	}),
	"nodes": authed(func(x *exec, u *store.User) any { return x.nodes() }),

	// ----- reports -----
	"user_abuse_report_create": authed(func(x *exec, u *store.User) any {
		t := x.target("reportee_id", "reportee", "user_id")
		subject := ""
		if t != nil {
			subject = t.ID
		}
		r, _ := x.put("abuse_report", u.ID, subject, "RECEIVED", map[string]any{"reason": x.str("report_reason", "reason"), "entrypoint": x.str("entrypoint", "source"), "session_id": x.str("session_id")})
		return Obj{"user_abuse_report": Obj{"__typename": "UserAbuseReport", "id": r.ID}}
	}),
	"create_messenger_abuse_report": authed(func(x *exec, u *store.User) any {
		t := x.target("reportee", "reportee_id")
		subject := ""
		if t != nil {
			subject = t.ID
		}
		r, _ := x.put("abuse_report", u.ID, subject, "RECEIVED", map[string]any{"reason": x.str("reason"), "entrypoint": x.str("source"), "thread": x.str("thread")})
		return Obj{"messenger_abuse_report": Obj{"__typename": "MessengerAbuseReport", "id": r.ID}}
	}),
	"xoc_in_app_feedback_create": authed(func(x *exec, u *store.User) any {
		r, _ := x.put("feedback", u.ID, x.str("app_id"), "RECEIVED", map[string]any{"description": x.str("description"), "version": x.str("app_binary_version")})
		return Obj{"in_app_feedback": Obj{"id": r.ID}}
	}),
}

var lookupUser rootFunc = authed(func(x *exec, u *store.User) any {
	t := x.target("possiblyScopedSdkUserID", "user_id", "userId", "userID", "oc_user_id", "target_user_id", "id")
	if t == nil {
		return nil
	}
	return x.userObj(*t)
})

func blockUser(x *exec, u, t *store.User) any {
	x.fail(x.s.Store.Block(x.ctx, u.ID, t.ID))
	r := x.viewerResult()
	r["messaging_actor"] = func() any { return x.userObj(*t) }
	return r
}

func unblockUser(x *exec, u, t *store.User) any {
	_, err := x.s.Store.RemoveEdge(x.ctx, u.ID, t.ID, store.EdgeBlock)
	x.fail(err)
	r := x.viewerResult()
	r["user_id"] = t.OculusID
	return r
}

func (x *exec) search(u *store.User) []Obj {
	q := strings.TrimSpace(x.str("query", "query_param", "search_query", "alias", "name"))
	if q == "" {
		return nil
	}
	return x.users(x.s.Store.SearchUsers(x.ctx, u.ID, q, maxPage))
}

func (x *exec) favorite(u *store.User, add bool) any {
	ids := x.strs("app_ids", "application_ids", "app_id", "application_id", "item_id")
	if len(ids) == 0 {
		return x.unresolved("app id")
	}
	f := stateObj(x.stateOf(u.ID), "favorite_apps")
	for _, id := range ids {
		if add {
			f[id] = true
		} else {
			delete(f, id)
		}
	}
	x.setState(u.ID, "favorite_apps", f)
	return Obj{"vr_profile_with_favorite_lists": Obj{"if_viewer_can_edit_favorites_list": Obj{"id": u.OculusID}}}
}

// node resolves a global id of any type.
func (x *exec) node(id string) any {
	if id == "" {
		return nil
	}
	s := x.s.Store
	if u, err := s.UserByOculusID(x.ctx, id); err == nil && !u.Disabled {
		return x.userObj(u)
	}
	if a, err := s.AppByID(x.ctx, id); err == nil && x.visible(a) {
		o := x.appObj(a)
		o["channel_name"] = x.appChannel(a.ID)
		return o
	}
	if g, err := s.GroupByID(x.ctx, id); err == nil {
		return x.groupObj(g)
	}
	if p, err := s.PartyByID(x.ctx, id); err == nil {
		return x.partyObj(p)
	}
	if o := x.travelTarget(id); o != nil {
		return o
	}
	if x.relay {
		return x.storeNode(id)
	}
	return nil
}

func (x *exec) nodes() any {
	ids := x.strs("entitlement_ids", "app_ids", "appIds", "item_ids", "userIds", "user_ids", "ids", "node_ids")
	if len(ids) > maxPage {
		ids = ids[:maxPage]
	}
	out := []Obj{}
	for _, id := range ids {
		if o, ok := x.node(id).(Obj); ok {
			out = append(out, o)
		}
	}
	return out
}

func cursorID(prefix, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(prefix + ":" + id))
}
