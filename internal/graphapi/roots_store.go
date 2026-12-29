package graphapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/store"
)

var errNoPayments = &apiError{http.StatusBadRequest, 100, "Nothing is sold on this server. Ask its administrator for this app."}

// storeItem is the app a Store mutation is about, named by item or offer id.
func (x *exec) storeItem() (store.App, bool) {
	id := strings.TrimPrefix(x.str("offer_id", "item_id", "item", "application_id", "application", "app_id", "content_object_id", "node_id"), offerPrefix)
	if id == "" {
		id = strings.TrimPrefix(x.str("entry_id"), "wish:")
	}
	if id == "" {
		return store.App{}, false
	}
	a, err := x.s.Store.AppByID(x.ctx, id)
	return a, x.ok(err) && x.visible(a)
}

// acquire adds a free app to the viewer's library. Everything else is
// refused with a message, never silently.
func (x *exec) acquire(u *store.User) (store.App, bool) {
	a, ok := x.storeItem()
	if !ok {
		x.fail(errNoPayments)
		return a, false
	}
	if x.entitled(a.ID) {
		return a, true
	}
	if !isFree(a) || !a.Published || meta(a)["coming_soon"] == true {
		x.fail(errNoPayments)
		return a, false
	}
	x.fail(x.s.Store.GrantEntitlement(x.ctx, u.ID, a.ID, "store_free"))
	return a, x.err == nil
}

func (x *exec) orderObj(a store.App) Obj {
	item := func() any { return x.appObj(a) }
	return Obj{"__typename": "Order", "id": "order:" + a.ID, "order_status": "PURCHASED", "app_store_item": item, "item_entitlement": func() any { return x.grantObj(a) }, "payment_method": nil,
		"funding_source": nil, "is_subscription": false, "is_preorder": false, "is_sent_gift": false, "is_tax_exclusive": false, "is_meta_credit": false, "is_platform_currency": false,
		"is_meta_credit_funding_eligible": false, "eligible_incentives_info": []Obj{}, "pre_purchase_messages": []Obj{}, "supported_refund_methods": []any{}, "refund_status": nil, "subscription": nil, "sent_gift": nil,
		"viewer": func() any { return x.viewerObj() },
		"purchase": Obj{"id": "purchase:" + a.ID, "price": zeroPrice(), "total": zeroPrice(), "total_to_charge": zeroPrice(), "tax": zeroPrice(), "usable_credit": zeroPrice(), "is_payment_method_required": false,
			"creation_time": time.Now().Unix(), "purchase_time": time.Now().Unix(), "price_meta_credit": nil, "total_to_charge_meta_credit": nil}}
}

func (x *exec) grantObj(a store.App) Obj {
	o := Obj{"__typename": "Entitlement", "id": a.ID}
	if e, ok := x.appObj(a)["entitlement"].(func() any)().(Obj); ok {
		o = e
	}
	o["is_active"] = true
	o["item"] = func() any { return x.appObj(a) }
	return o
}

var takeFree = authed(func(x *exec, u *store.User) any {
	a, ok := x.acquire(u)
	if !ok {
		return nil
	}
	return Obj{"entitlement": func() any { return x.grantObj(a) }, "order": func() any { return x.orderObj(a) }, "viewer": func() any { return x.viewerObj() },
		"items": func() any { return []Obj{x.appObj(a)} }, "related_entitlements": []Obj{}, "card_payment_method_info_3ds2": nil}
})

// confirmFree answers the last step of a purchase for an app the viewer
// already received in the step before.
var confirmFree = authed(func(x *exec, u *store.User) any {
	id, ok := strings.CutPrefix(x.str("order_id"), "order:")
	a, err := x.s.Store.AppByID(x.ctx, id)
	if !ok || !x.ok(err) || !x.entitled(a.ID) {
		x.fail(errNoPayments)
		return nil
	}
	return Obj{"entitlement": func() any { return x.grantObj(a) }, "order": func() any { return x.orderObj(a) }, "viewer": func() any { return x.viewerObj() },
		"items": func() any { return []Obj{x.appObj(a)} }, "related_entitlements": []Obj{}}
})

// noPayments answers everything that needs a card, credit or a subscription.
var noPayments = authed(func(x *exec, u *store.User) any { x.fail(errNoPayments); return nil })

func (x *exec) acked() Obj { return Obj{"client_mutation_id": x.mutationID()} }

var acknowledged = authed(func(x *exec, u *store.User) any { return x.acked() })

// setPref stores one of the viewer's Store settings and returns the user.
func setPref(key string, value func(x *exec) (any, bool)) rootFunc {
	return authed(func(x *exec, u *store.User) any {
		v, ok := value(x)
		if !ok {
			return x.unresolved(key)
		}
		x.setState(u.ID, key, v)
		return Obj{"user": func() any { return x.userObj(*u) }, "client_mutation_id": x.mutationID()}
	})
}

func enabledArg(keys ...string) func(x *exec) (any, bool) {
	return func(x *exec) (any, bool) {
		switch strings.ToUpper(x.str(keys...)) {
		case "TRUE", "ON", "ENABLED", "ENABLE", "OPT_IN", "1":
			return true, true
		case "FALSE", "OFF", "DISABLED", "DISABLE", "OPT_OUT", "0":
			return false, true
		}
		return nil, false
	}
}

// mark sets one key of a per-user set.
func (x *exec) mark(u *store.User, set, key string, v any) {
	m := stateObj(x.stateOf(u.ID), set)
	if v == nil {
		delete(m, key)
	} else {
		m[key] = v
	}
	x.setState(u.ID, set, m)
}

func (x *exec) wish(u *store.User, add bool) any {
	a, ok := x.storeItem()
	if !ok {
		return x.unresolved("item_id")
	}
	if add {
		x.mark(u, "wishlist", a.ID, time.Now().Unix())
	} else {
		x.mark(u, "wishlist", a.ID, nil)
	}
	return Obj{"item": func() any { return x.appObj(a) }, "viewer": func() any { return x.viewerObj() }}
}

func (x *exec) emptyStory() Obj {
	return Obj{"id": x.str("story_id", "content_object_id"), "secondary_actions_info": []Obj{}}
}

func (x *exec) userSearchResults(u *store.User) Obj {
	nodes := []Obj{}
	if q := x.searchText(); q != "" {
		us, err := x.s.Store.SearchUsers(x.ctx, u.ID, q, 50)
		x.fail(err)
		for _, t := range us {
			o := x.userObj(t)
			o["__typename"], o["user"], o["search_name"], o["is_facebook_friend"] = "UserSearchResult", func() any { return x.userObj(t) }, t.DisplayName, false
			nodes = append(nodes, o)
		}
	}
	return Obj{"results": conn(nodes)}
}

func (x *exec) scopedUsers(keys ...string) []Obj {
	out := []Obj{}
	for _, t := range x.targets(keys...) {
		o := x.userObj(t)
		o["relationships_with_viewer"] = conn(nil)
		out = append(out, o)
	}
	return out
}

func (x *exec) partyReply(p store.Party) Obj {
	return Obj{"party": func() any { return x.partyObj(p) }, "viewer": func() any { return x.viewerObj() }}
}

// askForApp records that the viewer would like an app; the administrator sees
// the request and can grant it.
func (x *exec) askForApp(u *store.User) any {
	a, ok := x.storeItem()
	if !ok {
		return x.unresolved("item")
	}
	rs, err := x.s.Store.Records(x.ctx, "app_request", u.ID, a.ID, 1)
	x.fail(err)
	var r store.Record
	if len(rs) > 0 {
		r = rs[0]
	} else {
		r, _ = x.put("app_request", u.ID, a.ID, "PENDING", map[string]any{"gifter": clip(x.str("gifter"), 200)})
	}
	return Obj{"gift_request": Obj{"id": r.ID, "item": func() any { return x.appObj(a) }, "status": r.Status}, "client_mutation_id": x.mutationID(), "success": true}
}

// storeNode resolves the ids that the Store objects are given here.
func (x *exec) storeNode(id string) any {
	kind, rest, _ := strings.Cut(id, ":")
	switch kind {
	case "app_store":
		return x.storeObj()
	case storeViewID:
		return x.storeViewObj()
	case "section":
		return x.sectionObj(id)
	case "review":
		if r, err := x.s.Store.RecordByID(x.ctx, "app_review", id); x.ok(err) {
			return x.reviewObj(r)
		}
	case "shelf":
		k, q, _ := strings.Cut(rest, ":")
		if s, ok := x.searchShelf(k, q); ok {
			return s
		}
	case "wish":
		if a, err := x.s.Store.AppByID(x.ctx, rest); x.viewer != nil && x.ok(err) && x.visible(a) {
			o := x.wishEntry(*x.viewer, a.ID, x.appObj(a))
			o["__typename"] = "WishlistEntry"
			return o
		}
	case "wishlist":
		if x.viewer != nil && rest == x.viewer.OculusID {
			o := x.wishlist(*x.viewer)
			o["__typename"] = "Wishlist"
			return o
		}
	case "order":
		if a, err := x.s.Store.AppByID(x.ctx, rest); x.ok(err) && x.entitled(a.ID) {
			return x.orderObj(a)
		}
	}
	return nil
}

var storeRoots = map[string]rootFunc{
	// ----- getting apps -----
	"entitle_user":                                        takeFree,
	"create_order":                                        takeFree,
	"confirm_order":                                       confirmFree,
	"create_order_for_sku":                                noPayments,
	"confirm_iap_order":                                   confirmFree,
	"add_credit_card":                                     noPayments,
	"authorize_credit_card":                               noPayments,
	"app_redeem_coupon":                                   noPayments,
	"app_referral_redeem_store_credit":                    noPayments,
	"apply_order_promo_code":                              noPayments,
	"remove_order_promo_code":                             noPayments,
	"cancel_order":                                        noPayments,
	"uncancel_order":                                      noPayments,
	"create_digital_content_purchased_order":              noPayments,
	"dcp_create_iap_purchase_quote":                       noPayments,
	"digital_order_update_payment_method":                 noPayments,
	"disable_payment_credential":                          noPayments,
	"set_default_payment_credential":                      noPayments,
	"fbpay_account_mutation":                              noPayments,
	"fbpay_auth_factor_verification":                      noPayments,
	"get_server_encryption_key":                           noPayments,
	"init_link_paypal":                                    noPayments,
	"mvm_create_order":                                    noPayments,
	"mvm_confirm_order":                                   noPayments,
	"redeem_gift":                                         noPayments,
	"xoc_apply_payment_option":                            noPayments,
	"xoc_remove_payment_option":                           noPayments,
	"xoc_request_one_time_passcode":                       noPayments,
	"xoc_create_order_for_platform_currency":              noPayments,
	"xoc_create_quest_cash_subscription":                  noPayments,
	"xoc_subscription_claim_winback":                      noPayments,
	"xoc_subscription_redeem_extension":                   noPayments,
	"oc_xgpp_initiate_activation":                         noPayments,
	"xfb_meta_credit_transfer_mutation":                   noPayments,
	"xoc_create_currency_gift_request":                    noPayments,
	"xfb_mv_preteen_jetpack_request":                      noPayments,
	"set_purchase_requirement":                            noPayments,
	"xoc_initiate_3ds_in_twilight":                        noService,
	"xfb_meta_credit_seeding_mutation":                    constant([]Obj{}),
	"oc_xgpp_cancel":                                      constant(Obj{"success": false}),
	"send_add_payment_method_notification":                constant(Obj{"success": false}),
	"cmpi_3ds2_lookup_query":                              noService,
	"fetch__ExternalCreditCard":                           noService,
	"fetch__DigitalGift":                                  noService,
	"mvm_digigoods_listing_pdp_data":                      noService,
	"mvm_meta_credit_list":                                constant([]Obj{}),
	"xfb_jetpack_expiring_seeded_balance":                 constant([]Obj{}),
	"xfb_jetpack_strings":                                 noService,
	"unified_wallet_disclaimer":                           noService,
	"meta_pay_wallet_enabled_in_ac":                       constant(false),
	"should_show_mpw_credential_disclaimer":               constant(false),
	"quest_cash_subscription_options":                     constant(Obj{"cadences": []any{}, "price_tiers": []Obj{}, "quest_cash_subscription": nil}),
	"xoc_credit_amount_options":                           constant(Obj{"price_points": []Obj{}, "variable_load": nil, "footer_message": nil, "warning": nil}),
	"xfb_mv_user_salsa_status":                            constant(Obj{"is_salsa": false, "guardian_info": nil, "funding_modal_strings": nil}),
	"xoc_xgpp_xbox_app_pdp_banner_card_content":           noService,
	"fetch__XOCOCPlatformSubscriptionGenericItemsSection": noService,
	"xoc_record_platform_subscription_element_impression": constant(nil),
	"xoc_subscription_acknowledge_price_change":           noPayments,
	"user_update_subscriptions_preference":                noPayments,
	"oc_creator_affiliate_reward_accept":                  noService,
	"xoc_device_upgrade_user_opt_in":                      constant(Obj{"succeeded": false, "event": nil}),

	// ----- items -----
	"app_store_item_for_sku": authed(func(x *exec, u *store.User) any {
		app := x.str("app_id")
		ps, err := x.s.Store.Products(x.ctx, app, []string{x.str("sku")})
		if !x.ok(err) || len(ps) == 0 {
			return nil
		}
		return x.productObj(ps[0])
	}),
	"app_store_item_list_for_filtering": authed(func(x *exec, u *store.User) any {
		return x.sectionObj(firstNonEmpty(x.str("item_list_id"), sectionPrefix+"all"))
	}),
	"restriction_data_for_sku": noService,
	"register_pdp_view": authed(func(x *exec, u *store.User) any {
		if a, ok := x.storeItem(); ok {
			l := []any{a.ID}
			old, _ := x.stateOf(u.ID)["viewed_apps"].([]any)
			for _, id := range old {
				if id != a.ID && len(l) < maxRecent {
					l = append(l, id)
				}
			}
			x.setState(u.ID, "viewed_apps", l)
		}
		return x.viewerResult()
	}),
	"create_gift_request": authed(func(x *exec, u *store.User) any { return x.askForApp(u) }),
	"xoc_mark_gift_seen":  constant(success),

	// ----- wish list and saved stories -----
	"wishlist_item_add":    authed(func(x *exec, u *store.User) any { return x.wish(u, true) }),
	"wishlist_item_remove": authed(func(x *exec, u *store.User) any { return x.wish(u, false) }),
	"save_story":           authed(func(x *exec, u *store.User) any { return x.emptyStory() }),
	"unsave_story":         authed(func(x *exec, u *store.User) any { return x.emptyStory() }),
	"register_ranking_event": authed(func(x *exec, u *store.User) any {
		return Obj{"stories": []Obj{}} // no ranking model to feed
	}),
	"xoc_follow_item":   noService, // developer profiles
	"xoc_unfollow_item": noService,
	"xoc_update_user_per_ent_notification_preferences": noService,

	// ----- reviews -----
	"rate_application": authed(func(x *exec, u *store.User) any {
		a, ok := x.storeItem()
		n := x.integer(0, "quality_rating")
		if !ok || !x.entitled(a.ID) || n < 1 || n > 5 {
			return nil
		}
		_, err := x.s.Store.PutRecord(x.ctx, store.Record{ID: reviewID(a.ID, u.OculusID), Kind: "app_review", UserID: u.ID, Subject: a.ID, Status: "PUBLISHED",
			Data: map[string]any{"score": n, "title": clip(x.str("review_title"), 200), "description": clip(x.str("review_description"), 5000), "version_code": x.str("version_code")}}, 0)
		x.fail(err)
		return Obj{"application": func() any { return x.appObj(a) }}
	}),
	"unrate_application": authed(func(x *exec, u *store.User) any {
		a, ok := x.storeItem()
		if !ok {
			return nil
		}
		_, err := x.s.Store.DeleteRecord(x.ctx, "app_review", u.ID, reviewID(a.ID, u.OculusID))
		x.fail(err)
		return Obj{"application": func() any { return x.appObj(a) }}
	}),
	"app_review_rank_by_user": authed(func(x *exec, u *store.User) any {
		r, err := x.s.Store.RecordByID(x.ctx, "app_review", x.str("review_id", "quality_rating_id", "reviewID", "review", "quality_rating"))
		if !x.ok(err) {
			return x.unresolved("review id")
		}
		rank := strings.ToUpper(x.str("rank", "review_rank", "rank_type", "rank_by_user", "action"))
		if rank != "HELPFUL" && rank != "UNHELPFUL" && rank != "SPAM" {
			rank = ""
		}
		_, err = x.s.Store.PutRecord(x.ctx, store.Record{ID: r.ID + ":" + u.OculusID, Kind: "review_mark", UserID: u.ID, Subject: r.ID, Status: rank}, 0)
		x.fail(err)
		return Obj{"quality_rating": x.reviewObj(r)}
	}),
	"record_rate_and_review_prompt": authed(func(x *exec, u *store.User) any {
		if a, ok := x.storeItem(); ok {
			x.mark(u, "review_prompt", a.ID, time.Now().Unix())
		}
		return x.acked()
	}),

	// ----- search -----
	"universal_search": authed(func(x *exec, u *store.User) any {
		return Obj{"top_keywords": func() any { return x.recentSearches() }, "search_keywords_root": x.keywordsRoot()}
	}),
	"user_search": authed(func(x *exec, u *store.User) any { return x.userSearchResults(u) }),
	"recent_search_result_event": authed(func(x *exec, u *store.User) any {
		q, id := clip(x.deep("query", "query_string"), 200), clip(x.deep("object_id"), 200)
		if q != "" || id != "" {
			kind := ""
			if o, ok := x.node(id).(Obj); ok {
				kind = strings.ToUpper(scalar(o["__typename"]))
				if q == "" {
					q = scalar(o["display_name"])
				}
			}
			x.changeRecent(u, func(k, o string) bool { return strings.EqualFold(k, q) && o == id }, map[string]any{"keyword": q, "object_id": id, "object_type": kind})
		}
		return x.viewerResult()
	}),
	"recent_search_result_delete_event": authed(func(x *exec, u *store.User) any {
		id := x.deep("node_id", "object_id")
		x.changeRecent(u, func(_, o string) bool { return o == id }, nil)
		return x.acked()
	}),
	"clear_specific_search_history_entry": authed(func(x *exec, u *store.User) any {
		q := x.str("query", "search_query", "query_string", "keyword", "query_completion", "entry")
		if q == "" {
			return x.unresolved("query")
		}
		x.changeRecent(u, func(k, _ string) bool { return strings.EqualFold(k, q) }, nil)
		return x.viewerResult()
	}),
	"clear_search_history": authed(func(x *exec, u *store.User) any {
		x.setState(u.ID, "recent_searches", []any{})
		return x.viewerResult()
	}),
	"xoc_submit_answer_for_feedback_survey": authed(func(x *exec, u *store.User) any {
		x.put("survey_answer", u.ID, clip(x.str("survey_id"), 200), "RECEIVED", x.args)
		return Obj{"survey": Obj{"id": x.str("survey_id"), "survey_id": x.str("survey_id"), "question_id": x.str("question_id"), "response_id": x.str("response_id"), "is_completed": true, "current_question": nil}}
	}),

	// ----- settings -----
	"xoc_dismiss_store_prompt": authed(func(x *exec, u *store.User) any {
		if p := clip(x.str("prompt_type"), 100); p != "" {
			x.mark(u, "store_prompts", p, clip(x.str("dismiss_action"), 100)+" ")
		}
		return Obj{"client_mutation_id": x.mutationID(), "user": func() any { return x.userObj(*u) }}
	}),
	"xoc_viewer_update_pin_preference":               setPref("show_pin_verification", enabledArg("show_pin_verification", "pin_preference", "is_enabled", "enabled")),
	"xoc_viewer_update_pin_preference_reverify":      setPref("show_pin_verification", enabledArg("show_pin_verification", "pin_preference", "is_enabled", "enabled")),
	"xoc_viewer_update_immersive_preview_preference": setPref("immersive_preview", enabledArg("immersive_preview_preference")),
	"xoc_viewer_update_store_content_filter_preference": setPref("store_content_filter", func(x *exec) (any, bool) {
		v := x.str("store_content_filter_preference", "content_filter_preference", "preference")
		return clip(v, 100), v != ""
	}),
	"xoc_store_nux_app_matcher_save": authed(func(x *exec, u *store.User) any {
		x.setState(u.ID, "store_interests", x.strs("interests"))
		return x.viewerResult()
	}),
	"viewer_reset_topics": authed(func(x *exec, u *store.User) any {
		x.setState(u.ID, "store_interests", []any{})
		return x.viewerResult()
	}),
	"label_binary_classification_example":          acknowledged, // prefetch training
	"upsert_milestone_progress_milestone_progress": acknowledged,
	"facebook_login_link_start": authed(func(x *exec, u *store.User) any {
		return Obj{"viewer": func() any { return x.viewerObj() }, "did_send_notification": false}
	}),
	"xoc_validate_hyperscape_secret_and_add_user_to_release_channel": constant(Obj{"success": false}),
	// Meta employees' overrides.
	"xoc_internal_user_settings_update_cohort_definition_override": noService,
	"xoc_internal_user_settings_update_has_controllers_override":   noService,
	"xoc_internal_user_settings_update_store_cache_prod":           noService,

	// ----- referrals: rewards are store credit, which does not exist here -----
	"oc_app_referral_create": noPayments,
	"oc_app_referral_accept_twilight": constant(Obj{"succeeded": false, "fail_reason": "NOT_ELIGIBLE", "message_title": "Referrals aren't available",
		"message_description": "This server doesn't offer referral rewards."}),
	"xoc_create_horizon_world_referral_record": noService,

	// ----- people and parties -----
	"oc_user_by_scoped_id": authed(func(x *exec, u *store.User) any {
		if t := x.target("possibly_scoped_id"); t != nil {
			return x.userObj(*t)
		}
		return nil
	}),
	"xoc_oc_users_by_scoped_ids": authed(func(x *exec, u *store.User) any { return x.scopedUsers("possibly_scoped_ids") }),
	"friend_request_send": authed(func(x *exec, u *store.User) any {
		if t := x.target("requestee_id"); t != nil {
			x.requestFollow(u, *t)
		}
		return x.viewerResult()
	}),
	"party_create": authed(func(x *exec, u *store.User) any {
		p, err := x.s.Store.CurrentParty(x.ctx, u.ID)
		if !x.ok(err) {
			if x.err != nil {
				return nil
			}
			if p, err = x.s.NewParty(x.ctx, u.ID); !x.ok(err) {
				return nil
			}
		}
		return x.partyReply(p)
	}),
	"party_invite": authed(func(x *exec, u *store.User) any {
		p, ok := x.party()
		if !ok || !x.inParty(p, u.ID) {
			return nil
		}
		for _, t := range x.invitees(u, "invited_user_id") {
			x.fail(x.s.Store.InviteToParty(x.ctx, p.ID, t.ID, u.ID))
		}
		return x.partyReply(p)
	}),
	"party_set_type": authed(func(x *exec, u *store.User) any {
		p, ok := x.party()
		if !ok || p.Leader != u.ID {
			return nil
		}
		policy := map[string]string{"OPEN": "DIRECT_JOIN", "DIRECT_JOIN": "DIRECT_JOIN", "PUBLIC": "DIRECT_JOIN", "CLOSED": "INVITE_ONLY", "INVITE_ONLY": "INVITE_ONLY", "PRIVATE": "INVITE_ONLY"}[strings.ToUpper(x.str("party_type"))]
		if policy == "" {
			return x.unresolved("party_type")
		}
		x.fail(x.s.Store.SetPartyJoinPolicy(x.ctx, p.ID, policy))
		p.JoinPolicy = policy
		return x.partyReply(p)
	}),

	// ----- notifications -----
	"set_seen_state_notification": authed(func(x *exec, u *store.User) any {
		r, err := x.s.Store.RecordByID(x.ctx, "notification", x.str("notification_id"))
		if !x.ok(err) || r.UserID != u.ID {
			return nil
		}
		n := x.notificationObj(r)
		if x.str("new_seen_state") == "SEEN_AND_READ" && r.Status == "PENDING" {
			r.Status = "READ"
			_, err = x.s.Store.PutRecord(x.ctx, r, 0)
			x.fail(err)
		}
		n["seen_state"] = clip(x.str("new_seen_state"), 50)
		return Obj{"notification": n, "client_mutation_id": x.mutationID(), "viewer": func() any { return x.viewerObj() }}
	}),
	"notifications_mark_all_jewel_notifs_read_for_app": authed(func(x *exec, u *store.User) any {
		rs, err := x.s.Store.Records(x.ctx, "notification", u.ID, "", maxPage)
		x.fail(err)
		for _, r := range rs {
			if r.Status == "PENDING" {
				r.Status = "READ"
				_, err = x.s.Store.PutRecord(x.ctx, r, 0)
				x.fail(err)
			}
		}
		return x.viewerResult()
	}),

	// ----- events, posts and worlds live on Meta's servers -----
	"fetch__XOCEventBase":                        noService,
	"vr_event_rsvp":                              noService,
	"oc_react_horizon_vr_post":                   noService,
	"xoc_react_to_reactable":                     noService,
	"xoc_vr_post_react":                          noService,
	"xoc_vr_post_delete":                         acknowledged,
	"xoc_delete_post":                            acknowledged,
	"xoc_horizon_hsr_world_reaction_mutation":    noService,
	"xfb_change_hzw_playstyle_selection":         constant(Obj{"success": false}),
	"horizon_quest_nux_data_preset":              constant(Obj{"success": false, "error": nil}),
	"xoc_ranked_store_pdp_vr_post_pattern_query": constant(conn(nil)),
	"xoc_store_pdp_user_posts_query":             constant(conn(nil)),
	"xoc_oc_horizon_world_set_user_saved_modern": authed(func(x *exec, u *store.User) any {
		id := clip(x.str("world_id", "horizon_world_id", "world"), 100)
		if id == "" {
			return x.unresolved("world id")
		}
		on := x.boolean(true, "saved", "is_saved", "user_saved")
		if on {
			x.mark(u, "saved_worlds", id, true)
		} else {
			x.mark(u, "saved_worlds", id, nil)
		}
		return Obj{"world": Obj{"__typename": "XFBHorizonHomeWorld", "id": id, "saved": on}}
	}),
}

// productObj is an add-on of an app. Add-ons are granted by the administrator.
func (x *exec) productObj(p store.Product) Obj {
	pic := image(p.IconURL)
	return Obj{"__typename": "IAPItem", "id": "iap:" + p.AppID + ":" + p.SKU, "sku": p.SKU, "display_name": p.Name, "display_short_description": p.Description, "display_long_description": p.Description,
		"iap_type": p.Type, "display_item_type": "IAP", "icon_image": pic, "cover_square_image": pic, "cover_landscape_image": pic, "hero_image": pic, "is_free": false,
		"current_offer": nil, "content_rating": nil, "available_gift_coupons": conn(nil), "can_viewer_purchase": false,
		"parent_application": func() any { return x.appByID(p.AppID) }, "is_viewer_entitled": func() any {
			if x.viewer == nil {
				return false
			}
			ps, err := x.s.Store.Purchases(x.ctx, p.AppID, x.viewer.ID)
			x.fail(err)
			for _, b := range ps {
				if b.SKU == p.SKU {
					return true
				}
			}
			return false
		}}
}
