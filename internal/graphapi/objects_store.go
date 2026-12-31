package graphapi

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/quest-private/meta-backend/internal/store"
)

// The Store app. The shop window is the server's own app catalogue: apps
// whose metadata says "free": true can be taken by anybody, all others are
// handed out by the administrator. Nothing is ever sold.

// catalog is ListApps, read once per request.
func (x *exec) catalog() []store.App {
	if x.listed == nil {
		as, err := x.s.Store.ListApps(x.ctx, true)
		x.fail(err)
		x.listed = append([]store.App{}, as...)
		sort.SliceStable(x.listed, func(i, j int) bool {
			return strings.ToLower(x.listed[i].DisplayName) < strings.ToLower(x.listed[j].DisplayName)
		})
	}
	return x.listed
}

func isFree(a store.App) bool { return meta(a)["free"] == true }

func zeroPrice() Obj {
	return Obj{"currency": "USD", "offset_amount": "0", "formatted": "Free", "formatted_for_lwi": "0.00",
		"amount": "0.00", "amount_in_hundredths": 0, "amount_with_offset": "0", "formatted_amount": "$0.00"}
}

const offerPrefix = "offer:"

func offerObj(a store.App) any {
	if !isFree(a) {
		return nil
	}
	return Obj{"__typename": "AppStoreOffer", "id": offerPrefix + a.ID, "is_free": true, "offer_type": "FULL_PRICE", "price": zeroPrice(), "strikethrough_price": nil,
		"price_without_proration": zeroPrice(), "unified_pricing": Obj{"price": Obj{"fiat_price": zeroPrice(), "mc_price": nil}, "strikethrough_price": nil},
		"buy_button_captions": []Obj{}, "promo_benefit": nil, "show_timer": false, "end_time": nil}
}

// clipWords shortens a text at a word boundary.
func clipWords(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = clip(s, n)
	if i := strings.LastIndexAny(s, " \n"); i > n/2 {
		s = s[:i]
	}
	return s + "…"
}

func metaStrings(m map[string]any, k string) []string {
	if l := objStrings2(m, k); l != nil {
		return l
	}
	return []string{}
}

// storeFields adds what the Store shows about an app. Optional facts come
// from apps.metadata: free, short_description, website_url, support_url,
// privacy_policy_url, terms_url, screenshots, trailer_url, trailer_thumbnail,
// languages, headsets, early_access, coming_soon.
func (x *exec) storeFields(a store.App, m map[string]any, o Obj) {
	short := stateString(m, "short_description", clipWords(strings.SplitN(a.Description, "\n", 2)[0], 160))
	langs := []Obj{}
	for _, l := range metaStrings(m, "languages") {
		langs = append(langs, Obj{"name": l})
	}
	shots := []Obj{}
	for _, u := range metaStrings(m, "screenshots") {
		shots = append(shots, image(u).(Obj))
	}
	headsets := metaStrings(m, "headsets")
	if len(headsets) == 0 {
		headsets = []string{"HOLLYWOOD", "SEACLIFF", "EUREKA", "PANTHER"}
	}
	var trailer any
	if u := stateString(m, "trailer_url", ""); u != "" {
		trailer = Obj{"id": a.ID + ":trailer", "uri": u, "name": a.DisplayName, "duration": 0, "thumbnail": image(stateString(m, "trailer_thumbnail", a.HeroURL))}
	}
	soon := m["coming_soon"] == true
	for k, v := range map[string]any{
		"display_item_type": "APP", "display_unit_title": a.DisplayName, "app_display_name": a.DisplayName,
		"display_long_description": a.Description, "display_machine_translated_long_description": nil, "long_description_requires_machine_translation": false,
		"long_description_uses_markdown": false, "display_short_description": short, "display_pricing_type": "REGULAR",
		"developer_name": a.DeveloperName, "publisher_name": a.DeveloperName, "genre_names": []string{a.Category},
		"website_url": m["website_url"], "developer_privacy_policy_url": m["privacy_policy_url"], "developer_terms_of_service_url": m["terms_url"],
		"comfort_rating_name": "Not rated", "internet_connection_name": "Not specified", "user_interaction_mode_names": []string{"Single User"},
		"supported_hmd_platforms": headsets, "supported_platforms_i18n": []string{"Meta Quest"}, "supported_tracking_modes": []any{}, "supported_in_app_languages": langs,
		"screenshots": shots, "video_trailer": trailer, "is_early_access": m["early_access"] == true, "is_coming_soon": soon,
		"is_preorder": false, "viewer_has_preorder": false, "is_giftable": false, "is_offer_region_restricted": false, "is_get_button_disabled": false,
		"has_in_app_ads": false, "wishlist_total_count_i18n": nil, "is_meta_cloud": false, "is_vrc_compliant": true, "is_q4b_managed_app": false, "is_viewer_duc_admin": false, "is_salsa_appropriate": true,
		"is_ccve_pdp_warning_enforced": false, "is_cg_pdp_warning_enforced": false, "is_dmca_pdp_warning_enforced": false, "is_360_sensor_setup_required": false,
		"is_eligible_for_app_referral": false, "is_eligible_for_app_subscription_referral": false, "can_submit_pdp_feedback": false,
		"release_date": unix(a.CreatedAt), "release_info": Obj{"date": unix(a.CreatedAt), "display_date": a.CreatedAt.UTC().Format("January 2, 2006")},
		"current_offer": offerObj(a), "baseline_offer": offerObj(a), "current_gift_offer": nil, "current_trial_offer": nil,
		"developer_posts": conn(nil), "accolade_badges": []Obj{}, "store_qe_experiments": []any{}, "destination_content_type": "APP",
		"purchase_alerts": []Obj{}, "eligible_incentives_info": []Obj{}, "device_bundle_benefits": []Obj{},
		"wishlisted_by_followee_count": 0, "wishlisted_by_followee_details": conn(nil), // wish lists are private here
	} {
		o[k] = v
	}
	o["assets"] = Obj{"__typename": "XFBMVMDisplayUnitAssets", "accent_colors": []any{}, "cover_landscape_image": o["cover_landscape_image"], "cover_portrait_image": o["cover_square_image"],
		"cover_square_image": o["cover_square_image"], "icon_image": o["icon_image"], "hero_image": o["hero_image"]}
	can := func() any { return isFree(a) && !soon && x.viewer != nil && !x.entitled(a.ID) }
	o["can_viewer_purchase"] = can
	o["price_or_status_display"] = func() any {
		t := "Ask your admin"
		switch {
		case x.entitled(a.ID):
			t = "Owned"
		case soon:
			t = "Coming soon"
		case isFree(a):
			t = "Get"
		}
		return Obj{"text": t, "strikethrough_price": nil, "icon": nil, "additional_text": nil, "promo_text": nil, "timer_text": nil, "display_color": nil}
	}
	o["app"] = func() any { return o }
	o["viewer_wishlist_entry"] = func() any {
		if x.viewer == nil || stateObj(x.stateOf(x.viewer.ID), "wishlist")[a.ID] == nil {
			return nil
		}
		return x.wishEntry(*x.viewer, a.ID, o)
	}
	o["outgoing_gift_requests_status"] = func() any {
		if x.viewer == nil {
			return nil
		}
		rs, err := x.s.Store.Records(x.ctx, "app_request", x.viewer.ID, a.ID, 1)
		if !x.ok(err) || len(rs) == 0 {
			return nil
		}
		return rs[0].Status
	}
	similar := func() any {
		nodes := []Obj{}
		for _, b := range x.catalog() {
			if b.ID != a.ID && b.Category == a.Category && len(nodes) < 12 {
				nodes = append(nodes, x.appObj(b))
			}
		}
		return nodes
	}
	o["related_items_with_ranking_trace"], o["post_checkout_similar_apps"] = similar, similar
	x.reviewFields(a, o)
}

// ---------- wish list ----------

func (x *exec) wishEntry(u store.User, app string, item any) Obj {
	return Obj{"id": "wish:" + app, "wishlist": func() any { return x.wishlist(u) }, "wishlist_item": item}
}

func (x *exec) wishlist(u store.User) Obj {
	type wish struct {
		app string
		at  float64
	}
	ws := []wish{}
	for id, at := range stateObj(x.stateOf(u.ID), "wishlist") {
		t, _ := at.(float64)
		ws = append(ws, wish{id, t})
	}
	sort.Slice(ws, func(i, j int) bool {
		return ws[i].at > ws[j].at || ws[i].at == ws[j].at && ws[i].app < ws[j].app
	})
	list := func(entry bool) func() any {
		return func() any {
			nodes := []Obj{}
			for _, w := range ws {
				a, ok := x.appByID(w.app).(Obj)
				if !ok {
					continue
				}
				if entry {
					a = x.wishEntry(u, w.app, a)
				}
				nodes = append(nodes, a)
			}
			return x.page(nodes)
		}
	}
	return Obj{"id": "wishlist:" + u.OculusID, "entries": list(true), "items": list(false)}
}

// ---------- reviews ----------

// A review is a record of kind "app_review"; its id is derived from app and
// author so that everybody has at most one per app.
func reviewID(app, user string) string { return "review:" + app + ":" + user }

const maxReviews = 5000

func (x *exec) reviews(app string) []store.Record {
	if l, ok := x.reviewed[app]; ok {
		return l
	}
	rs, err := x.s.Store.Records(x.ctx, "app_review", "", app, maxReviews)
	x.fail(err)
	if x.reviewed == nil {
		x.reviewed = map[string][]store.Record{}
	}
	x.reviewed[app] = rs
	return rs
}

func score(r store.Record) int {
	n, _ := strconv.Atoi(scalar(r.Data["score"]))
	return n
}

func (x *exec) reviewObj(r store.Record) Obj {
	o := Obj{"__typename": "QualityRating", "id": r.ID, "score": score(r), "date": unix(r.UpdatedAt), "review_title": scalar(r.Data["title"]), "review_description": scalar(r.Data["description"]),
		"is_review": scalar(r.Data["title"]) != "" || scalar(r.Data["description"]) != "", "is_early_access_review": false, "developer_response": nil,
		"translated_developer_response_body": nil, "translated_review_description": nil, "translated_review_title": nil}
	if t := scalar(r.Data["reply"]); t != "" {
		at, _ := strconv.ParseInt(scalar(r.Data["replied_at"]), 10, 64)
		o["developer_response"] = Obj{"id": r.ID + ":reply", "body": t, "date": at}
	}
	o["author"] = func() any { return x.userByUUID(r.UserID) }
	marks := func(status, user string) int {
		rs, err := x.s.Store.Records(x.ctx, "review_mark", user, r.ID, maxReviews)
		x.fail(err)
		n := 0
		for _, m := range rs {
			if m.Status == status {
				n++
			}
		}
		return n
	}
	o["review_helpful_count"] = func() any { return marks("HELPFUL", "") }
	o["review_rank_by_viewer"] = func() any {
		if x.viewer == nil {
			return nil
		}
		m, err := x.s.Store.RecordByID(x.ctx, "review_mark", r.ID+":"+x.viewer.OculusID)
		if !x.ok(err) || m.Status == "" {
			return nil
		}
		return m.Status
	}
	o["reported_by_viewer"] = func() any {
		if x.viewer == nil {
			return false
		}
		rs, err := x.s.Store.Records(x.ctx, "abuse_report", x.viewer.ID, r.ID, 1)
		return x.ok(err) && len(rs) > 0
	}
	return o
}

func (x *exec) reviewFields(a store.App, o Obj) {
	stats := func() (n int, sum int, by [6]int, texts int) {
		for _, r := range x.reviews(a.ID) {
			s := score(r)
			if s < 1 || s > 5 {
				continue
			}
			n, sum = n+1, sum+s
			by[s]++
			if scalar(r.Data["description"]) != "" || scalar(r.Data["title"]) != "" {
				texts++
			}
		}
		return
	}
	avg := func() float64 {
		n, sum, _, _ := stats()
		if n == 0 {
			return 0
		}
		return float64(sum) / float64(n)
	}
	o["quality_rating_score"] = func() any { return avg() }
	o["quality_rating_aggregate"] = o["quality_rating_score"]
	o["quality_rating_count"] = func() any { n, _, _, _ := stats(); return n }
	o["quality_review_count"] = func() any { _, _, _, n := stats(); return n }
	o["quality_rating_i18n_score_string"] = func() any { return fmt.Sprintf("%.1f", avg()) }
	o["quality_rating_i18n_count_string"] = func() any { n, _, _, _ := stats(); return strconv.Itoa(n) }
	hist := func() any {
		_, _, by, _ := stats()
		out := []Obj{}
		for s := 5; s >= 1; s-- {
			out = append(out, Obj{"star_rating": s, "count": by[s]})
		}
		return out
	}
	o["quality_rating_histogram_aggregate"], o["quality_rating_histogram_aggregate_all"] = hist, hist
	o["can_viewer_review"] = func() any { return x.entitled(a.ID) }
	o["can_viewer_be_shown_rate_and_review_dialog"] = func() any {
		if !x.entitled(a.ID) || stateObj(x.stateOf(x.viewer.ID), "review_prompt")[a.ID] != nil {
			return false
		}
		_, err := x.s.Store.RecordByID(x.ctx, "app_review", reviewID(a.ID, x.viewer.OculusID))
		return !x.ok(err)
	}
	o["quality_ratings_by_viewer"] = func() any {
		if x.viewer != nil {
			if r, err := x.s.Store.RecordByID(x.ctx, "app_review", reviewID(a.ID, x.viewer.OculusID)); x.ok(err) {
				return []Obj{x.reviewObj(r)}
			}
		}
		return []Obj{}
	}
	o["user_reviews2"] = func() any {
		stars := x.strs("rating_scores")
		rs := []store.Record{}
		for _, r := range x.reviews(a.ID) {
			if len(stars) == 0 || contains(stars, strconv.Itoa(score(r))) {
				rs = append(rs, r)
			}
		}
		switch order := strings.Join(x.strs("orderby"), ","); {
		case strings.Contains(order, "rating_high"):
			sort.SliceStable(rs, func(i, j int) bool { return score(rs[i]) > score(rs[j]) })
		case strings.Contains(order, "rating_low"):
			sort.SliceStable(rs, func(i, j int) bool { return score(rs[i]) < score(rs[j]) })
		}
		nodes := make([]Obj, len(rs))
		for i, r := range rs {
			nodes[i] = x.reviewObj(r)
		}
		c := x.page(nodes)
		c["orderings"] = []Obj{{"key": "newest", "label": "Newest"}, {"key": "rating_high", "label": "Highest rated"}, {"key": "rating_low", "label": "Lowest rated"}}
		return c
	}
}

// ---------- shop window ----------

const (
	storeViewID   = "store"
	sectionPrefix = "section:"
	categorySect  = sectionPrefix + "category:"
)

func (x *exec) categories() []string {
	out := []string{}
	for _, a := range x.catalog() {
		if a.Category != "" && !contains(out, a.Category) {
			out = append(out, a.Category)
		}
	}
	sort.Strings(out)
	return out
}

func categoryName(c string) string {
	if c == "" {
		return "Apps"
	}
	c = strings.ToLower(strings.ReplaceAll(c, "_", " "))
	return strings.ToUpper(c[:1]) + c[1:]
}

// has reports whether a value occurs anywhere in the arguments. Filter and
// sort values are made up by this server and come back in various wrappers.
func (x *exec) has(want string) bool {
	var in func(v any) bool
	in = func(v any) bool {
		switch t := v.(type) {
		case map[string]any:
			for _, e := range t {
				if in(e) {
					return true
				}
			}
		case []any:
			for _, e := range t {
				if in(e) {
					return true
				}
			}
		case string:
			return t == want
		}
		return false
	}
	return in(x.args)
}

const (
	sortNew    = "release_date"
	sortRating = "user_rating"
	sortName   = "app_name"
	freeOnly   = "price:free"
)

// sectionApps lists the apps of a shelf with the viewer's filters applied.
func (x *exec) sectionApps(id string) []store.App {
	out := []store.App{}
	cat, inCat := strings.CutPrefix(id, categorySect)
	picked := []string{}
	for _, c := range x.categories() {
		if x.has("category:" + c) {
			picked = append(picked, c)
		}
	}
	free := x.has(freeOnly)
	for _, a := range x.catalog() {
		switch {
		case inCat && a.Category != cat,
			id == sectionPrefix+"free" && !isFree(a),
			len(picked) > 0 && !contains(picked, a.Category),
			free && !isFree(a):
			continue
		}
		out = append(out, a)
	}
	switch {
	case x.has(sortRating):
		avg := func(a store.App) float64 {
			o := Obj{}
			x.reviewFields(a, o)
			return o["quality_rating_score"].(func() any)().(float64)
		}
		val := map[string]float64{}
		for _, a := range out {
			val[a.ID] = avg(a)
		}
		sort.SliceStable(out, func(i, j int) bool { return val[out[i].ID] > val[out[j].ID] })
	case x.has(sortNew), id == sectionPrefix+"new" && !x.has(sortName):
		sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	}
	return out
}

func (x *exec) sectionObj(id string) any {
	name, ok := map[string]string{"new": "New on this server", "free": "Free to get", "all": "All apps"}[strings.TrimPrefix(id, sectionPrefix)]
	if c, cat := strings.CutPrefix(id, categorySect); cat {
		name, ok = categoryName(c), contains(x.categories(), c)
	}
	if !ok {
		return nil
	}
	units := func() any {
		as := x.sectionApps(id)
		nodes := make([]Obj, len(as))
		for i, a := range as {
			nodes[i] = Obj{"#": a}
		}
		c := x.page(nodes) // build only the apps of this page
		c["__typename"] = "AppStoreCuratedSectionUnitsConnection"
		for i, n := range c["nodes"].([]Obj) {
			o := x.appObj(n["#"].(store.App))
			c["nodes"].([]Obj)[i] = o
			e := c["edges"].([]Obj)[i]
			e["__typename"] = "AppStoreCuratedSectionUnitsEdge"
			e["node"], e["edges_node"], e["ranking_trace"] = o, o, ""
		}
		return c
	}
	options := []Obj{}
	for _, c := range x.categories() {
		options = append(options, Obj{"name": "category:" + c, "display_name": categoryName(c), "icon": nil})
	}
	filters := []Obj{{"name": "category", "display_name": "Category", "selection_type": "MULTIPLE", "options": options},
		{"name": "price", "display_name": "Price", "selection_type": "SINGLE", "options": []Obj{{"name": freeOnly, "display_name": "Free", "icon": nil}}}}
	sorts := []Obj{{"sort_order": sortName, "display_name": "Name", "is_default": id != sectionPrefix+"new"}, {"sort_order": sortNew, "display_name": "Newest", "is_default": id == sectionPrefix+"new"},
		{"sort_order": sortRating, "display_name": "Top rated", "is_default": false}}
	o := Obj{"__typename": "AppStoreCuratedSection", "id": id, "section_name": name, "display_description": "", "content_type": "APPS", "presentation_type": "STANDARD",
		"is_ordered_list": false, "is_unordered_list": true, "shelf_header_mode": "DEFAULT", "units": units, "units_check": units, "all_items": units, "section_banner": nil,
		"filters_extended": filters, "sort_options": sorts, "meta_credit_terms_info": nil, "badge_type": nil, "end_time": nil, "show_timer": false,
		"contextual_genres": conn(nil), "unified_taxonomy_dimensions": conn(nil)}
	o["rendering_strategy"] = Obj{"__typename": "XOCStoreSectionRenderingStrategyDefault", "section": o}
	return o
}

func (x *exec) storeViewObj() Obj {
	o := Obj{"__typename": "StoreView", "id": storeViewID, "translated_display_name": "Store", "untranslated_display_name": "Store", "page_view_presentation_type": "STANDARD",
		"shelf_header_setting": nil, "should_show_filtering_section": true, "applied_default_filter": nil}
	o["rendering_strategy"] = Obj{"__typename": "OCStoreViewRenderingStrategyDefault", "store_view": o}
	all := func() any { return x.sectionObj(sectionPrefix + "all") }
	o["browse_all_section"], o["filtering_section"] = all, all
	o["subsections"] = func() any {
		ids := []string{"new", "free"}
		for _, c := range x.categories() {
			ids = append(ids, "category:"+c)
		}
		nodes := []Obj{}
		for _, id := range append(ids, "all") {
			if len(x.sectionApps(sectionPrefix+id)) > 0 {
				nodes = append(nodes, x.sectionObj(sectionPrefix+id).(Obj))
			}
		}
		return x.page(nodes)
	}
	return o
}

func (x *exec) storeObj() Obj {
	return Obj{"__typename": "AppStore", "id": "app_store", "name": "Store", "store_views": func() any { return []Obj{x.storeViewObj()} }, "top_level_navigation_section": nil}
}

// ---------- search ----------

// deep returns the first scalar called one of keys at any depth of the
// arguments; the search documents wrap theirs in args, event or query_data.
func (x *exec) deep(keys ...string) string {
	var find func(v any) string
	find = func(v any) string {
		switch t := v.(type) {
		case map[string]any:
			for _, k := range keys {
				if s := scalar(t[k]); s != "" {
					return s
				}
			}
			for _, e := range t {
				if s := find(e); s != "" {
					return s
				}
			}
		case []any:
			for _, e := range t {
				if s := find(e); s != "" {
					return s
				}
			}
		}
		return ""
	}
	return find(x.args)
}

func (x *exec) searchText() string {
	return strings.ToLower(strings.TrimSpace(x.deep("query_string", "query", "search_query", "keyword")))
}

func (x *exec) searchApps(q string) []store.App {
	first, rest := []store.App{}, []store.App{}
	for _, a := range x.catalog() {
		n := strings.ToLower(a.DisplayName)
		switch {
		case strings.HasPrefix(n, q):
			first = append(first, a)
		case strings.Contains(n, q), strings.Contains(strings.ToLower(a.DeveloperName+" "+a.PackageName+" "+a.Category), q):
			rest = append(rest, a)
		}
	}
	return append(first, rest...)
}

// story wraps an object in the tile that search results are drawn from. The
// strategies name the parts of the tile; each refers back to the story.
func (x *exec) story(target Obj, title, sub string, pic any) Obj {
	id := "story:" + scalar(target["id"])
	o := Obj{"__typename": "ExploreStoryUnit", "id": id, "title": title, "subtitle": sub, "description": sub, "target_object": target, "target_object_id": target["id"], "thumbnail_image": pic, "icon_image": pic,
		"trace_id": id, "is_hidden": false, "is_premium": false, "should_show_deepview": false, "story_primeview_deepview_badge": nil, "secondary_actions_info": []Obj{},
		"story_renderers": []any{}, "media_styles": []any{}, "story_tags": []Obj{}, "source_name": nil}
	part := func(name string) Obj { return Obj{"__typename": "XOCExplore" + name + "RenderingStrategy", "story": o} }
	sec := Obj{"primary_media": part("ImagePrimaryMedia"), "root_footer": part("StandardRootFooter"), "primary_footer": part("DefaultPrimaryFooter"), "primary_footer_text": part("TextPrimaryFooterText"),
		"primary_footer_avatar": nil, "primary_footer_action": nil, "click_action": nil, "header": nil, "primary_badge": nil, "secondary_badge": nil, "tertiary_badge": nil, "quarternary_badge": nil,
		"secondary_footer": nil, "secondary_footer_action": nil, "secondary_footer_main_content": nil, "standalone_metadata": nil, "hover_effect": nil}
	if target["__typename"] == "Application" {
		sec["click_action"] = part("OpenMiniPDPClickAction")
		sec["primary_footer_action"] = part("PricePrimaryFooterAction")
	}
	o["sakura_sections"] = sec
	o["rendering_strategy"] = Obj{"__typename": "XOCExploreModularStoryRenderingStrategy", "story": o}
	return o
}

func shelf(id, title string, units []Obj) Obj {
	o := Obj{"__typename": "ExploreStoryUnit", "id": id, "title": title, "shelf_subtitle": nil, "trace_id": id, "should_show_deepview": false, "story_primeview_deepview_badge": nil,
		"thumbnail_image": nil, "secondary_actions_info": []Obj{}, "cta_info": nil, "target_object_id": id}
	o["target_object"] = Obj{"__typename": "StoryCollection", "id": id, "cta": nil, "paginated_in_shelf_results": units, "story_previews": units, "display_units": conn(nil)}
	st := Obj{"__typename": "XOCSearchFallbackShelfRenderingStrategy", "shelf": o}
	o["rendering_strategy"], o["shelf_rendering_strategy"] = st, st
	return o
}

const shelfPrefix = "shelf:"

// searchShelf builds one group of results. Its id carries the query so that
// the "see more" page can ask for it again.
func (x *exec) searchShelf(kind, q string) (Obj, bool) {
	units := []Obj{}
	title := "Apps"
	switch kind {
	case "apps":
		for _, a := range x.searchApps(q) {
			units = append(units, x.story(x.appObj(a), a.DisplayName, a.DeveloperName, image(a.IconURL)))
		}
	case "people":
		title = "People"
		if x.viewer == nil || q == "" {
			return nil, false
		}
		for _, u := range x.users(x.s.Store.SearchUsers(x.ctx, x.viewer.ID, q, 50)) {
			units = append(units, x.story(u, scalar(u["display_name"]), scalar(u["alias"]), u["profile_photo"]))
		}
	default:
		return nil, false
	}
	return shelf(shelfPrefix+kind+":"+q, title, units), len(units) > 0
}

func (x *exec) searchResults() Obj {
	q := x.searchText()
	nodes := []Obj{}
	for _, k := range []string{"apps", "people"} {
		if s, ok := x.searchShelf(k, q); ok {
			nodes = append(nodes, s)
		}
	}
	c := conn(nodes)
	c["session_id"], c["search_user_intent_type"], c["display_message"], c["display_secondary_message"] = randomHex(8), nil, nil, nil
	if len(nodes) == 0 && q != "" {
		c["display_message"], c["display_secondary_message"] = "No results", "Try a different search."
	}
	return c
}

func (x *exec) recentSearches() []Obj {
	out := []Obj{}
	if x.viewer == nil {
		return out
	}
	l, _ := x.stateOf(x.viewer.ID)["recent_searches"].([]any)
	for _, e := range l {
		m, _ := e.(map[string]any)
		out = append(out, Obj{"keyword": scalar(m["keyword"]), "object_id": scalar(m["object_id"]), "object_type": scalar(m["object_type"])})
	}
	return out
}

const maxRecent = 20

// changeRecent removes the entries that match and puts add in front.
func (x *exec) changeRecent(u *store.User, drop func(keyword, object string) bool, add map[string]any) {
	l, _ := x.stateOf(u.ID)["recent_searches"].([]any)
	out := []any{}
	if add != nil {
		out = append(out, add)
	}
	for _, e := range l {
		m, _ := e.(map[string]any)
		if !drop(scalar(m["keyword"]), scalar(m["object_id"])) && len(out) < maxRecent {
			out = append(out, m)
		}
	}
	x.setState(u.ID, "recent_searches", out)
}

func (x *exec) keywordsRoot() Obj {
	return Obj{"id": "recent_searches", "recent_search_queries": func() any { return x.recentSearches() }}
}

func (x *exec) completions() []Obj {
	q := x.searchText()
	out := []Obj{}
	for _, r := range x.recentSearches() {
		if k := scalar(r["keyword"]); q == "" || strings.HasPrefix(strings.ToLower(k), q) {
			out = append(out, Obj{"query_completion": k, "is_historical": true, "content_id": r["object_id"], "content_type": r["object_type"], "content_type_fbt": nil, "image_url": nil})
		}
	}
	if q != "" {
		for i, a := range x.searchApps(q) {
			if i == 8 {
				break
			}
			out = append(out, Obj{"query_completion": a.DisplayName, "is_historical": false, "content_id": a.ID, "content_type": "APPLICATION", "content_type_fbt": "App", "image_url": a.IconURL})
		}
	}
	return out
}

// storeViewer are the Viewer fields that only the React Native apps read.
func (x *exec) storeViewer(u *store.User, o Obj) {
	photos := func(t string) Obj {
		return Obj{"__typename": t, "id": u.OculusID, "is_salsa": false, "photos_hub": func() any { return x.photosHub(u) }}
	}
	o["account"], o["frlm_account"], o["actor"] = photos("FRLAccount"), photos("FRLAccount"), photos("FRLAccount")
	o["app_store"] = func() any { return x.storeObj() }
	o["search"] = Obj{"typeahead_completions": Obj{"completions": func() any { return x.completions() }}}
	o["oculus_universal_experience"] = Obj{"search_keywords_root": x.keywordsRoot(), "story_units_results": func() any { return x.searchResults() }}
	o["oculus_search_filters"] = Obj{"filters": []Obj{}}
	o["vr_search"] = Obj{"high_confidence_module": nil, "null_state": func() any {
		s, _ := x.sectionObj(sectionPrefix + "new").(Obj)
		return Obj{"shelves": conn([]Obj{s})}
	}}
	o["pipeline_utils"] = Obj{"id": "pipeline_utils", "user_cohort_settings": nil}
	id := "req" + randomHex(16)
	o["request_id"], o["trace_id"] = id, id
	o["empty_subscription_section_id"] = nil
	o["is_youth"], o["is_meta_pay_wallet_in_ac"], o["is_fb_linked"] = false, false, false
	o["meta_credit_balance"] = 0
	topics := conn(nil)
	topics["show_topics_roadblock"] = false
	o["explore_topics"] = topics
	o["contextual_search"] = func() any {
		c := x.contextualSearch(u)
		c["recent_viewed_items"] = func() any { return x.recentlyViewed(u) }
		return c
	}
	o["family_info"] = Obj{"access_restrictions": Obj{"visibility_settings_cap": "ALLOW_JOINABLE"}, "members": conn(nil)}
	cfg := Obj{}
	for k, v := range o["abuse_report_config"].(Obj) {
		cfg[k] = v
	}
	cfg["report_reasons"] = func() any { return reportReasons(x.str("entrypoint")) }
	cfg["report_target_info"] = func() any { return x.reportTarget(x.str("object_id")) }
	cfg["show_email_consent"] = false
	o["abuse_report_config"] = cfg
}

func (x *exec) recentlyViewed(u *store.User) []Obj {
	out := []Obj{}
	l, _ := x.stateOf(u.ID)["viewed_apps"].([]any)
	for _, id := range l {
		if a, err := x.s.Store.AppByID(x.ctx, scalar(id)); x.ok(err) && x.visible(a) {
			out = append(out, x.story(x.appObj(a), a.DisplayName, a.DeveloperName, image(a.IconURL)))
		}
	}
	return out
}

// storeUser are the purchase settings of the viewer's own User.
func (x *exec) storeUser(u store.User, st map[string]any, o Obj) {
	none := conn(nil)
	money := func(id string) Obj { return Obj{"id": id, "balance": zeroPrice()} }
	o["payment_account"] = Obj{"id": u.OculusID, "stored_credit": money("stored:" + u.OculusID), "gc_credit": money("gc:" + u.OculusID), "digital_orders": none,
		"credit":                            Obj{"display_name": "Credit", "balance": zeroPrice(), "about_info": []Obj{}, "tagline": nil, "expiration_warning": nil},
		"gc_credit_renewal_setting_enabled": false, "gc_credit_renewal_setting_message": nil, "gc_credit_renewal_setting_title": nil}
	o["all_payment_methods"], o["all_payment_methods_v2"], o["digital_subscriptions"] = none, none, none
	o["payment_restriction"] = Obj{"is_payment_restricted": true}
	o["purchase_requirements"] = []Obj{}
	o["is_fb_linked"], o["is_facebook_friend"], o["is_opted_into_marketing"] = false, false, false
	o["sg_gk_check"] = false
	o["show_pin_verification"] = st["show_pin_verification"] == true
	o["should_show_immersive_preview"] = st["immersive_preview"] != false
	o["store_content_filter_preference"] = st["store_content_filter"]
	o["store_nux_app_matcher_metadata"] = []Obj{}
	o["store_prompt_allowed"] = func() any { return stateObj(st, "store_prompts")[x.str("prompt_type")] == nil }
	o["account"] = Obj{"__typename": "FRLAccount", "id": u.OculusID, "horizon_profiles": []Obj{{"id": u.OculusID, "name": u.Username, "is_handle_editable": true}}}
	o["test_app_stores"], o["unseen_unredeemed_gifts"] = none, none
	o["wishlists"] = func() any { return conn([]Obj{x.wishlist(u)}) }
	o["notifications_feed_ranked_with_metadata_for_twilight"] = func() any {
		return Obj{"main_section_header": "Notifications", "other_section_header": nil, "ranked_notifications": func() any { return x.pendingNotifications(u)["nodes"] }}
	}
	o["notification_user_core_app_preference"] = nil
}
