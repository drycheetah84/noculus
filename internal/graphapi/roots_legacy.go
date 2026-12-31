package graphapi

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/fnv"
	"strconv"
	"time"

	"github.com/quest-private/meta-backend/internal/auth"
	"github.com/quest-private/meta-backend/internal/store"
)

// Fields that are only read by text queries and by doc ids hard-coded in the
// apps' native or obfuscated code.

func hashNumber(s string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return strconv.FormatUint(binary.BigEndian.Uint64(h.Sum(nil))>>1, 10)
}

// personal returns the viewer when they signed in themselves. App and device
// tokens are handed to other software and may not touch account security.
func (x *exec) personal() *store.User {
	u := x.user()
	if u == nil {
		return nil
	}
	if p := PrincipalFrom(x.ctx); p == nil || p.Delegated() {
		x.fail(auth.ErrUnauthorized)
		return nil
	}
	return u
}

func legacyUserFields(x *exec, u store.User, st map[string]any, o Obj) {
	none := conn(nil)
	stored := Obj{"id": u.OculusID, "balance": Obj{"currency": "USD", "amount_in_hundredths": 0, "formatted": "$0.00"}, "subcredits": none}
	for k, v := range map[string]any{
		"payment_methods": none, "all_payment_methods": none, "default_digital_payment_method": nil,
		"payment_account":                        Obj{"id": u.OculusID, "stored_credit": stored, "digital_orders": none},
		"account_creation_time":                  unix(u.CreatedAt),
		"current_room":                           none,
		"groups":                                 none, // Facebook groups
		"notifications":                          func() any { return x.pendingNotifications(u) },
		"is_pin_set":                             stateString(st, "pin_hash", "") != "",
		"client_preference_data":                 []Obj{},
		"reachability_data":                      []Obj{},
		"user_nux_flags":                         Obj{"has_seen_vr_invite_profile_nux": true},
		"account":                                Obj{"id": u.OculusID, "photos_hub": func() any { return x.photosHub(&u) }},
		"locale":                                 stateString(st, "locale", "en_US"),
		"application_invites":                    func() any { return x.receivedInvites(u) },
		"friend_requests_received_2":             o["follower_requests_received"],
		"notification_user_core_app_preferences": []Obj{},
		"app_entitlements": func() any {
			nodes := []Obj{}
			for _, e := range x.entitlements() {
				nodes = append(nodes, e)
			}
			return x.page(nodes)
		},
		"owned_devices": func() any {
			ds, err := x.s.Store.UserDevices(x.ctx, u.ID)
			x.fail(err)
			nodes := []Obj{}
			for _, d := range ds {
				nodes = append(nodes, Obj{"id": d.ID, "serial": d.Serial, "persisted_config": Obj{"device_ban_status": "NOT_BANNED"}})
			}
			return x.page(nodes)
		},
	} {
		if _, have := o[k]; !have {
			o[k] = v
		}
	}
}

// legacyDevice adds the per-device state that system services poll.
func (x *exec) legacyDevice(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	flags, err := x.s.Store.FeatureFlags(x.ctx)
	x.fail(err)
	list := func(k string) any {
		v := []any{}
		_ = json.Unmarshal(flags[k], &v)
		return v
	}
	m["web_safety_bh_hashes"] = list("web_safety_bh_hashes")
	m["web_safety_gsb_api_key"] = nil
	var key string
	if json.Unmarshal(flags["web_safety_gsb_api_key"], &key) == nil && key != "" {
		m["web_safety_gsb_api_key"] = key
	}
	wipe := "NONE"
	if x.device != "" {
		if d, err := x.s.Store.DeviceByID(x.ctx, x.device); x.ok(err) {
			m["id"], m["serial"] = d.ID, d.Serial
		}
		if r, err := x.s.Store.RecordByID(x.ctx, "remote_wipe", "wipe:"+x.device); x.ok(err) {
			wipe = r.Status
		}
	}
	m["persisted_config"] = map[string]any{"remote_wipe_status": wipe, "device_ban_status": "NOT_BANNED"}
	return m
}

var wipeResults = []string{"SUCCESS", "FAILURE", "DRY_RUN_SUCCESS", "DRY_RUN_FAILURE"}

func (x *exec) appNotification(u *store.User, field string) any {
	app, name := x.str("app_id", "application_id"), x.str("category", "medium")
	state := "OFF"
	if x.str("state") == "ON" || x.boolean(false, "state", "is_enabled") {
		state = "ON"
	}
	if app == "" {
		return x.unresolved("app_id")
	}
	p := stateObj(x.stateOf(u.ID), "notif_controls")
	p[clip(field+":"+app+":"+name, 200)] = state
	if len(p) > 2000 {
		return nil
	}
	x.setState(u.ID, "notif_controls", p)
	return Obj{field: Obj{"state": state, "category": x.str("category"), "medium": x.str("medium")}}
}

func (x *exec) testChannel() any {
	d, ok := x.myDevice()
	if !ok {
		return Obj{"is_allowed": false, "is_enabled": false}
	}
	chs, err := x.s.Store.ListChannels(x.ctx)
	x.fail(err)
	name := ""
	for _, c := range chs {
		if c.Name == "ptc" || (name == "" && c.Name == "beta") {
			name = c.Name
		}
	}
	cur, err := x.s.Store.DeviceOTAChannel(x.ctx, d.ID)
	x.fail(err)
	if _, set := x.args["is_enabled"]; set && name != "" {
		if d.UserID != x.viewer.ID { // only the owner may change what the headset installs
			return Obj{"is_allowed": false, "is_enabled": cur == name}
		}
		switch on := x.boolean(false, "is_enabled"); {
		case on:
			cur = name
		case cur == name:
			cur = "stable"
		}
		x.fail(x.s.Store.SetDeviceOTAChannel(x.ctx, d.ID, cur))
	}
	return Obj{"is_allowed": name != "", "is_enabled": name != "" && cur == name}
}

// restoreObj is the form the on-device backup transport reads: its id is a
// long, and the data URL is fetched without a token.
func (x *exec) restoreObj(b store.CloudBackup) Obj {
	m := map[string]any{}
	_ = json.Unmarshal(b.Metadata, &m)
	version, _ := strconv.ParseInt(scalar(m["apk_version_code"]), 10, 64)
	return Obj{"id": hashNumber(b.ID), "backup_time": unix(b.UpdatedAt), "cdn_url": func() any { return x.signed("/backups/download/" + b.ID) },
		"apk_version_code": version, "checksum_b64": scalar(m["checksum_b64"]), "signatures_b64": scalar(m["signatures_b64"]), "backup_type": stateString(m, "backup_type", "full"), "device_serial": scalar(m["device_serial"])}
}

// backups lists the viewer's backups of one app, this headset's first.
func (x *exec) backups(u *store.User) []store.CloudBackup {
	a, err := x.s.Store.AppByPackage(x.ctx, x.str("package_name"))
	if !x.ok(err) {
		return nil
	}
	all, err := x.s.Store.ListBackups(x.ctx, u.ID)
	x.fail(err)
	serial, typ := x.str("device_serial"), x.str("backup_type")
	var mine, other []store.CloudBackup
	for _, b := range all {
		m := map[string]any{}
		_ = json.Unmarshal(b.Metadata, &m)
		if b.AppID != a.ID || b.BlobPath == "" || (typ != "" && scalar(m["backup_type"]) != typ) {
			continue
		}
		if scalar(m["device_serial"]) == serial {
			mine = append(mine, b)
		} else {
			other = append(other, b)
		}
	}
	return append(mine, other...)
}

func echo(field string, f func(x *exec, u *store.User) any) rootFunc {
	return authed(func(x *exec, u *store.User) any { return Obj{field: f(x, u)} })
}

var legacyRoots = map[string]rootFunc{
	"message_threads": authed(func(x *exec, u *store.User) any { return []Obj{} }), // Facebook chats
	"set_allowed_answerer_web_rtc_handshake": authed(func(x *exec, u *store.User) any {
		r, err := x.s.Store.RecordByID(x.ctx, "cast_handshake", x.str("web_rtc_handshake_id"))
		t := x.target("user")
		if !x.ok(err) || r.UserID != u.ID || t == nil {
			return nil
		}
		r.Data["answerer"] = t.ID
		_, err = x.s.Store.PutRecord(x.ctx, r, 10*time.Minute)
		x.fail(err)
		return Obj{"web_rtc_handshake": Obj{"id": r.ID}}
	}),
	"create_empty_cast_session_handshake": authed(func(x *exec, u *store.User) any {
		r, err := x.s.Store.PutRecord(x.ctx, store.Record{ID: randomHex(16), Kind: "cast_handshake", UserID: u.ID, Data: map[string]any{"offer": ""}}, 10*time.Minute)
		x.fail(err)
		return Obj{"id": r.ID, "cast_session_handshake": Obj{"id": r.ID}}
	}),
	"xoc_mark_hands_tracking_consent_version_for_user": authed(func(x *exec, u *store.User) any {
		v := x.str("version", "consent_version")
		x.setState(u.ID, "hands_tracking_consent", v)
		return Obj{"version": v}
	}),
	"item_request_for_refund": noService, // nothing is sold here
	"add_push_token": authed(func(x *exec, u *store.User) any {
		tok := x.str("token")
		if tok == "" {
			return x.unresolved("token")
		}
		dev := firstNonEmpty(x.device, clip(x.str("device_id"), 200))
		r, err := x.s.Store.PutRecord(x.ctx, store.Record{ID: "push:" + u.ID + ":" + dev, Kind: "push_token", UserID: u.ID, Subject: dev, Data: map[string]any{"token": clip(tok, 4096)}}, 0)
		x.fail(err)
		return Obj{"token": Obj{"id": r.ID}}
	}),
	"user_password_change": func(x *exec) any {
		u := x.personal()
		if u == nil {
			return nil
		}
		next := x.str("new_password")
		if next == "" || next != x.str("new_password_confirm") {
			return nil
		}
		if err := x.s.Auth.ChangePassword(x.ctx, *u, x.str("current_password"), next, PrincipalFrom(x.ctx).Token); err != nil {
			var short interface{ Timeout() bool } // database trouble is a server error, the rest a refusal
			if errors.As(err, &short) {
				x.fail(err)
			}
			return nil
		}
		x.s.Store.Audit(x.ctx, u.ID, "user.password_change", u.ID, nil)
		return Obj{"user": Obj{"id": u.OculusID}}
	},
	"claim_activation_bundle": authed(func(x *exec, u *store.User) any { return Obj{"entitlements": []Obj{}} }),
	"hmd_create": echo("hmd", func(x *exec, u *store.User) any {
		return Obj{"hmd_serial": x.str("hmd_serial"), "hmd_type": x.str("hmd_type")}
	}),
	"set_device_owner": echo("user", func(x *exec, u *store.User) any { return Obj{"id": u.OculusID} }),
	"facebook_connect": noService, "facebook_access_token_generate": noService, "wireless_positioning_oculus": noService,
	"xoc_webhook_emit_join_intent": authed(func(x *exec, u *store.User) any {
		return Obj{"actor_id": u.OculusID, "__typename": "XOCWebhookEmitJoinIntentResponsePayload"}
	}),
	"group_launch_solo_launch_handle": authed(func(x *exec, u *store.User) any { return Obj{"success": true} }),
	"party_join": authed(func(x *exec, u *store.User) any {
		p, ok := x.party()
		if !ok {
			return nil
		}
		by, err := x.s.Store.PartyInviter(x.ctx, p.ID, u.ID)
		if !errors.Is(err, store.ErrNotFound) {
			x.fail(err)
		}
		if by == "" && p.JoinPolicy != "DIRECT_JOIN" && !x.inParty(p, u.ID) {
			return nil
		}
		if err := x.s.Store.JoinParty(x.ctx, p.ID, u.ID); err != nil {
			if !errors.Is(err, store.ErrConflict) { // full
				x.ok(err)
			}
			return nil
		}
		return Obj{"party": func() any { return x.partyObj(p) }}
	}),
	"party_proposed_group_launch_destination_create": authed(func(x *exec, u *store.User) any {
		p, ok := x.party()
		if !ok || !x.inParty(p, u.ID) {
			return nil
		}
		a, ok := x.findApp()
		if !ok {
			return x.unresolved("application")
		}
		us, err := x.s.Store.PartyUsers(x.ctx, p.ID, "joined")
		x.fail(err)
		l := x.createLaunch(u, a.ID, clip(x.str("destination_api_name", "destination"), 500), p.GroupID, us)
		return Obj{"party": Obj{"id": p.ID, "party_group_launch": l}}
	}),
	"message_thread": authed(func(x *exec, u *store.User) any {
		g, _, ok := x.group()
		if !ok {
			return nil
		}
		o, ok := x.groupObj(g).(Obj)
		if !ok {
			return nil
		}
		o["participants_as_user_or_blocked_users"] = func() any {
			us, err := x.s.Store.GroupUsers(x.ctx, g.ID, "admin", "member")
			return x.users(us, err)
		}
		return o
	}),

	"xoc_update_user_app_category_notifications": authed(func(x *exec, u *store.User) any { return x.appNotification(u, "notification_user_controls_preference") }),
	"xoc_update_user_app_medium_notifications":   authed(func(x *exec, u *store.User) any { return x.appNotification(u, "notification_user_controls_preference") }),
	"xoc_update_user_core_app_notifications":     authed(func(x *exec, u *store.User) any { return x.appNotification(u, "user_core_app_notification_preference") }),
	"xoc_update_user_developer_app_notifications": authed(func(x *exec, u *store.User) any {
		return x.appNotification(u, "user_developer_app_notification_preference")
	}),
	"user_edit": authed(func(x *exec, u *store.User) any {
		if l := x.str("locale"); l != "" {
			x.setState(u.ID, "locale", clip(l, 20))
		}
		return Obj{"user": func() any { return x.userObj(*u) }}
	}),
	"public_test_channel_status":         authed(func(x *exec, u *store.User) any { return x.testChannel() }),
	"xoc_set_public_test_channel_status": authed(func(x *exec, u *store.User) any { return x.testChannel() }),

	"update_remote_wipe_status": func(x *exec) any {
		if x.device == "" {
			x.fail(auth.ErrUnauthorized)
			return nil
		}
		st := x.str("remote_wipe_status")
		if !contains(wipeResults, st) {
			return Obj{"error": "INVALID_STATUS", "persisted_config": nil}
		}
		r, err := x.s.Store.RecordByID(x.ctx, "remote_wipe", "wipe:"+x.device)
		if !x.ok(err) {
			return Obj{"error": "NO_PENDING_WIPE", "persisted_config": nil}
		}
		r.Status = st
		_, err = x.s.Store.PutRecord(x.ctx, r, 0)
		x.fail(err)
		x.s.Store.Audit(x.ctx, x.device, "device.remote_wipe_result", x.device, []byte(`{"status":"`+st+`"}`))
		return Obj{"error": nil, "persisted_config": Obj{"remote_wipe_status": st}}
	},

	// ----- accounts -----
	"xfr_accounts_get_session_for_app": authed(func(x *exec, u *store.User) any {
		tok, _, err := x.s.IssueAppSession(x.ctx, x.str("app_id"), x.str("packageName", "package_name"), false)
		x.fail(err)
		return Obj{"access_token": tok}
	}),
	"xfr_create_profile_token": authed(func(x *exec, u *store.User) any {
		tok, err := x.s.issue(x.ctx, PrincipalFrom(x.ctx), "profile")
		x.fail(err)
		return Obj{"profile_tokens": []Obj{{"profile_id": u.OculusID, "access_token": tok}}}
	}),
	"xfb_is_feta_account_eligible_for_flow":            constant(false),
	"fx_feta_upgrade":                                  constant(Obj{"is_upgraded": false}),
	"fx_frl_linked_accounts_info":                      constant([]Obj{}),
	"fx_frl_linked_access_info_from_obid_DO_NOT_USE":   noService,
	"fx_frl_linked_first_party_access_token_from_obid": noService,
	"xfr_horizon_auth_info":                            noService,
	"xfb_get_work_accounts_app_scoped_access_token":    noService,

	// ----- backup transport -----
	"backup_rules": authed(func(x *exec, u *store.User) any {
		out := []Obj{}
		for range x.packages() {
			out = append(out, Obj{"cloud_backup_enabled": true, "cloud_backup_rules": Obj{"excluded_file_paths": []string{}}})
		}
		return out
	}),
	"transport_backups": authed(func(x *exec, u *store.User) any {
		nodes := []Obj{}
		for _, b := range x.backups(u) {
			nodes = append(nodes, x.restoreObj(b))
		}
		return conn(nodes)
	}),
	"xoc_oculus_cloud_backup_for_restore": authed(func(x *exec, u *store.User) any {
		if bs := x.backups(u); len(bs) > 0 {
			return x.restoreObj(bs[0])
		}
		return nil
	}),
	"xoc_delete_all_user_cloud_backups": authed(func(x *exec, u *store.User) any {
		n := 0
		if x.str("package_name") == "" {
			return x.unresolved("package_name")
		}
		for _, b := range x.backups(u) {
			if x.ok(x.s.Store.DeleteBackup(x.ctx, u.ID, b.ID)) {
				x.fail(x.s.ReleaseBlob(x.ctx, b.SHA256, b.BlobPath))
				n++
			}
		}
		return Obj{"deleted_count": n}
	}),
}

// fixedDocs are doc ids written directly into app code, without a query name.
// The selections are the fields the apps' response parsers read.
var fixedDocs = map[string]string{
	// Horizon
	"9582729641767843":  `{viewer{user{account{id}}}}`,
	"6502305553119151":  `{viewer{viewer_id}}`,
	"26221094874165418": `{xfb_is_feta_account_eligible_for_flow}`,
	"5411185225627367":  `{xfr_accounts_get_session_for_app{access_token}}`,
	"6262844507176497":  `{fx_frl_linked_accounts_info}`,
	"6196868850440176":  `{fx_frl_linked_access_info_from_obid_DO_NOT_USE}`,
	"26177746651838639": `{fx_frl_linked_first_party_access_token_from_obid}`,
	"27563134690000003": `{fx_feta_upgrade{is_upgraded}}`,
	"6852956234771006":  `{xfr_horizon_auth_info}`,
	"5967959689946911":  `{xfb_get_work_accounts_app_scoped_access_token}`,
	"5006928079416734":  `{me{name profile_picture{uri}}}`,
	// CompanionServer
	"9494207310647906": `{viewer{is_oculus_developer}}`,
	"9810015302447410": `{viewer{is_oculus_employee is_fb_employee}}`,
	"9550229475099335": `{viewer{user{device_secret}}}`,
	"9144374255617281": `{me{owned_devices{edges{node{serial persisted_config{device_ban_status}}}}}}`,
	// SettingsPanelApp
	"7735473863144745": `{public_test_channel_status{is_allowed is_enabled}}`,
	"4595761627188741": `{xoc_set_public_test_channel_status{is_allowed is_enabled}}`,
	"5681717005195584": `{viewer{user{id notification_user_core_app_preferences{state application{id display_name icon_image{uri} cover_square_image{uri}}}}}}`,
	// Metacam
	"6264338433622846": `{viewer{user{account{photos_hub{media_items{nodes{id source_item_key ttl_expiration_time is_for_sharing}}}}}}}`,
	"7302828126459195": `{viewer{user{account{photos_hub{media_items{nodes{id source_item_key ttl_expiration_time is_for_sharing}}}}}}}`,
	"6450171748367565": `{viewer{actor{photos_hub{media_items{nodes{id source_item_key ttl_expiration_time is_for_sharing}}}}}}`,
	"4073075539476142": `{viewer{actor{photos_hub{media_items{nodes{id source_item_key ttl_expiration_time is_for_sharing}}}}}}`,
	"5550846531652495": `{photos_hub_delete_media{id}}`,
	"7238994126171052": `{photos_hub_delete_media{id}}`,
	"9585068148232838": `{photos_hub_create_photo_asset_ents{photo_asset_id is_final}}`,
	"5219384984803826": `{photos_hub_create_video_asset_ents{video_asset_id xpv_asset_id uploaded is_final}}`,
	"4131368760272126": `{photos_hub_create_video_asset_ents{video_asset_id xpv_asset_id uploaded is_final}}`,
	// HzOSGallery
	"28111976788498058": `{viewer{account{photos_hub{filtered_media_items{edges{node{` + galleryFields + `}} page_info{has_next_page end_cursor}}}}}}`,
	"28079025345070147": `{viewer{account{photos_hub{search_media_items{edges{node{` + galleryFields + `}}}}}}}`,
	"27994302506927855": `{viewer{account{photos_hub{search_media_items{edges{node{` + galleryFields + `}}}}}}}`,
	"26500076239675426": `{viewer{account{photos_hub{pending_media_deletions{edges{node{creation_time id source_item_key source_device_id}}}}}}}`,
	"25274231608919048": `{photos_hub_favorite_media{success}}`,
	"26903925259192274": `{photos_hub_favorite_media{success}}`,
	"24874499512137777": `{multifetch__PHOculusUserPhoto{node{id spatialized_media_url}}}`,
	// BackupTransportService
	"8200611409976244":  `{xoc_apps_for_package_names: backup_rules{cloud_backup_enabled cloud_backup_rules{excluded_file_paths}}}`,
	"6168704236588052":  `{xoc_oculus_cloud_backups: transport_backups{nodes{` + restoreFields + `}}}`,
	"9568737829816919":  `{xoc_oculus_cloud_backup_for_restore{` + restoreFields + `}}`,
	"26413050195007401": `{xoc_delete_all_user_cloud_backups{deleted_count}}`,
	// VrShell: silent and visible notifications every 30 s, all of them after
	// a start, that one was seen, and its push token
	"3785908261537705":  `{notifications: shell_notifications{edges{node{` + shellNotificationFields + `}}}}`,
	"9598711796827800":  `{notifications: shell_notifications{edges{node{` + shellNotificationFields + `}}}}`,
	"9274201842626448":  `{notifications: shell_notifications{edges{node{` + shellNotificationFields + `}}}}`,
	"28001289549517065": `{shell_seen{success}}`,
	"7453235678045498":  `{shell_push_token{success}}`,
	// SystemUX
	"5131371946900072":  `{node{rendered_notification category_pref{title} sender{id} app_pref{state} notification_request{application{id}}}}`,
	"26657229053970436": `{bloks_app}`,
}

const (
	galleryFields = `id source_item_key datetime_taken is_uploaded oculus_media_type capture_source media_typename media_type horizontal_field_of_view is_favorited favorited_action_time stereoscopic_mode
		duration_in_ms thumbnail_url screen_size_media_url source_app_id oculus_app_display_name package_name horizon_media_id horizon_world_id_string horizon_world_name server_file_size aspect_ratio width height`
	restoreFields = `id backup_time cdn_url apk_version_code checksum_b64 signatures_b64`
)

// audienceOptions lists who may see one privacy concept (legacy settings UI).
func (x *exec) audienceOptions(u *store.User) any {
	concept := x.str("privacy_concept")
	cur, def := x.privacy(u.ID, concept), ""
	for _, p := range privacySettings {
		if p.key == concept {
			def = p.def
		}
	}
	if def == "" {
		return nil
	}
	edges := []Obj{}
	for _, v := range []string{"ANYONE", "FOLLOWERS", "FRIENDS", "SELF"} {
		edges = append(edges, Obj{"is_currently_selected": v == cur, "is_default_option": v == def, "node": Obj{"base_state": v, "included_users": conn(nil)}})
	}
	return Obj{"identity_in_search_state": x.privacy(u.ID, "IDENTITY_IN_SEARCH"), "edges": edges}
}
