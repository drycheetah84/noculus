package graphapi

import "github.com/quest-private/meta-backend/internal/store"

// The avatar editor downloads its bodies, clothes and shaders from Meta. This
// server has none of them, so the editor is told that it is unavailable and
// shows that message instead of an empty mirror.

const avatarNotice = "Meta's avatar assets aren't available on this server. You can still use a photo as your profile picture."

var avatarConfigSaved = authed(func(x *exec, u *store.User) any {
	x.setState(u.ID, "avatar_config", x.args)
	return Obj{"client_mutation_id": x.mutationID(), "avatar_id": u.OculusID}
})

func (x *exec) maxAvatars() Obj {
	return Obj{"show_save_sheet": false, "all_avatars": []Obj{}, "all_max_avatars": []Obj{}, "max_avatar_by_id": nil}
}

var avatarRoots = map[string]rootFunc{
	"avatar_editor_client_settings": constant(Obj{"deprecated_version_info": Obj{"deprecated": true, "message_title": "Avatar editor unavailable", "message_body": avatarNotice},
		"hide_mirror_on_startup": true, "image_caching": Obj{"enabled": false}, "live_editing": Obj{"enabled": false}, "memory_buffer": Obj{"buffer_bytes": 0}, "use_2d_fallback": true, "enable_unified_pdp": false}),
	"avatar_editor_save_avatar":                        avatarConfigSaved,
	"save_avatar_dynamic_user_config":                  avatarConfigSaved,
	"avatar_acquire_free_item":                         noService,
	"equip_avatar_from_pdp_listing":                    constant(Obj{"success": false}),
	"xfb_avatar_max_assign_avatar_from_avatar_id":      authed(func(x *exec, u *store.User) any { return x.maxAvatars() }),
	"xfb_avatar_max_assign_avatar_from_fanta_offer_id": authed(func(x *exec, u *store.User) any { return x.maxAvatars() }),
	"xfb_avatar_max_get_avatars":                       authed(func(x *exec, u *store.User) any { return x.maxAvatars() }),
	"xfb_horizon_claim_reward":                         noService,
	"xfb_increment_has_seen_nux": authed(func(x *exec, u *store.User) any {
		k := clip(x.str("nux_key"), 200)
		if k == "" {
			return x.unresolved("nux_key")
		}
		n, _ := stateObj(x.stateOf(u.ID), "nux_seen")[k].(float64)
		x.mark(u, "nux_seen", k, int(n)+1)
		return Obj{"number_of_times_seen": int(n) + 1}
	}),
	"avatar_batch_full_previews_v2":                          constant([]Obj{}),
	"avatar_character_presets_for_nux":                       constant([]Obj{}),
	"avatar_choice_key_legacy_mapping":                       constant([]Obj{}),
	"avatar_choice_previews":                                 constant(conn(nil)),
	"avatar_dynamic_starting_ownables_config":                constant(Obj{"starting_ownables_config": []Obj{}}),
	"avatar_editor_isolated_previews":                        constant(Obj{"is_enabled": false, "is_enabled_in_cart": false, "enable_relay_cache_optimization": false}),
	"avatar_editor_m6_terms_of_service_notice":               constant(Obj{"should_show_in_rux": false, "tos_url": nil}),
	"avatar_editor_nux_counter_root_call":                    constant(Obj{"enable": false}),
	"avatar_editor_store_home_feed":                          constant(Obj{"enable_home_feed": false, "home_feed_layout_v2": nil, "store_home_module_listings": conn(nil)}),
	"avatar_editor_store_monetizer_payee_info":               constant([]Obj{}),
	"avatar_horizon_gating_values":                           constant(Obj{"enable_meta_credit": false, "enable_meta_credit_seeding": false}),
	"avatar_vr_convergence_2":                                constant(Obj{"vr_avatar_editor_flow_data": nil, "should_block_user_for_os_update": false}),
	"editor_live_editing_settings":                           noService,
	"fetch__AvatarEditorPaletteItems":                        noService,
	"fetch__AvatarEditorRootObject":                          noService,
	"style2_revision_data":                                   noService,
	"vr_avatar_editor_disable_color_picker_choices":          constant(Obj{"choice_ids": []any{}, "choice_key_ids": []any{}}),
	"vr_avatar_editor_qe_bool_value":                         constant(false),
	"xfb_avatar_display_category_filter_options_for_listing": constant([]Obj{}),
	"xfb_avatar_editor_root":                                 noService,
	"xfb_avatar_generated_presets_with_existing_avatar":      constant(Obj{"is_first_tile_existing_avatar": false, "presets": []Obj{}}),
}
