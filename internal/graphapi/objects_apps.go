package graphapi

import (
	"encoding/json"
	"net/url"
	"strconv"

	"github.com/quest-private/meta-backend/internal/apksig"
	"github.com/quest-private/meta-backend/internal/store"
)

func (x *exec) appByID(id string) any {
	if id == "" {
		return nil
	}
	a, err := x.s.Store.AppByID(x.ctx, id)
	if !x.ok(err) || !x.visible(a) {
		return nil
	}
	return x.appObj(a)
}

// visible hides unpublished apps from everyone who was not granted them.
func (x *exec) visible(a store.App) bool { return a.Published || x.entitled(a.ID) }

// findApp resolves the app an operation refers to by id or package name.
func (x *exec) findApp() (store.App, bool) {
	if id := x.str("app_id", "appID", "appId", "application_id", "applicationId", "node_id", "id"); id != "" {
		if a, err := x.s.Store.AppByID(x.ctx, id); err == nil && x.visible(a) {
			return a, true
		}
	}
	if p := x.str("package_name", "packageName", "package"); p != "" {
		if a, err := x.s.Store.AppByPackage(x.ctx, p); err == nil && x.visible(a) {
			return a, true
		}
	}
	return store.App{}, false
}

func meta(a store.App) map[string]any {
	m := map[string]any{}
	_ = json.Unmarshal(a.Metadata, &m)
	return m
}

// latestBinary is the newest build for the viewer, who may be testing.
func (x *exec) latestBinary(a store.App) *store.Binary {
	if x.viewer != nil {
		var err error
		if a, err = x.s.Store.AppFor(x.ctx, a, x.viewer.ID); !x.ok(err) {
			return nil
		}
	}
	return x.liveBinary(a)
}

func (x *exec) liveBinary(a store.App) *store.Binary {
	if a.LatestBinaryID == "" {
		return nil
	}
	b, err := x.s.Store.BinaryByID(x.ctx, a.LatestBinaryID)
	if !x.ok(err) {
		return nil
	}
	return &b
}

// appObj is an Application / AppStoreItem. Enum values are those accepted by
// OCMS and SystemUX; optional ones can be overridden from apps.metadata.
func (x *exec) appObj(a store.App) Obj {
	m := meta(a)
	icon, hero := image(a.IconURL), image(a.HeroURL)
	if hero == nil {
		hero = icon
	}
	o := Obj{"__typename": "Application", "id": a.ID, "app_id": a.ID, "app_viewer_id": a.ID, "package_name": a.PackageName,
		"display_name": a.DisplayName, "name": a.DisplayName, "app_name": a.DisplayName, "canonical_name": a.PackageName,
		"category": stateString(m, "category", "APPS"), "category_name": a.Category, "genre_names_ranked": []string{a.Category},
		"app_2d_mode": m["app_2d_mode"], "auto_update_mode": stateString(m, "auto_update_mode", "ENABLED"),
		"comfort_rating":      stateString(m, "comfort_rating", "NOT_RATED"),
		"internet_connection": stateString(m, "internet_connection", "NOT_REQUIRED"),
		"platform":            stateString(m, "platform", "ANDROID"), "cloud_backup_enabled": true, "auto_downgrades_enabled": false,
		"is_concept": false, "is_test": false, "is_launch_restricted": false, "is_duc_non_compliant": false, "uninstall_restricted": false,
		"is_pwa": stateString(m, "app_2d_mode", "") == "PWA", "is_tv_app": stateString(m, "app_2d_mode", "") == "OCULUS_TV", "is_update_dialog_enabled": true,
		"hidden_surfaces": []any{}, "share_capabilities": []string{"LIVESTREAMING", "SCREENRECORDING", "VRCASTING"},
		"supported_player_modes": []string{"SITTING", "STANDING", "ROOM_SCALE"}, "user_interaction_modes": []string{"SINGLE_USER"},
		"min_required_version_code": 0, "min_recommended_version_code": 0, "max_group_launch_capacity": 8,
		"can_submit_in_app_feedback": false, "can_access_feature_keys": []any{},
		"icon_image": icon, "icon": icon, "icon_foreground_image": icon, "icon_background_image": nil, "cover_square_image": icon, "icon_image_for_deeplink_target": icon,
		"cover_landscape_image": hero, "medium_landscape_image": hero, "small_landscape_image": hero, "thumbnail": hero, "hero_image": hero, "landscape_image_for_deeplink_target": hero,
		"supported_input_devices_list": []Obj{{"tag": "OCULUS_TOUCH", "name": "Touch controllers"}, {"tag": "HAND_TRACKING", "name": "Hand tracking"}},
		"organization":                 Obj{"id": a.ID, "name": a.DeveloperName},
		"iarc_cert":                    nil, "is_demo_of": nil, "environment_source": nil, "latest_active_try_before_you_buy_offer": nil,
		"bundle_items": conn(nil), "platform_services": nil,
		"ordered_dimensions": []Obj{{"dimension_key": "APP_USE", "untranslated_display_name": a.Category}},
	}
	o["grouping"], o["application_grouping"] = func() any { return x.groupingObj(o) }, func() any { return x.groupingObj(o) }
	bin := func() any {
		if b := x.latestBinary(a); b != nil {
			return x.binaryFull(a, *b)
		}
		return nil
	}
	for _, k := range []string{"latest_supported_binary", "latest_available_binary", "latest_binary", "application_binary"} {
		o[k] = bin
	}
	o["supported_binaries"] = func() any {
		if b, ok := bin().(Obj); ok {
			return conn([]Obj{b})
		}
		return conn(nil)
	}
	o["iap_entitlements"] = func() any { return x.iapEntitlements(a.ID) }
	o["is_viewer_entitled"] = func() any { return x.entitled(a.ID) }
	o["entitlement"] = func() any {
		if x.viewer == nil {
			return nil
		}
		ents, err := x.s.Store.ListEntitlements(x.ctx, x.viewer.ID)
		x.fail(err)
		for _, e := range ents {
			if e.AppID == a.ID {
				return entitlementFields(e)
			}
		}
		return nil
	}
	o["viewer_release_channel"] = func() any { return x.channelObj(a, x.appChannel(a.ID)) }
	o["release_channels"] = func() any {
		l := []Obj{x.channelObj(a, store.Live)}
		if x.viewer != nil {
			cs, err := x.s.Store.UsableChannels(x.ctx, a.ID, x.viewer.ID)
			x.fail(err)
			for _, c := range cs {
				l = append(l, x.channelObj(a, c.Name))
			}
		}
		return conn(l)
	}
	if x.relay {
		x.storeFields(a, m, o)
	}
	return o
}

func (x *exec) entitled(appID string) bool {
	if x.viewer == nil {
		return false
	}
	ok, err := x.s.Store.UserHasEntitlement(x.ctx, x.viewer.ID, appID)
	x.fail(err)
	return ok
}

func (x *exec) appChannel(appID string) string {
	if x.viewer == nil {
		return store.Live
	}
	name, err := x.s.Store.ChannelOf(x.ctx, appID, x.viewer.ID)
	if !x.ok(err) {
		return store.Live
	}
	return name
}

func (x *exec) channelObj(a store.App, name string) Obj {
	return Obj{"id": a.ID + ":" + name, "channel_name": name, "is_live": name == store.Live, "is_public": true, "latest_supported_binary": func() any {
		on, err := x.s.Store.AppOnChannel(x.ctx, a, name)
		if !x.ok(err) {
			return nil
		}
		if b := x.liveBinary(on); b != nil {
			return x.binaryFull(a, *b)
		}
		return nil
	}}
}

func (x *exec) groupingObj(app Obj) Obj {
	id, _ := app["id"].(string)
	return Obj{"id": id, "display_name": app["display_name"], "cloud_file_is_enabled": false, "reviews": nil, "destinations": func() any { return x.subDestinations(id) },
		"full_applications": conn([]Obj{app}), "group_applications": conn([]Obj{app}), "restrictions": []any{}}
}

func (x *exec) subDestinations(app string) Obj {
	ds, err := x.s.Store.Destinations(x.ctx, app, "")
	x.fail(err)
	nodes := []Obj{}
	for _, d := range ds {
		if o, ok := x.destObj(app, d.APIName).(Obj); ok {
			if d.DisplayName != "" {
				o["destination_display_name"], o["destination_name"], o["name"] = d.DisplayName, d.DisplayName, d.DisplayName
			}
			nodes = append(nodes, o)
		}
	}
	return conn(nodes)
}

func (x *exec) iapEntitlements(app string) []Obj {
	out := []Obj{}
	if x.viewer == nil {
		return out
	}
	ps, err := x.s.Store.Purchases(x.ctx, app, x.viewer.ID)
	x.fail(err)
	names := map[string]string{}
	if len(ps) > 0 {
		defs, err := x.s.Store.Products(x.ctx, app, nil)
		x.fail(err)
		for _, d := range defs {
			names[d.SKU] = d.Name
		}
	}
	for _, p := range ps {
		o := purchaseObj(p)
		o["__typename"], o["display_name"], o["iap_type"] = "Entitlement", names[p.SKU], p.Type
		o["item"].(Obj)["display_name"] = names[p.SKU]
		out = append(out, o)
	}
	return out
}

// certHash is the hash of the certificate that signed a build. The headset's
// installer refuses a download whose certificate has another one, so an empty
// answer makes every installation fail.
func (s *Service) certHash(b store.Binary) string {
	if h, ok := s.certs.Load(b.SHA256); ok {
		return h.(string)
	}
	f, size, err := s.Blob.Open(b.BlobPath)
	if err != nil {
		s.Log.Error("build not readable", "binary", b.ID, "err", err)
		return ""
	}
	defer f.Close()
	h, err := apksig.Hash(f, size)
	if err != nil {
		s.Log.Warn("no certificate in this build, headsets can't install it", "binary", b.ID, "err", err)
	}
	s.certs.Store(b.SHA256, h)
	return h
}

func (x *exec) binaryFull(a store.App, b store.Binary) Obj {
	uri := x.s.publicBinaryURI(b.ID)
	m := meta(a)
	perms := m["permissions"]
	if perms == nil {
		perms = []any{}
	}
	o := Obj{"__typename": "AndroidBinary", "id": b.ID, "package_name": b.PackageName, "version": b.Version, "version_name": b.Version, "version_code": b.VersionCode,
		"size": b.Size, "download_size": strconv.FormatInt(b.Size, 10), "required_space": b.Size * 2, "sha256": b.SHA256, "checksum_hash": b.SHA256,
		"uri": uri, "download_uri": uri, "fallback_uris": []string{uri}, "file_name": b.PackageName + ".apk", "release_date": unix(b.CreatedAt), "created_date": unix(b.CreatedAt), "is_debuggable": false, "total_installed_space": b.Size * 2,
		"can_use_external_storage": true, "is_update_required": false, "target_android_sdk_version": 32, "head_tracking": "ALLOW_6DOF", "permissions": perms,
		"apk_cert_signature": func() any { return x.s.certHash(b) }, "encrypted_binary": nil, "compression_patch": nil, "obb_binary": nil, "environment_metadata": nil,
		"dependency_configs": conn(nil), "shader_blob_v0": conn(nil), "shader_blob_final": conn(nil),
		"entitlement_id": a.ID, "entitlement_is_cloud_backup_enabled": true, "entitlement_is_parental_controls_launch_restricted": false,
		"entitlement_is_update_required": false, "entitlement_launch_rule_failure": 0,
	}
	assets := func() []store.AppAsset {
		as, err := x.s.Store.AssetsByBinary(x.ctx, b.ID)
		x.fail(err)
		return as
	}
	o["asset_files"] = func() any {
		nodes := []Obj{}
		for _, f := range assets() {
			nodes = append(nodes, x.assetObj(f))
		}
		return x.page(nodes)
	}
	o["obb_binary"] = func() any {
		for _, f := range assets() {
			if f.Kind == "obb" {
				return x.assetObj(f)
			}
		}
		return nil
	}
	return o
}

func (x *exec) assetObj(f store.AppAsset) Obj {
	uri := x.s.PublicBaseURL + "/assets/download/" + url.PathEscape(f.SHA256)
	kind := "DEFAULT"
	if f.Kind == "obb" {
		kind = "OBB"
	}
	return Obj{"id": f.ID, "file_name": f.Filename, "size": f.Size, "sha256": f.SHA256, "checksum_hash": f.SHA256, "uri": uri, "fallback_uris": []string{uri},
		"asset_file_type": kind, "is_required": true, "is_deferred": false, "is_persistent": true, "metadata": "", "language": nil, "iap_item": nil, "encrypted_binary": nil, "compression_patch": nil}
}

func entitlementFields(e store.Entitlement) Obj {
	o := Obj{"__typename": "Entitlement", "id": e.AppID, "active_state": "PERMANENT", "expiration_time": 0, "grant_reason": "DEVELOPER", "grant_time": unix(e.GrantedAt), "last_used": 0, "is_hidden": false}
	if !e.Active {
		o["active_state"] = "REMOVED"
	}
	if e.LastUsedAt != nil {
		o["last_used"] = unix(*e.LastUsedAt)
	}
	return o
}

func (x *exec) entitlements() []Obj {
	u := x.user()
	if u == nil {
		return nil
	}
	ents, err := x.s.Store.ListEntitlements(x.ctx, u.ID)
	x.fail(err)
	hidden := stateObj(x.stateOf(u.ID), "hidden_apps")
	out := []Obj{}
	for _, e := range ents {
		n := entitlementFields(e)
		n["is_hidden"] = hidden[e.AppID] == true
		app := e.App
		n["item"] = func() any { return x.appObj(app) }
		out = append(out, n)
	}
	return out
}

func (x *exec) apps() []Obj {
	as, err := x.s.Store.ListApps(x.ctx, true)
	x.fail(err)
	out := []Obj{}
	for _, a := range as {
		out = append(out, x.appObj(a))
	}
	return out
}

func (x *exec) mutualApps(u store.User) Obj {
	if x.viewer == nil {
		return conn(nil)
	}
	mine, err := x.s.Store.ListEntitlements(x.ctx, x.viewer.ID)
	x.fail(err)
	theirs, err := x.s.Store.ListEntitlements(x.ctx, u.ID)
	x.fail(err)
	has := map[string]bool{}
	for _, e := range theirs {
		has[e.AppID] = true
	}
	nodes := []Obj{}
	for _, e := range mine {
		if has[e.AppID] {
			app := e.App
			n := entitlementFields(e)
			n["item"] = func() any { return x.appObj(app) }
			nodes = append(nodes, n)
		}
	}
	return conn(nodes)
}

func (x *exec) appGroupings(u store.User) Obj {
	hidden := stateObj(x.stateOf(u.ID), "restricted_groupings")
	nodes := []Obj{}
	ents, err := x.s.Store.ListEntitlements(x.ctx, u.ID)
	x.fail(err)
	for _, e := range ents {
		g := x.groupingObj(x.appObj(e.App))
		if hidden[e.AppID] == true {
			g["restrictions"] = []string{"HIDDEN"}
		}
		nodes = append(nodes, g)
	}
	c := x.page(nodes)
	for _, e := range c["edges"].([]Obj) { // this caller reads the grouping from the edge itself
		for k, v := range e["node"].(Obj) {
			e[k] = v
		}
	}
	return c
}

// updates compares installed versions with the catalog.
func (x *exec) updates(installed map[string]int64) []Obj {
	out := []Obj{}
	for id, have := range installed {
		a, err := x.s.Store.AppByID(x.ctx, id)
		if !x.ok(err) {
			continue
		}
		b := x.latestBinary(a)
		if b == nil || b.VersionCode <= have || !x.entitled(a.ID) {
			continue
		}
		out = append(out, Obj{"app_id": a.ID, "is_required": false, "application": x.appObj(a), "new_binary": x.binaryFull(a, *b), "patch": nil})
	}
	return out
}

func (x *exec) backupObj(b store.CloudBackup) Obj {
	m := map[string]any{}
	_ = json.Unmarshal(b.Metadata, &m)
	return Obj{"__typename": "UserCloudBackup", "id": b.ID, "backup_time": unix(b.UpdatedAt), "backup_type": stateString(m, "backup_type", "AUTOMATIC"), "device_serial": stateString(m, "device_serial", ""),
		"file_size": b.Size, "ordering_key": unix(b.UpdatedAt), "cdn_url": func() any { return x.signed("/backups/download/" + b.ID) },
		"application": func() any { return x.appByID(b.AppID) }}
}
