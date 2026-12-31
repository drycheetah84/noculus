package graphapi

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/quest-private/meta-backend/internal/store"
)

var groupKeys = []string{"group_id", "groupID", "groupId", "thread_id", "threadID", "threadId", "thread_key", "oc_thread_id", "message_thread_id", "id"}

func (x *exec) group(keys ...string) (store.Group, string, bool) {
	if len(keys) == 0 {
		keys = groupKeys
	}
	id := x.str(keys...)
	if id == "" {
		return store.Group{}, "", false
	}
	g, err := x.byThread(id)
	if !x.ok(err) {
		return g, "", false
	}
	return g, x.groupRole(g), x.err == nil
}

// byThread finds a group by its ID or by the key of its thread. The thread of
// a 1:1 chat has the other person's ID, as in the headset's chat database.
func (x *exec) byThread(id string) (store.Group, error) {
	g, err := x.s.Store.GroupByID(x.ctx, id)
	if x.viewer == nil || !errors.Is(err, store.ErrNotFound) {
		return g, err
	}
	t, err := x.s.Store.UserByOculusID(x.ctx, id)
	if err != nil {
		return g, err
	}
	if t.ID == x.viewer.ID {
		return g, store.ErrNotFound
	}
	return x.s.Store.DirectGroup(x.ctx, x.viewer.ID, t.ID)
}

func (x *exec) threadID(g store.Group) string {
	if g.IsDirect && x.viewer != nil {
		us, err := x.s.Store.GroupUsers(x.ctx, g.ID, "admin", "member")
		x.fail(err)
		for _, t := range us {
			if t.ID != x.viewer.ID {
				return t.OculusID
			}
		}
	}
	return g.ID
}

// asAdmin runs f when the viewer administers the group in the request.
func asAdmin(f func(x *exec, u *store.User, g store.Group) any) rootFunc {
	return authed(func(x *exec, u *store.User) any {
		g, role, ok := x.group()
		if !ok || role != "admin" {
			return nil
		}
		return f(x, u, g)
	})
}

func asMember(f func(x *exec, u *store.User, g store.Group) any) rootFunc {
	return authed(func(x *exec, u *store.User) any {
		g, role, ok := x.group()
		if !ok || !isMember(role) {
			return nil
		}
		return f(x, u, g)
	})
}

// invitees filters requested users down to those who accept invites from u.
func (x *exec) invitees(u *store.User, keys ...string) []store.User {
	out := []store.User{}
	for _, t := range x.targets(keys...) {
		r := x.relation(t.ID)
		if t.ID != u.ID && !r.blocked() && allowedBy(x.privacy(t.ID, "INVITE_DISCOVERABILITY"), false, r) {
			out = append(out, t)
		}
	}
	return out
}

func ids(us []store.User) []string {
	out := make([]string, 0, len(us))
	for _, u := range us {
		out = append(out, u.ID)
	}
	return out
}

func (x *exec) showGroup(g store.Group) func() any {
	return func() any {
		f, err := x.s.Store.GroupByID(x.ctx, g.ID)
		if !x.ok(err) {
			return Obj{"id": g.ID}
		}
		return x.groupObj(f)
	}
}

func (x *exec) sendMessage() any {
	g, role, ok := x.group()
	if !ok || !isMember(role) {
		return Obj{"success": false}
	}
	body := x.str("message", "textMessage", "sensitive_string_value", "text")
	if m, ok := x.args["message"].(map[string]any); ok {
		body = scalar(m["sensitive_string_value"])
	}
	if m, ok := x.args["textMessage"].(map[string]any); ok {
		body = scalar(m["sensitive_string_value"])
	}
	sticker := x.str("stickerId", "sticker_id")
	if strings.TrimSpace(body) == "" && sticker == "" {
		x.unresolved("message text")
		return Obj{"success": false}
	}
	if len(body) > 20000 {
		return Obj{"success": false}
	}
	if g.IsDirect { // a 1:1 thread closes when either side blocks the other
		us, err := x.s.Store.GroupUsers(x.ctx, g.ID, "admin", "member")
		x.fail(err)
		for _, t := range us {
			if x.relation(t.ID).blocked() {
				return Obj{"success": false}
			}
		}
	}
	_, err := x.s.send(x.ctx, g, x.viewer.ID, body, sticker)
	x.fail(err)
	return success
}

func (x *exec) party() (store.Party, bool) {
	id := x.str("party_id", "partyId", "id")
	if id == "" {
		p, err := x.s.Store.CurrentParty(x.ctx, x.viewer.ID)
		return p, x.ok(err)
	}
	p, err := x.s.Store.PartyByID(x.ctx, id)
	return p, x.ok(err)
}

func (x *exec) inParty(p store.Party, uid string) bool {
	us, err := x.s.Store.PartyUsers(x.ctx, p.ID, "joined")
	x.fail(err)
	return contains(ids(us), uid)
}

var groupRoots = map[string]rootFunc{
	"fetch__XOCGroup": authed(func(x *exec, u *store.User) any {
		if g, _, ok := x.group(); ok {
			return x.groupObj(g)
		}
		return nil
	}),
	"vr_group": authed(func(x *exec, u *store.User) any {
		if g, _, ok := x.group(); ok {
			return x.groupObj(g)
		}
		return nil
	}),
	"communicator_message_thread": asMember(func(x *exec, u *store.User, g store.Group) any { return x.groupObj(g) }),
	"groups":                      authed(func(x *exec, u *store.User) any { return x.page(x.myGroups(u)) }),
	"vr_group_list": authed(func(x *exec, u *store.User) any {
		out := []Obj{}
		for _, g := range x.myGroups(u) {
			g := g
			out = append(out, Obj{"group": g, "group_name": g["name"], "participants": g["participants"], "has_active_member": g["has_active_member"]})
		}
		if n := x.integer(0, "num_groups"); n > 0 && n < len(out) {
			out = out[:n]
		}
		return Obj{"vr_group": out}
	}),
	"xoc_public_group_search": authed(func(x *exec, u *store.User) any {
		gs, err := x.s.Store.SearchPublicGroups(x.ctx, u.ID, x.str("query"), maxPage)
		x.fail(err)
		nodes := []Obj{}
		for _, g := range gs {
			g := g
			nodes = append(nodes, Obj{"group": func() any { return x.groupObj(g) }})
		}
		return x.page(nodes)
	}),
	"xoc_group_create": authed(func(x *exec, u *store.User) any {
		members := x.invitees(u, "oc_user_ids", "user_ids", "invitee_ids")
		direct := len(members) == 1 && x.str("name") == "" && !x.boolean(false, "is_public", "force_new_group")
		if direct {
			if g, err := x.s.Store.DirectGroup(x.ctx, u.ID, members[0].ID); err == nil {
				return Obj{"group": x.showGroup(g), "thread_id": x.threadID(g), "destination": nil}
			} else if !errors.Is(err, store.ErrNotFound) {
				x.fail(err)
				return nil
			}
		}
		g, err := x.s.Store.CreateGroup(x.ctx, store.Group{Name: clip(x.str("name"), 100), Description: clip(x.str("description"), 1000), IsPublic: x.boolean(false, "is_public"),
			RequiresApproval: x.boolean(false, "requires_approval_to_join"), IsDirect: direct, Creator: u.ID, AppID: x.str("application_grouping_id")}, ids(members))
		x.fail(err)
		return Obj{"group": x.showGroup(g), "thread_id": x.threadID(g), "destination": nil}
	}),
	"xoc_group_update": asAdmin(func(x *exec, u *store.User, g store.Group) any {
		if n := x.str("name"); n != "" {
			g.Name = clip(n, 100)
		}
		if d, ok := x.args["description"].(string); ok {
			g.Description = clip(d, 1000)
		}
		if a := x.str("application_grouping_id"); a != "" {
			g.AppID = a
		}
		g.RequiresApproval = x.boolean(g.RequiresApproval, "requires_approval_to_join")
		x.fail(x.s.Store.UpdateGroup(x.ctx, g))
		if !g.RequiresApproval && x.boolean(false, "should_add_approval_queue_as_participants_on_approval_off") {
			us, err := x.s.Store.GroupUsers(x.ctx, g.ID, "pending")
			x.fail(err)
			for _, t := range us {
				x.fail(x.s.Store.SetGroupRole(x.ctx, g.ID, t.ID, "member", u.ID))
			}
		}
		return Obj{"group": x.showGroup(g)}
	}),
	"xoc_group_delete": asAdmin(func(x *exec, u *store.User, g store.Group) any {
		x.fail(x.s.Store.DeleteGroup(x.ctx, g.ID))
		return Obj{"group": Obj{"id": g.ID}}
	}),
	"xoc_group_join": authed(func(x *exec, u *store.User) any {
		g, role, ok := x.group()
		if !ok || role == "banned" || (role == "" && !g.IsPublic) {
			return nil
		}
		if !isMember(role) {
			to := "member"
			if g.RequiresApproval && role != "invited" {
				to = "pending"
			}
			x.fail(x.s.Store.SetGroupRole(x.ctx, g.ID, u.ID, to, ""))
		}
		return Obj{"group": x.showGroup(g)}
	}),
	"xoc_group_request_self_cancel": authed(func(x *exec, u *store.User) any {
		g, role, ok := x.group()
		if ok && role == "pending" {
			x.fail(x.s.Store.RemoveGroupMember(x.ctx, g.ID, u.ID))
		}
		return Obj{"group": x.showGroup(g)}
	}),
	"xoc_group_request_approve_or_reject": asAdmin(func(x *exec, u *store.User, g store.Group) any {
		t := x.target("new_member_id", "user_id")
		if t == nil {
			return x.unresolved("new_member_id")
		}
		role, err := x.s.Store.GroupRole(x.ctx, g.ID, t.ID)
		if !x.ok(err) || role != "pending" {
			return nil
		}
		if x.boolean(false, "is_approve") {
			x.fail(x.s.Store.SetGroupRole(x.ctx, g.ID, t.ID, "member", u.ID))
		} else {
			x.fail(x.s.Store.RemoveGroupMember(x.ctx, g.ID, t.ID))
		}
		return Obj{"group": x.showGroup(g)}
	}),
	"xoc_group_add_participants": asMember(func(x *exec, u *store.User, g store.Group) any {
		if g.IsDirect {
			return nil // adding someone to a private 1:1 thread would expose its history
		}
		if len(x.strs("oc_user_ids", "user_ids", "participant_ids", "new_member_ids")) == 0 {
			return x.unresolved("participants")
		}
		for _, t := range x.invitees(u, "oc_user_ids", "user_ids", "participant_ids", "new_member_ids") {
			role, err := x.s.Store.GroupRole(x.ctx, g.ID, t.ID)
			x.fail(err)
			if role == "" || role == "pending" {
				x.fail(x.s.Store.SetGroupRole(x.ctx, g.ID, t.ID, "invited", u.ID))
			}
		}
		return Obj{"group": x.showGroup(g)}
	}),
	"xoc_public_group_ban":   asAdmin(func(x *exec, u *store.User, g store.Group) any { return x.setBan(u, g, true) }),
	"xoc_public_group_unban": asAdmin(func(x *exec, u *store.User, g store.Group) any { return x.setBan(u, g, false) }),
	"xoc_group_link_generate": asAdmin(func(x *exec, u *store.User, g store.Group) any {
		_, err := x.s.Store.RotateGroupLink(x.ctx, g.ID)
		x.fail(err)
		return Obj{"group": x.showGroup(g), "viewer": x.viewerObj()}
	}),
	// Holding the link is the invitation, so it also reveals a private group.
	"xoc_group_invite_link_details": authed(func(x *exec, u *store.User) any {
		h := x.str("linkHash", "link_hash", "hash")
		h = h[strings.LastIndex(h, "/")+1:]
		g, err := x.s.Store.GroupByLink(x.ctx, h)
		if !x.ok(err) {
			return nil
		}
		role := x.groupRole(g)
		if role == "banned" {
			return nil
		}
		if role == "" {
			x.fail(x.s.Store.SetGroupRole(x.ctx, g.ID, u.ID, "invited", ""))
			role = "invited"
		}
		return Obj{"group": x.groupFields(g, role)}
	}),
	"thread_presence": authed(func(x *exec, u *store.User) any {
		out := []Obj{}
		for _, id := range x.strs("thread_ids") {
			g, err := x.byThread(id)
			if x.ok(err) && isMember(x.groupRole(g)) {
				out = append(out, Obj{"thread_id": id, "has_active_member": x.groupFields(g, "member")["has_active_member"]})
			}
		}
		return Obj{"thread_presence": out, "thread_presence_thread_presence": out}
	}),

	// ----- messages -----
	"send_user_message":           authed(func(x *exec, u *store.User) any { return x.sendMessage() }),
	"send_message_to_thread":      authed(func(x *exec, u *store.User) any { return x.sendMessage() }),
	"send_text_message_to_thread": authed(func(x *exec, u *store.User) any { return x.sendMessage() }),

	// ----- parties -----
	"fetch__Party":       authed(fetchParty),
	"fetch_party":        authed(fetchParty),
	"oc_party_subscribe": authed(func(x *exec, u *store.User) any { return Obj{"current_party": x.userObj(*u)["current_party"]} }),
	"party_invite_multiple": authed(func(x *exec, u *store.User) any {
		p, ok := x.party()
		if !ok || !x.inParty(p, u.ID) {
			return nil
		}
		for _, t := range x.invitees(u, "invited_user_ids", "user_ids") {
			x.fail(x.s.inviteToParty(x.ctx, p.ID, t, u.ID))
		}
		return Obj{"party": func() any { return x.partyObj(p) }}
	}),
	"party_cancel_invite": authed(func(x *exec, u *store.User) any {
		p, ok := x.party()
		t := x.target("user_to_uninvite", "uninvited_user_id")
		if !ok || t == nil {
			return nil
		}
		by, err := x.s.Store.PartyInviter(x.ctx, p.ID, t.ID)
		x.fail(err)
		// Inviter and leader may withdraw it; the invitee may decline it.
		if by == u.ID || p.Leader == u.ID || t.ID == u.ID {
			x.fail(x.s.Store.CancelPartyInvite(x.ctx, p.ID, t.ID))
		}
		return Obj{"party": func() any { return x.partyObj(p) }}
	}),
	"party_leave": authed(func(x *exec, u *store.User) any {
		p, ok := x.party()
		if ok {
			x.fail(x.s.Store.LeaveParty(x.ctx, u.ID))
		}
		return Obj{"party": Obj{"id": p.ID}}
	}),
	"request_to_join": authed(func(x *exec, u *store.User) any {
		p, ok := x.party()
		if !ok {
			return x.unresolved("party")
		}
		x.put("join_request", u.ID, p.ID, "PENDING", nil)
		return x.viewerResult()
	}),
	"accept_request_to_join": authed(func(x *exec, u *store.User) any {
		p, ok := x.party()
		t := x.target("requester_id")
		if !ok || t == nil || !x.inParty(p, u.ID) {
			return nil
		}
		rs, err := x.s.Store.Records(x.ctx, "join_request", t.ID, p.ID, 1)
		if !x.ok(err) || len(rs) == 0 {
			return nil // nobody can be pulled in without having asked
		}
		x.fail(x.s.inviteToParty(x.ctx, p.ID, *t, u.ID))
		return Obj{"group_launch": nil, "viewer": x.viewerObj()}
	}),
	"xoc_oc_accept_recoordination": authed(func(x *exec, u *store.User) any { return success }),

	// ----- travel, launches and invites -----
	"deeplink_target": authed(func(x *exec, u *store.User) any { return x.travelOrNil() }),
	"xoc_send_travel_invite": authed(func(x *exec, u *store.User) any {
		return Obj{"group_launch": x.createLaunch(u, x.str("app_id"), x.str("dest_api_name", "destination_id"), x.str("group_id"), x.invitees(u, "invitee_ids"))}
	}),
	"xoc_group_invite": asMember(func(x *exec, u *store.User, g store.Group) any {
		us, err := x.s.Store.GroupUsers(x.ctx, g.ID, "admin", "member")
		x.fail(err)
		l := x.createLaunch(u, x.str("app_id", "application_id"), x.str("dest_api_name", "destination_id"), g.ID, us)
		return Obj{"deeplink_target": l, "group": x.showGroup(g)}
	}),
	"create_open_from_application_group_launch": authed(func(x *exec, u *store.User) any {
		return Obj{"group_launch": x.createLaunch(u, x.str("app_id", "application_id"), x.str("dest_api_name", "destination_id", "destination_api_name"), "", nil)}
	}),
	"group_launch":       authed(func(x *exec, u *store.User) any { return x.travelOrNil() }),
	"groupLaunch":        authed(func(x *exec, u *store.User) any { return x.travelOrNil() }),
	"fetch__GroupLaunch": authed(func(x *exec, u *store.User) any { return x.travelOrNil() }),
	"xoc_send_travel_notification": authed(func(x *exec, u *store.User) any {
		var us []store.User
		if t := x.target("target_user_id", "recipient_id", "user_id"); t != nil && !x.relation(t.ID).blocked() {
			us = []store.User{*t}
		}
		l, _ := x.createLaunch(u, x.str("app_id_launched", "app_id"), x.str("destination_id", "dest_api_name"), "", us).(Obj)
		return Obj{"success": true, "group_launch_ids": []any{l["id"]}}
	}),
	"dismiss_application_invite": authed(func(x *exec, u *store.User) any {
		x.inviteStatus(u, x.str("invite_id"), "DISMISSED")
		return x.viewerResult()
	}),
	"set_status_application_invite": authed(func(x *exec, u *store.User) any {
		x.inviteStatus(u, x.str("invite_id", "application_invite_id", "id"), clip(x.str("status"), 40))
		return Obj{"application_invite": Obj{"id": x.str("invite_id", "application_invite_id", "id")}}
	}),
	"deactivate_sent_application_invites_sdk_user": authed(func(x *exec, u *store.User) any {
		t := x.target("recipient", "sdk_user_id")
		rs, err := x.s.Store.Records(x.ctx, "invite", u.ID, "", maxPage)
		x.fail(err)
		for _, r := range rs {
			if t == nil || t.ID == u.ID || r.Subject == t.ID {
				_, err := x.s.Store.DeleteRecord(x.ctx, "invite", u.ID, r.ID)
				x.fail(err)
			}
		}
		return Obj{"sdk_user": Obj{"id": u.OculusID}}
	}),
	"xoc_travel_invites_viewer_wrapper": authed(func(x *exec, u *store.User) any { return x.viewerResult() }),
	"xoc_user_connections_subscribe":    authed(func(x *exec, u *store.User) any { return x.viewerResult() }),
	"xoc_join_code_upsert_from_presence": authed(func(x *exec, u *store.User) any {
		p, err := x.s.Store.PresenceOf(x.ctx, u.ID)
		if !x.ok(err) || p.AppID == "" || !p.Online() {
			return Obj{"error_message": "You aren't in a joinable app right now.", "join_code": nil, "viewer": x.viewerObj()}
		}
		code := joinCode()
		_, err = x.s.Store.PutRecord(x.ctx, store.Record{ID: "join:" + code, Kind: "join_code", UserID: u.ID, Subject: u.ID}, joinCodeTTL)
		x.fail(err)
		return Obj{"error_message": nil, "join_code": func() any { return x.joinCode(u.ID) }, "viewer": x.viewerObj()}
	}),
	"activate_join_code": authed(func(x *exec, u *store.User) any {
		r, err := x.s.Store.RecordByID(x.ctx, "join_code", "join:"+strings.ToUpper(x.str("join_code", "code")))
		if !x.ok(err) {
			return Obj{"join_code": nil}
		}
		return Obj{"join_code": x.joinCodeObj(r)}
	}),

	// ----- Presence service -----
	"xoc_presence_heartbeat": authed(func(x *exec, u *store.User) any {
		x.fail(x.s.Store.TouchPresence(x.ctx, u.ID))
		return Obj{"is_success": true, "seconds_until_next_update": 120} // well within store.PresenceTTL
	}),
	"fetch__XOCPresenceStateReadAPIExplicitUser": authed(func(x *exec, u *store.User) any {
		t := x.lookup(x.str("user_id", "userID", "userId", "id"))
		if t == nil {
			return nil
		}
		return Obj{"id": t.OculusID, "user": x.userObj(*t)}
	}),
	"home_instance_create": authed(func(x *exec, u *store.User) any {
		x.setState(u.ID, "home", map[string]any{"is_open": true})
		return Obj{"home": func() any { return x.homeObj(*u) }}
	}),
	// Lifelike avatars and call bots run on Meta's own machines.
	"xfrlm_hn_query_avatar_model": noService, "xfb_delete_capture_session": noService, "xfb_delete_codec_avatars": noService,
	"xfb_retrieve_codec_avatars": noService, "xfb_ca_decoder_for_peer": noService, "xfb_set_active_codec_avatar": noService,
	"xfb_codec_avatar_render_assets": noService, "messenger_start_oc_rtc_bot": noService, "start_oc_rtc_home_bot": noService,

	// ----- home -----
	"open_home_home_instance":  authed(func(x *exec, u *store.User) any { return x.setHome(u, true) }),
	"close_home_home_instance": authed(func(x *exec, u *store.User) any { return x.setHome(u, false) }),
	"close_home_via_presence":  authed(func(x *exec, u *store.User) any { return x.setHome(u, false) }),
	"xoc_horizon_update_voice_channel": authed(func(x *exec, u *store.User) any {
		x.setState(u.ID, "voice_channel", x.str("voice_channel_setting", "voiceChannel"))
		return Obj{"success": true, "error": nil}
	}),
}

func fetchParty(x *exec, u *store.User) any {
	id := x.str("party_id", "partyId", "partyID", "id")
	if id == "" {
		if g, role, ok := x.group(); ok && isMember(role) {
			if p, err := x.s.Store.PartyByGroup(x.ctx, g.ID); x.ok(err) {
				return x.partyObj(p)
			}
		}
		return nil
	}
	p, err := x.s.Store.PartyByID(x.ctx, id)
	if !x.ok(err) {
		return nil
	}
	return x.partyObj(p)
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func (x *exec) myGroups(u *store.User) []Obj {
	gs, err := x.s.Store.GroupsForUser(x.ctx, u.ID)
	x.fail(err)
	out := []Obj{}
	for _, g := range gs {
		if o, ok := x.groupObj(g).(Obj); ok {
			out = append(out, o)
		}
	}
	return out
}

func (x *exec) setBan(u *store.User, g store.Group, ban bool) any {
	if len(x.strs("user_ids")) == 0 {
		return x.unresolved("user_ids")
	}
	for _, t := range x.targets("user_ids") {
		if t.ID == g.Creator || t.ID == u.ID {
			continue
		}
		role, err := x.s.Store.GroupRole(x.ctx, g.ID, t.ID)
		x.fail(err)
		if ban {
			x.fail(x.s.Store.SetGroupRole(x.ctx, g.ID, t.ID, "banned", u.ID))
		} else if role == "banned" {
			x.fail(x.s.Store.RemoveGroupMember(x.ctx, g.ID, t.ID))
		}
	}
	return Obj{"group": x.showGroup(g)}
}

func (x *exec) setHome(u *store.User, open bool) any {
	x.setState(u.ID, "home", map[string]any{"is_open": open})
	return Obj{"home_instance": func() any { return x.homeObj(*u) }}
}

// createLaunch makes a shareable destination and one invite per recipient.
func (x *exec) createLaunch(u *store.User, app, dest, group string, to []store.User) any {
	link, _ := json.Marshal(map[string]string{"destination": dest})
	l, ok := x.put("group_launch", u.ID, app, "", map[string]any{"destination": dest, "group_id": group, "deeplink": string(link), "invited": ids(to)})
	if !ok {
		return nil
	}
	for _, t := range to {
		if t.ID != u.ID {
			x.put("invite", u.ID, t.ID, "SENT", map[string]any{"launch_id": l.ID, "app_id": app, "destination": dest, "group_id": group})
		}
	}
	return x.groupLaunchObj(l)
}

func (x *exec) groupLaunchObj(l store.Record) Obj {
	// The creator and the people invited may use it; so may anyone holding
	// the id of a launch that was created without a guest list.
	invited := objStrings(l.Data, "invited")
	can := x.viewer != nil && (l.UserID == x.viewer.ID || len(invited) == 0 || contains(invited, x.viewer.ID))
	o := x.targetObj(l.ID, l.Subject, scalar(l.Data["destination"]), scalar(l.Data["deeplink"]), can, func() any { return x.userByUUID(l.UserID) })
	o["__typename"], o["travel_invite_type"], o["intent_id"] = "GroupLaunch", "GROUP_LAUNCH", l.ID
	o["users"] = func() any {
		us := []Obj{}
		for _, id := range invited {
			if u, ok := x.userByUUID(id).(Obj); ok {
				us = append(us, u)
			}
		}
		return conn(us)
	}
	o["users_in_instance"] = conn(nil)
	return o
}

// travelTarget resolves presence and group launch ids.
func (x *exec) travelTarget(id string) any {
	if l, err := x.s.Store.RecordByID(x.ctx, "group_launch", id); err == nil {
		return x.groupLaunchObj(l)
	}
	if p, err := x.s.Store.PresenceByID(x.ctx, id); err == nil {
		if o, ok := x.userByUUID(p.UserID).(Obj); ok {
			if f, ok := o["most_recent_presence"].(func() any); ok {
				if v, ok := f().(Obj); ok {
					return v
				}
			}
		}
	}
	return nil
}

func (x *exec) travelOrNil() any {
	return x.travelTarget(x.str("deeplink_target_id", "groupLaunchId", "group_launch_id", "invite_deeplink_id", "destination_id", "id"))
}

func (x *exec) inviteStatus(u *store.User, id, status string) {
	r, err := x.s.Store.RecordByID(x.ctx, "invite", id)
	if !x.ok(err) || (r.Subject != u.ID && r.UserID != u.ID) {
		return
	}
	r.Status = status
	_, err = x.s.Store.PutRecord(x.ctx, r, 0)
	x.fail(err)
}

func (x *exec) receivedInvites(u store.User) Obj {
	rs, err := x.s.Store.Records(x.ctx, "invite", "", u.ID, maxPage)
	x.fail(err)
	nodes := []Obj{}
	for _, r := range rs {
		if r.Status != "SENT" || x.relation(r.UserID).blocked() {
			continue
		}
		r := r
		app, dest := scalar(r.Data["app_id"]), scalar(r.Data["destination"])
		o := x.targetObj(r.ID, app, dest, "", true, func() any { return x.userByUUID(r.UserID) })
		o["creation_time"], o["deeplink_target_id"], o["travel_invite_type"] = unix(r.CreatedAt), scalar(r.Data["launch_id"]), "APP_SCOPED_INVITE"
		o["vr_deeplink_target"] = Obj{"destination_display_name": dest}
		o["source_application"] = o["application"]
		o["group"] = func() any {
			g, err := x.s.Store.GroupByID(x.ctx, scalar(r.Data["group_id"]))
			if !x.ok(err) {
				return nil
			}
			return x.groupObj(g)
		}
		nodes = append(nodes, o)
	}
	return x.page(nodes)
}

func (x *exec) sentInvites(u store.User) Obj {
	rs, err := x.s.Store.Records(x.ctx, "invite", u.ID, "", maxPage)
	x.fail(err)
	nodes := []Obj{}
	for _, r := range rs {
		to := r.Subject
		nodes = append(nodes, Obj{"id": r.ID, "status": r.Status, "recipient": func() any { return x.userByUUID(to) }})
	}
	return x.page(nodes)
}
