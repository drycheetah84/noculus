package graphapi

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/store"
)

func (x *exec) mediaObj(m store.Record) Obj {
	uri := x.s.PublicBaseURL + "/media/" + url.PathEscape(m.ID)
	size, _ := strconv.ParseInt(scalar(m.Data["size"]), 10, 64)
	folder := m.Status == "FOLDER"
	mime := scalar(m.Data["mime"])
	o := Obj{"id": m.ID, "external_file_id": m.ID, "date_created": unix(m.CreatedAt), "is_folder": folder, "mime_type": mime, "mime_type_description": mime, "name": scalar(m.Data["name"]),
		"size_in_bytes": size, "type": mediaType(mime, folder), "web_view_url": uri, "url": uri, "download_url": uri, "thumbnail_url": nil, "duration_ms": 0, "height": 0, "width": 0,
		"is_uploaded": true, "source_item_key": scalar(m.Data["source_item_key"])}
	if strings.HasPrefix(mime, "image/") {
		o["thumbnail_url"] = uri
	}
	return o
}

func mediaType(mime string, folder bool) string {
	switch {
	case folder:
		return "FOLDER"
	case strings.HasPrefix(mime, "image/"):
		return "IMAGE"
	case strings.HasPrefix(mime, "video/"):
		return "VIDEO"
	}
	return "FILE"
}

func (x *exec) media(u *store.User) []store.Record {
	rs, err := x.s.Store.Records(x.ctx, "media", u.ID, "", 1000)
	x.fail(err)
	return rs
}

func (x *exec) mediaItems(u *store.User) Obj {
	keys := x.strs("source_item_keys")
	nodes := []Obj{}
	for _, m := range x.media(u) {
		if m.Status != "FOLDER" && (len(keys) == 0 || contains(keys, scalar(m.Data["source_item_key"]))) {
			nodes = append(nodes, x.mediaObj(m))
		}
	}
	return x.page(nodes)
}

// integrations exposes the user's own storage here as the one cloud drive.
func (x *exec) integrations(u store.User) any {
	files := func() any {
		folder, q := x.str("folderId", "parentFolderId"), strings.ToLower(x.str("search"))
		nodes := []Obj{}
		for _, m := range x.media(&u) {
			if q != "" {
				if !strings.Contains(strings.ToLower(scalar(m.Data["name"])), q) {
					continue
				}
			} else if m.Subject != folder {
				continue
			}
			nodes = append(nodes, x.mediaObj(m))
		}
		return x.page(nodes)
	}
	return []Obj{{"provider": "OCULUS_PRIVATE", "display_name": "Private storage", "icon_url": nil, "is_provider_integration_eligible": true,
		"connected_accounts": []Obj{{"__typename": "PrivateStorageAccount", "id": u.OculusID, "email": u.Email, "files": files,
			"file": func() any {
				m, err := x.s.Store.RecordByID(x.ctx, "media", x.str("file_id", "fileId"))
				if !x.ok(err) || m.UserID != u.ID {
					return nil
				}
				return x.mediaObj(m)
			},
			"download_request": func() any {
				m, err := x.s.Store.RecordByID(x.ctx, "media", x.str("file_id", "fileId"))
				if !x.ok(err) || m.UserID != u.ID {
					return nil
				}
				return Obj{"url": x.s.PublicBaseURL + "/media/" + m.ID, "headers": []Obj{}}
			},
			"upload_request": func() any {
				q := url.Values{"name": {x.str("file_name")}, "folder": {x.str("destination")}}
				return Obj{"url": x.s.link("/api/v1/me/media", q), "method": "POST", "headers": []Obj{{"key": "Content-Type", "value": x.str("mime_type")}}, "session_token": x.str("session_token")}
			}}}}}
}

func (x *exec) pendingNotifications(u store.User) Obj {
	rs, err := x.s.Store.Records(x.ctx, "notification", u.ID, "", maxPage)
	x.fail(err)
	nodes := []Obj{}
	for _, r := range rs {
		if r.Status != "PENDING" {
			continue
		}
		nodes = append(nodes, Obj{"id": r.ID, "ndid": r.ID, "uuid": r.ID, "xnotif_type": r.Subject, "rendered_notification": Obj{"title": scalar(r.Data["title"]), "message": scalar(r.Data["message"]),
			"deeplink_uri": scalar(r.Data["deeplink"]), "action_display_type": nil, "actions": []Obj{}, "destination": nil, "extra_data": nil}})
	}
	return x.page(nodes)
}

func (x *exec) notificationPrefs(u store.User, kind string) Obj {
	nodes := []Obj{}
	for k, v := range stateObj(x.stateOf(u.ID), "notif_"+kind) {
		nodes = append(nodes, Obj{"id": k, "key": k, "is_enabled": v})
	}
	return conn(nodes)
}

// Horizon Worlds itself runs on Meta's servers; only bookmarks live here.
func (x *exec) savedWorlds(u store.User) Obj {
	nodes := []Obj{}
	for id := range stateObj(x.stateOf(u.ID), "saved_worlds") {
		nodes = append(nodes, Obj{"id": id, "horizon_world": Obj{"id": id, "name": "", "image": nil, "oc_destination": nil}})
	}
	return x.page(nodes)
}

func (x *exec) launchDestinations() Obj {
	nodes := []Obj{}
	as, err := x.s.Store.ListApps(x.ctx, true)
	x.fail(err)
	for _, a := range as {
		if api := stateString(meta(a), "destination", ""); api != "" {
			if d, ok := x.destObj(a.ID, api).(Obj); ok {
				o := x.appObj(a)
				d["landscape_image_for_deeplink_target"], d["image_uri"], d["max_group_launch_capacity"] = o["landscape_image_for_deeplink_target"], a.HeroURL, 8
				nodes = append(nodes, d)
			}
		}
	}
	return x.page(nodes)
}

func (x *exec) contextualSearch(u *store.User) Obj {
	nodes := []Obj{}
	for _, o := range x.search(u) {
		nodes = append(nodes, Obj{"id": o["id"], "source": o})
	}
	q := strings.ToLower(x.str("query", "query_param", "search_query"))
	if q != "" {
		for _, a := range x.apps() {
			if strings.Contains(strings.ToLower(scalar(a["display_name"])), q) {
				nodes = append(nodes, Obj{"id": a["id"], "source": a})
			}
		}
	}
	return Obj{"serp_id": cursorID("serp", u.OculusID), "all_category_results": []Obj{{"search_results": x.page(nodes)}}}
}

func (x *exec) partitioned(u *store.User) Obj {
	people := []Obj{}
	for _, o := range x.search(u) {
		people = append(people, Obj{"id": o["id"], "node": o, "source": o})
	}
	apps := []Obj{}
	if q := strings.ToLower(x.str("query", "query_param", "search_query")); q != "" {
		for _, a := range x.apps() {
			if strings.Contains(strings.ToLower(scalar(a["display_name"])), q) {
				apps = append(apps, a)
			}
		}
	}
	return Obj{"id": cursorID("search", u.OculusID), "people": x.page(people), "apps": x.page(apps), "movie": conn(nil), "series": conn(nil), "sports_events": conn(nil), "xbox": conn(nil)}
}

var consentStates = []string{"CONSENTED", "DEFAULT_NOT_SEEN", "NOT_APPLICABLE", "SEEN", "WITHDRAWN"}

// logged accepts a fire-and-forget event and keeps it for the operator.
func logged(kind string, reply any) rootFunc {
	return authed(func(x *exec, u *store.User) any {
		x.put(kind, u.ID, x.op, "RECEIVED", x.args)
		return reply
	})
}

var noPrompt = constant(Obj{"prompts": []Obj{}, "flow_action": nil})

var serviceRoots = map[string]rootFunc{
	// ----- consent: this server asks for none -----
	"fetch_prompts_untyped":               noPrompt,
	"consent_flow_status":                 constant(Obj{"consent_decisions": []Obj{}, "initial_prompt": nil, "modality": nil}),
	"fetch_consent_trigger_handlers":      constant(Obj{"consent_triggers": []Obj{}}),
	"launch_consent_flow_untyped":         constant(Obj{"flow_action": nil}),
	"launch_consent_flow_auto_layout_xml": noService,
	"consent_custom_action":               constant(Obj{"actions": []Obj{}}),
	"consent_event":                       logged("consent_event", success),
	"record_notification_event":           logged("consent_event", Obj{"success": true, "error": nil}),
	"record_trigger_handler_event":        logged("consent_event", Obj{"success": true, "error": nil}),
	"notification_action":                 logged("consent_event", Obj{"success": true, "error": nil}),
	"prompt_interactions_untyped":         logged("consent_event", success),
	"post_prompt_outcome_untyped":         logged("consent_event", Obj{"finish_flow_action": nil, "finish_prompt_action": nil, "flow_outcome_untyped": nil}),
	"rl_consent_wrapper": authed(func(x *exec, u *store.User) any {
		out := []Obj{}
		for k, v := range stateObj(x.stateOf(u.ID), "rl_consent") {
			m, _ := v.(map[string]any)
			at, _ := strconv.ParseInt(scalar(m["time"]), 10, 64)
			out = append(out, Obj{"consent_type": k, "state": scalar(m["state"]), "decision_time": at})
		}
		return Obj{"updated_rl_xdevice_decisions": out}
	}),
	"set_rl_xdevice_consent": authed(func(x *exec, u *store.User) any {
		kind, state := x.str("consent_type", "type"), x.str("state", "consent_state", "decision")
		if kind == "" || !contains(consentStates, state) {
			x.unresolved("consent_type/state")
			return Obj{"description": "FAILED_UNKNOWN"}
		}
		at := int64(x.integer(0, "decision_time", "time"))
		now := time.Now().Unix()
		if at <= 0 || at > now {
			at = now
		}
		c := stateObj(x.stateOf(u.ID), "rl_consent")
		if old, ok := c[kind].(map[string]any); ok {
			if n, _ := strconv.ParseInt(scalar(old["time"]), 10, 64); n > at {
				return Obj{"description": "FAILED_NEWER_DECISION_ON_SERVER"}
			}
		}
		c[clip(kind, 100)] = map[string]any{"state": state, "time": at}
		x.setState(u.ID, "rl_consent", c)
		return Obj{"description": "SUCCESS"}
	}),
	"set_rl_q4b_app_management_consent": authed(func(x *exec, u *store.User) any {
		id := x.str("app_id")
		if id == "" {
			x.unresolved("app_id")
			return Obj{"description": "FAILED_UNKNOWN"}
		}
		c := stateObj(x.stateOf(u.ID), "q4b_consent")
		c[id] = time.Now().Unix()
		x.setState(u.ID, "q4b_consent", c)
		return Obj{"description": "SUCCESS"}
	}),
	"get_q4b_consented_apps": authed(func(x *exec, u *store.User) any {
		out := []string{}
		for id := range stateObj(x.stateOf(u.ID), "q4b_consent") {
			out = append(out, id)
		}
		return out
	}),

	// ----- age, integrity and parental controls: no restrictions -----
	"integrity_resources":    noService, // null = not restricted
	"has_active_enforcement": constant(false),
	"enforcements":           constant([]Obj{}),
	"restriction_data":       noService,
	"xfrlm_submit_neutral_age_gate": authed(func(x *exec, u *store.User) any {
		// The birthday is not stored.
		return Obj{"is_underage": false, "confirmation_content": nil}
	}),
	"xfrlm_update_neutral_age_gate":                         constant(success),
	"xfrlm_update_dob_reconciliation_completed":             constant(success),
	"xfb_youth_platform":                                    constant(Obj{"viewer": Obj{"supervised_user_data": nil}}),
	"family_ask_for_access":                                 noService,
	"family_send_share_to_smartphone_notification":          noService,
	"xfb_feta_teen_headset_invitation_create":               noService,
	"xoc_parco_invitation_create":                           noService,
	"xoc_create_parco_screen_time":                          noService,
	"xoc_create_parco_screen_time_bundle":                   noService,
	"xfb_oc_parent_managed_consent_request_creation":        constant(Obj{"success": false}),
	"xfb_oc_horizon_world_access_parsu_request_creation_v2": noService,
	"xoc_salsa_setting_change_request_create":               noService,
	"xoc_update_managed_user_settings": authed(func(x *exec, u *store.User) any {
		x.setState(u.ID, "managed_settings", x.args)
		return Obj{"is_success": x.err == nil}
	}),

	// ----- notifications -----
	"xoc_create_headset_notification_target": authed(func(x *exec, u *store.User) any {
		app := x.str("app", "app_id", "package_name", "app_package_name")
		r, err := x.s.Store.PutRecord(x.ctx, store.Record{ID: "ntarget:" + u.ID + ":" + x.device + ":" + clip(app, 200), Kind: "notification_target", UserID: u.ID, Subject: x.device,
			Status: "ENABLED", Data: map[string]any{"app": app, "android_id": x.str("android_id"), "family_device_id": x.str("family_device_id")}}, 0)
		x.fail(err)
		return Obj{"headset_notification_target": Obj{"id": r.ID}}
	}),
	"xoc_set_headset_notif_target_is_enabled": authed(func(x *exec, u *store.User) any {
		app := x.str("package_name", "app_package_name", "app", "pwa_pkg")
		if app == "" || x.args["is_enabled"] == nil {
			return x.unresolved("package_name/is_enabled")
		}
		p := stateObj(x.stateOf(u.ID), "notif_app")
		p[clip(app, 200)] = x.boolean(true, "is_enabled")
		x.setState(u.ID, "notif_app", p)
		return success
	}),
	"xoc_delete_headset_notif_target_from_api": authed(func(x *exec, u *store.User) any {
		ok, err := x.s.Store.DeleteRecord(x.ctx, "notification_target", u.ID, x.str("headset_notification_target_id", "notification_target_id", "target_id", "id"))
		x.fail(err)
		return Obj{"success": ok}
	}),
	"send_url_to_twilight":              constant(Obj{"success": false}), // needs Meta's phone app push
	"horizon_send_link_to_twilight":     noService,
	"xoc_share_invite_link_to_twilight": noService,

	// ----- drive -----
	"oc_cloud_drive_create_folders": authed(func(x *exec, u *store.User) any {
		names := x.strs("folderName", "folder_name", "name", "folder_names")
		if len(names) == 0 {
			return x.unresolved("folderName")
		}
		out := []Obj{}
		for _, n := range names {
			r, _ := x.put("media", u.ID, x.str("parentFolderId", "parent_folder_id"), "FOLDER", map[string]any{"name": clip(n, 200)})
			out = append(out, Obj{"error": nil, "folder": x.mediaObj(r)})
		}
		return Obj{"request_error_code": nil, "results": out}
	}),
	"oc_cloud_drive_create_shared_link": authed(func(x *exec, u *store.User) any {
		m, err := x.s.Store.RecordByID(x.ctx, "media", x.str("fileId", "file_id"))
		if !x.ok(err) || m.UserID != u.ID || m.Status == "FOLDER" {
			return nil
		}
		r, _ := x.put("media_share", u.ID, m.ID, "ACTIVE", nil)
		return Obj{"shared_link": Obj{"url": x.s.PublicBaseURL + "/media/shared/" + r.ID}}
	}),

	// ----- surveys and session context -----
	"survey_integration_point":                   constant(Obj{"survey_session": nil}),
	"standalone_survey_session":                  noService,
	"rainbow_register_answers":                   logged("survey_answer", success),
	"rainbow_submit_event":                       logged("survey_answer", success),
	"xoc_update_user_session_in_vr_context_data": constant(Obj{"user_session_in_vr": nil}),

	// ----- search -----
	"partitioned_entities":                    authed(func(x *exec, u *store.User) any { return x.partitioned(u) }),
	"fetch__XOCHzOSSearchPartitionedEntities": authed(func(x *exec, u *store.User) any { return x.partitioned(u) }),

	// ----- saved worlds -----
	"oc_horizon_vr_save": authed(func(x *exec, u *store.User) any {
		id := x.str("world_id", "destination_id", "horizon_world_id", "id")
		if id == "" {
			return x.unresolved("world id")
		}
		w := stateObj(x.stateOf(u.ID), "saved_worlds")
		if x.op == "HorizonWorldsUnsaveMutation" {
			delete(w, id)
		} else {
			w[id] = true
		}
		x.setState(u.ID, "saved_worlds", w)
		return Obj{"destination": Obj{"id": id}}
	}),

	"fx_identity_management":                       constant(Obj{"identities_and_central_identities": Obj{"linked_identities_to_pci": []Obj{}}}),
	"fxcal_settings":                               constant(Obj{"node": Obj{"all_linked_accounts_with_ob_ids": []Obj{}}}),
	"employee_social_banner":                       constant(Obj{"show_banner": false}),
	"xoc_horizon_instance_precheck":                constant(Obj{"can_join": false, "blockees_in_world": []Obj{}, "error": nil, "route_uri": nil}),
	"xoc_genai_background_prompt":                  constant(Obj{"suggestions": []Obj{}}),
	"xoc_genai_imagine_avatar_profile_backgrounds": constant(Obj{"genai_backgrounds_options": conn(nil)}),
	"xoc_giphy_query":                              constant(Obj{"gifs": conn(nil)}),
	"xoc_youtube_search":                           constant([]Obj{}),
	"xoc_youtube_video_id_search":                  constant([]Obj{}),
	"recommended_worlds":                           constant(conn(nil)),
	"xoc_navigator_worlds_feeds":                   constant(conn(nil)),

	// ----- Horizon Worlds, livestreaming to Facebook, bloks UI, Meta AI -----
	"fetch__XFBHorizonWorld": noService, "fetch__ApplicationPresenceStatusDefinition": noService, "fetch__XOCFBHorizonEventView": noService,
	"horizon_create_spawned_portal_for_world": noService, "oc_horizon_create_spawned_portal": noService,
	"hz_twilight_overlay_root": noService, "hz_website_overlay_root": noService, "xoc_destination_details_info": noService,
	"xoc_cloud_gaming_horizon_update_first_travel": noService, "xoc_cloud_horizon_check_queue": noService, "xoc_cloud_horizon_close_session": noService,
	"xoc_horizon_gen_limbo": noService, "xoc_horizon_instance_kick_users": noService, "xoc_horizon_negotiate_sdp": noService,
	"xoc_horizon_world_inactivity_timeout": noService, "xoc_horizon_worlds_content": noService,
	"xoc_oc_horizon_join_world_link_generation_mutation": noService, "xoc_oc_horizon_join_world_private_mutation": noService, "xoc_oc_subscribe_user_joinability": noService,
	"xfb_vote_horizon_user_poll_option": noService,
	"xfb_live_video_create":             noService, "vr_go_live_video_end": noService, "xfb_live_video_update_currently_active_application": noService,
	"xfb_live_video_comment_create_subscribe": noService, "xfb_video": noService, "xfb_viewer": noService,
	"bloks_app": noService, "bloks_action": noService, "avatar_dynamic_user_config": noService, "avatar_vr_convergence2": noService, "fetch_fallback_image_url": noService,
}
