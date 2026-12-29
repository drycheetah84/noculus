package graphapi

import "strings"

// absentFields are fields the React Native apps ask for that have no data on
// this server, by design: payments, bundles, subscriptions, ads and pictures
// that only Meta makes. They are answered with null or an empty list, which
// the apps treat as "nothing to show". TestRelayDocuments fails on any other
// field without an answer, so that gaps are decisions and not oversights.
var absentFields = func() map[string]bool {
	out := map[string]bool{}
	for typ, fields := range map[string]string{
		"Application": `ai_review_summary app_flag_report_subreasons app_referral_info app_subscription_referral_info available_gift_coupons builder_profile
			bundles_filtered_by_types creator_affiliate_reward_info cubemap_asset cubemap_image_source cubemaps extra_buy_box_section fallback_ranking_trace
			free_to_play_banner_card_content horizon_plus_badge iaps_and_bundles_connection included_bundles_connection mid_scroll_banner mr_disclaimer
			pdp_subscription_details pdp_subsections platform_subscription_benefit_info post_purchase_dialog_info pre_order_bundles q4b_managed_app_type
			quest_plus_pdp_cta_info quest_plus_upgrade_to_paid_info reviewable_features sharable_store_url social_context subscription_items subscription_type
			unredeemed_hmd_linked_coupon duc_can_access_features viewer_subscription_details age_rating content_rating user_data_disclosure_english user_data_disclosure_translated`,
		"User": `app_referral_program avatar_entitlements_v2 avatar_marketplace_listings_for_category_path eligible_incentives eligible_purchase_rewards
			frlm_age hmd_linked_coupons immersive_preview_settings_modal_info`,
		"XOCOCCredit":              `expiration_warning_status expiring_subcredits pending promotions transactions`,
		"XOCExploreSakuraSections": `all_highlighted_metadata metadata primary_footer_actions`,
	} {
		for _, f := range strings.Fields(fields) {
			out[typ+"."+f] = true
		}
	}
	return out
}()
