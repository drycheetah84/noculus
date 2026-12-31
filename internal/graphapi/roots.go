package graphapi

import (
	"encoding/json"

	"github.com/quest-private/meta-backend/internal/store"
)

// roots maps every top-level response field to its resolver.
var roots = mergeRoots(viewerRoots, socialRoots, groupRoots, appRoots, deviceRoots, serviceRoots, mediaRoots, legacyRoots,
	setupRoots, storeRoots, reportRoots, avatarRoots)

func mergeRoots(ms ...map[string]rootFunc) map[string]rootFunc {
	out := map[string]rootFunc{}
	for _, m := range ms {
		for k, f := range m {
			if _, dup := out[k]; dup {
				panic("graphapi: duplicate resolver for " + k)
			}
			out[k] = f
		}
	}
	return out
}

// rootOverrides pins the top-level field of operations whose caller is
// stripped so far that extraction could not link the two. Names come from the
// string constants next to the call. Entries are dotted paths, "[]" marks a
// list; fields already known from another caller need no path.
var rootOverrides = map[string][]string{
	"DeeplinkTargetQuery": {"deeplink_target.if_viewer_can_travel.vr_apps_for_deeplink_target[].grouping", "deeplink_target.vr_apps_for_deeplink_target[].grouping", "deeplink_target.if_viewer_can_travel.vr_apps_for_deeplink_target[]"},
	"HzGlobalSearchHorizonEntitiesObserveAppEntityLiveQuery":          {"node"},
	"HzGlobalSearchHorizonEntitiesObservePeopleEntityLiveQuery":       {"node"},
	"HzGlobalSearchHorizonEntitiesAppEntitiesPaginationQuery":         {"fetch__XOCHzOSSearchPartitionedEntities.people.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.apps.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.movie.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.series.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.sports_events.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.xbox.edges[].node"},
	"HzGlobalSearchHorizonEntitiesMovieEntitiesPaginationQuery":       {"fetch__XOCHzOSSearchPartitionedEntities.people.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.apps.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.movie.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.series.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.sports_events.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.xbox.edges[].node"},
	"HzGlobalSearchHorizonEntitiesPeopleEntitiesPaginationQuery":      {"fetch__XOCHzOSSearchPartitionedEntities.people.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.apps.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.movie.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.series.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.sports_events.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.xbox.edges[].node"},
	"HzGlobalSearchHorizonEntitiesSportsEventEntitiesPaginationQuery": {"fetch__XOCHzOSSearchPartitionedEntities.people.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.apps.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.movie.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.series.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.sports_events.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.xbox.edges[].node"},
	"HzGlobalSearchHorizonEntitiesTVSeriesEntitiesPaginationQuery":    {"fetch__XOCHzOSSearchPartitionedEntities.people.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.apps.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.movie.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.series.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.sports_events.edges[].node", "fetch__XOCHzOSSearchPartitionedEntities.xbox.edges[].node"},
	"ConsentPlatformTriggerHandlerEventQuery":                         {"fetch_consent_trigger_handlers"},
	"RLTSMunchLaunchConsentFlowQuery":                                 {"launch_consent_flow_untyped"},
	"CurrentRosterUsersQuery":                                         {"viewer.user.lobby_roster.edges[].node.profile_photo", "viewer.user.lobby_roster.edges[].node.follow_status"},
	"AppGroupingRestrictions":                                         {"viewer.user.privacy_settings_list.edges[].node"},
	"UpdatedConsentDecisionsQuery":                                    {"rl_consent_wrapper.updated_rl_xdevice_decisions[]"},
	"PeopleFollowCountsLiveQuery":                                     {"viewer.recently_met", "viewer.user.follows", "viewer.user.followers", "viewer.user.follower_requests_received"},
	"PrivacySocialBlockedUsersQuery":                                  {"viewer.user.blocked_users.edges[].node.profile_photo", "viewer.user.blocked_users.page_info"},
	"BlockListsQuery":                                                 {"viewer.blockees.edges[].node.profile_photo", "viewer.blockees.page_info", "viewer.user.blocked_users.edges[].node.profile_photo"},
	"AvatarMAXAssignAvatarFromAvatarIdMutation":                       {"assign_avatar"},
	"AvatarMAXAssignAvatarUseCaseFromAvatarIdMutation":                {"assign_avatar"},
	"AvatarMAXGetAvatarsGetAllAvatarsQuery":                           {"viewer.user.avatar_v3", "viewer.avatar"},
	"AppNotificationMediumCategoryPreferencesQuery":                   {"viewer.user.notification_user_app_categories_preferences.edges[].node", "viewer.user.notification_user_app_mediums_preferences.edges[].node"},
	"AudienceAndVisibilityQuery":                                      {"viewer.user.privacy_settings_list.edges[].node", "viewer.user.settingsList.edges[].node"},
	"CanUserSubmitFeedback":                                           {"node"},
	"CanUserSubmitFeedbackForApps":                                    {"nodes"},
	"AppUpdateDevPostQuery":                                           {"node"},
	"CastOCCastingLinkMutation":                                       {"xoc_create_cast_link"},
	"CastingAnywhereSendEmail":                                        {"cast_anywhere_send_email"},
	"CastNotificationSendMutation":                                    {"cast_notification_send"},
	"CastingStateMutation":                                            {"casting_state_update"},
	"HeadsetCastingClearHandshake":                                    {"viewer_set_cast_session_handshake"},
	"HWMOculusDeviceCreateMessengerGuestSessionMutation":              {"xhw_create_guest_user_casting"},
	"OCCreateCastAnywhereLink":                                        {"xoc_create_cast_anywhere_link"},
	"CheckBlockingConsentFlowsQuery":                                  {"rl_consent_wrapper.check_blocking_consent_flows.flows"},
	"ConsentPlatformEventMutation":                                    {"consent_event"},
	"ConsentPlatformPostPromptOutcomeMutation":                        {"post_prompt_outcome_untyped"},
	"ConsentPlatformPromptInteractionsServerMutation":                 {"prompt_interactions_untyped"},
	"ConsentPlatformFetchPromptsQuery":                                {"fetch_prompts_untyped"},
	"ConsentPlatformFlowStatusQuery":                                  {"consent_flow_status"},
	"ConsentPlatformFetchConsentHandlersQuery":                        {"fetch_consent_trigger_handlers"},
	"ConsentPlatformTriggerHandlerEventMutation":                      {"record_trigger_handler_event"},
	"ConsentPlatformLaunchConsentFlowQuery":                           {"launch_consent_flow_untyped"},
	"RLCPConsentMutation":                                             {"set_rl_xdevice_consent"},
	"FBfetch1on1CutoverThreadsParticipantsQuery":                      {"viewer.user.message_threads"},
	"FetchAvatarImageQuery":                                           {"viewer.user.avatar_v3.oculus_people_tab_expressions.static_avatar", "viewer.user.avatar_v3.oculus_people_tab_expressions.idle_avatar", "viewer.user.profile_photo"},
	"GetWifiHashingSalt":                                              {"xfb_xr_wifi_hashing_salt_get"},
	"CreateWifiHashingSalt":                                           {"xfb_xr_wifi_hashing_salt_create"},
	"HideEntitlementMutation":                                         {"entitlement_set_hidden"},
	"HideAppGrouping":                                                 {"xoc_app_grouping_hide"},
	"UnhideAppGrouping":                                               {"xoc_app_grouping_unhide"},
	"HorizonWorldsFeedQuery":                                          {"xoc_navigator_worlds_feeds"},
	"HorizonWorldsUnsaveMutation":                                     {"oc_horizon_vr_save"},
	"InAppFeedbackCreateMutation":                                     {"xoc_in_app_feedback_create"},
	"LiveVideoCommentCreateSubscription":                              {"xfb_live_video_comment_create_subscribe"},
	"LivestreamCreateVideoMutation":                                   {"xfb_live_video_create"},
	"LivestreamEndVideoMutation":                                      {"vr_go_live_video_end"},
	"LivestreamUpdateCurrentAppMutation":                              {"xfb_live_video_update_currently_active_application"},
	"LivestreamVideoLiveQuery":                                        {"xfb_video"},
	"LivestreamVideoQuery":                                            {"xfb_video"},
	"YoutubeSearchQuery":                                              {"xoc_youtube_search"},
	"YoutubeVideoSearchQuery":                                         {"xoc_youtube_video_id_search"},
	"MvanResourcesRestrictedLaunchQuery":                              {"integrity_resources"},
	"OcAppAttestationAndroidKeyAttestationChallengeCreate":            {"xfb_app_attestation_android_keystore_challenge_create"},
	"OcAppAttestationAndroidKeyStoreKeyNonceCreateMutation":           {"xfb_app_attestation_android_keystore_key_nonce_create"},
	"OrcaVRAppEntitlementQuery":                                       {"xoc_apps_for_package_names"},
	"PeopleTabGroupsQuery":                                            {"viewer", "vr_group_list"},
	"PrivacyAutoFollow":                                               {"viewer.user.privacy_settings_list.edges[].node", "viewer.user.settingsList.edges[].node", "viewer.user"},
	"PrivacyDiscoverability":                                          {"viewer.user.privacy_settings_list.edges[].node", "viewer.user.settingsList.edges[].node", "viewer.user.foa_discoverability_settings[]"},
	"PrivateProfile":                                                  {"viewer"},
	"PrivateProfileMutation":                                          {"privacy_concept_set_privacy"},
	"PrivacyConceptMutation":                                          {"privacy_concept_set_privacy"},
	"PrivacySocialUnblockUserMutation":                                {"user_unblock"},
	"SetHeadsetNotifTargetIsEnabledMutation":                          {"xoc_set_headset_notif_target_is_enabled"},
	"SetMediaAutoSyncStatusMutation":                                  {"set_vr_media_auto_sync_status"},
	"SurveyBloksAppRootQuery":                                         {"bloks_app"},
	"SurveyBloksAsyncActionQuery":                                     {"bloks_action"},
	"SubmitSurveyMutation":                                            {"rainbow_register_answers"},
	"UpdateMediaLastAutoSyncedTimeMutation":                           {"set_vr_media_auto_sync_status"},
	"UserActiveStatusMutation":                                        {"privacy_concept_set_privacy"},
	"UserActiveStatusQuery":                                           {"viewer.user.activeStatus.edges[].node", "viewer.user.active_status.edges[].node", "viewer.user.privacy_settings_list.edges[].node"},
	"XRCreateDiscoverablePeer":                                        {"xfb_xr_create_discoverable_peer"},
	"XRDeleteDiscoverablePeer":                                        {"xfb_xr_delete_discoverable_peer"},
	"XRQueryDiscoverablePeer":                                         {"xr_query_discoverable_peer"},
	"XRMarkSystemColocationPeerAsDiscovered":                          {"xr_mark_system_colocation_peer_as_discovered_v2"},
	"XRUpdateDiscoverablePeerDiscoverabilityMutation":                 {"xfb_xr_update_discoverable_peer"},
	"CreateDiscoverableSharedSessionV2":                               {"xfb_xr_create_discoverable_peer"},
	"CreateGuestUserMutation":                                         {"create_guest_user"},
}

// ---------- operation helpers ----------

// unresolved records that a mutation could not be carried out because its
// arguments were not understood. The client gets null, never a false success.
func (x *exec) unresolved(what string) any {
	keys := []string{}
	for k := range x.args {
		keys = append(keys, k)
	}
	if x.s.Log != nil {
		x.s.Log.Warn("graphql arguments not understood", "operation", x.op, "missing", what, "argument_names", keys)
	}
	b, _ := json.Marshal(map[string]any{"missing": what, "argument_names": keys})
	_ = x.s.Store.InsertUnknownOperation(x.ctx, x.req.DocID, x.op, "arguments:"+x.req.AppHint, b)
	return nil
}

// authed wraps a resolver that needs a signed-in user.
func authed(f func(x *exec, u *store.User) any) rootFunc {
	return func(x *exec) any {
		u := x.user()
		if u == nil {
			return nil
		}
		return f(x, u)
	}
}

func constant(v any) rootFunc { return func(*exec) any { return v } }

var success = Obj{"success": true, "is_success": true}

// noService answers features that depend on a Meta or third-party service
// this server deliberately does not provide; the clients show them as empty.
var noService = constant(nil)

func (x *exec) viewerResult() Obj { return Obj{"viewer": func() any { return x.viewerObj() }} }

func (x *exec) put(kind, user, subject, status string, data map[string]any) (store.Record, bool) {
	r, err := x.s.Store.PutRecord(x.ctx, store.Record{Kind: kind, UserID: user, Subject: subject, Status: status, Data: data}, 0)
	x.fail(err)
	return r, x.err == nil
}

// ---------- viewer ----------

var viewerRoots = map[string]rootFunc{
	"viewer": func(x *exec) any {
		if x.user() == nil {
			return nil
		}
		return x.viewerObj()
	},
	"me": func(x *exec) any {
		if x.viewer == nil && x.device != "" { // headset nobody signed in to yet
			return Obj{"hwm_device": func() any { return x.managedDevice() }, "owned_devices": conn(nil)}
		}
		if u := x.user(); u != nil {
			return x.userObj(*u)
		}
		return nil
	},
}

func (x *exec) viewerObj() any {
	u := x.viewer
	if u == nil {
		return nil
	}
	self := func() any { return x.userObj(*u) }
	st := x.stateOf(u.ID)
	target := func() any {
		t := x.target("user_id", "oc_user_id", "target_user_id", "userID", "userId", "id")
		if t == nil {
			return nil
		}
		return x.userObj(*t)
	}
	suggest := func() any { return x.page(x.users(x.s.Store.SuggestedUsers(x.ctx, u.ID, maxPage))) }
	met := func() any {
		us, err := x.recentlyMet(u.ID)
		if !x.ok(err) {
			return conn(nil)
		}
		nodes := []Obj{}
		for i := range us {
			t := us[i]
			nodes = append(nodes, Obj{"detailed_context_string": "", "peer": func() any { return x.userObj(t) }})
		}
		return x.page(nodes)
	}
	joinable := func() any {
		us, err := x.mutuals(u.ID)
		if !x.ok(err) {
			return conn(nil)
		}
		nodes := []Obj{}
		for _, t := range us {
			if o := x.userObj(t); o["is_presence_deeplink_joinable"] == true {
				nodes = append(nodes, o)
			}
		}
		c := conn(nodes)
		for _, e := range c["edges"].([]Obj) {
			for k, v := range e["node"].(Obj) {
				e[k] = v
			}
		}
		return c
	}
	invites := func() any { return x.receivedInvites(*u) }
	none := conn(nil)
	o := Obj{"__typename": "Viewer", "id": u.OculusID, "viewer_id": u.OculusID, "user": self, "user1P": self, "user1_p": self,
		"user_or_blocked_user": target, "blockees": func() any { return x.page(x.users(x.s.Store.EdgeTargets(x.ctx, u.ID, store.EdgeBlock))) },
		"people_you_may_know": suggest, "recently_met": met, "recently_met_oculus_party": met, "recently_met_groups": none,
		"joinable_users": joinable, "joinable_invites": invites, "travel_invites_for_category": invites,
		"entitlements":                      func() any { return x.page(x.entitlements()) },
		"group_launch_destinations":         func() any { return x.launchDestinations() },
		"twilight_friends_subfeed":          none,
		"contextual_search":                 func() any { return x.contextualSearch(u) },
		"join_code":                         func() any { return x.joinCode(u.ID) },
		"open_groups_notice":                nil,
		"mr_profile_nux":                    func() any { return x.profileNux(u.ID) },
		"abuse_report_config":               Obj{"brand_logo": nil, "demarcation_nux_string": "Reports go to the administrators of this server.", "show_demarcation_nux": st["seen.abuse_nux"] != true},
		"can_create_adult_only_communities": false, "can_create_minor_eligible_communities": true,
		"eligible_promotions": none, "fb_linked_status": "NOT_LINKED",
		"family_info":                            Obj{"access_restrictions": Obj{"visibility_settings_cap": "ALLOW_JOINABLE"}},
		"frlm_account":                           Obj{"photos_hub": func() any { return x.photosHub(u) }},
		"account":                                Obj{"id": u.OculusID, "photos_hub": func() any { return x.photosHub(u) }},
		"actor":                                  Obj{"id": u.OculusID, "photos_hub": func() any { return x.photosHub(u) }},
		"account_user":                           Obj{"id": u.OculusID, "friends": none}, // Facebook friends and chats
		"message_threads":                        none,
		"is_oculus_developer":                    true,
		"is_oculus_employee":                     false,
		"is_fb_employee":                         false,
		"privacy_audience_options":               func() any { return x.audienceOptions(u) },
		"horizon_product_integrity_gating_check": nil,
		"hubble":                                 none, "pipelines": Obj{"mrhf_see_more": none},
		"linked_accounts_info":        Obj{"facebook_account": nil},
		"neutral_age_gate":            nil, // no gate: account age is handled by whoever runs the server
		"oculus_universal_experience": Obj{"story_units_results": none},
		"xmfc_viewer_info":            Obj{"salsa_age": false},
		"is_salsa":                    false,
		"horizon_saved_worlds":        func() any { return x.savedWorlds(*u) },
		"avatar":                      func() any { return x.userObj(*u)["avatar_v3"] },
	}
	if x.relay {
		x.storeViewer(u, o)
	}
	return o
}

func (x *exec) recentlyMet(uid string) ([]store.User, error) {
	us, err := x.s.Store.EdgeTargets(x.ctx, uid, store.EdgeMet)
	if err != nil {
		return nil, err
	}
	hid, err := x.s.Store.EdgeTargets(x.ctx, uid, store.EdgeHideMet)
	if err != nil {
		return nil, err
	}
	skip := map[string]bool{}
	for _, h := range hid {
		skip[h.ID] = true
	}
	out := []store.User{}
	for _, m := range us {
		if !skip[m.ID] && !x.relation(m.ID).blocked() {
			out = append(out, m)
		}
	}
	return out, nil
}

func (x *exec) profileNux(uid string) Obj {
	nodes := []Obj{}
	for k, v := range stateObj(x.stateOf(uid), "profile_nux") {
		nodes = append(nodes, Obj{"nux_type": k, "interaction_type": v})
	}
	return conn(nodes)
}
