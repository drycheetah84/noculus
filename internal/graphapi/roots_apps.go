package graphapi

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/store"
)

// eachApp runs f with the arguments of every app in a query. The app manager
// (OCMS) sends {"params": {"app_params": [{"app_id": ...}, ...]}}, also for a
// single one; other callers name one app directly.
func (x *exec) eachApp(f func()) {
	list, ok := x.args["app_params"].([]any)
	if !ok {
		f()
		return
	}
	all := x.args
	defer func() { x.args = all }()
	for i, v := range list {
		one, _ := v.(map[string]any)
		if one == nil || i == 1000 {
			continue
		}
		x.args = one
		f()
	}
}

// requestedBinary returns the build an app_binary_info query asks for.
func (x *exec) requestedBinary() (store.App, *store.Binary) {
	if id := x.str("binary_id", "binaryID"); id != "" {
		b, err := x.s.Store.BinaryByID(x.ctx, id)
		if !x.ok(err) {
			return store.App{}, nil
		}
		a, err := x.s.Store.AppByID(x.ctx, b.AppID)
		if !x.ok(err) || !x.visible(a) {
			return store.App{}, nil
		}
		// Builds that were never on the viewer's channel are for testers only.
		if mine := x.latestBinary(a); mine == nil || b.ID != mine.ID && b.VersionCode > mine.VersionCode {
			return store.App{}, nil
		}
		return a, &b
	}
	a, ok := x.findApp()
	if !ok {
		return a, nil
	}
	b := x.latestBinary(a)
	want := x.integer(0, "versionCode", "version_code")
	if b != nil && want != 0 && b.VersionCode != int64(want) {
		// Only the current build is served; asking for assets of another
		// version must not return files that belong to this one.
		return a, nil
	}
	return a, b
}

func (x *exec) deviceBySerial(keys ...string) (store.Device, bool) {
	if len(keys) == 0 {
		keys = []string{"device_serial", "deviceSerial", "serial", "device_serial_number", "hmd_serial_number"}
	}
	serial := x.str(keys...)
	var d store.Device
	var err error
	switch {
	case x.device != "":
		d, err = x.s.Store.DeviceByID(x.ctx, x.device)
		if err == nil && serial != "" && d.Serial != serial {
			err = store.ErrNotFound
		}
	case serial != "":
		d, err = x.s.Store.DeviceBySerial(x.ctx, serial)
	default:
		return d, false
	}
	return d, x.ok(err)
}

// myDevice is deviceBySerial restricted to headsets the viewer is on.
func (x *exec) myDevice() (store.Device, bool) {
	d, ok := x.deviceBySerial()
	if !ok || x.viewer == nil {
		return d, false
	}
	if d.UserID == x.viewer.ID || (x.device != "" && x.device == d.ID) {
		return d, true
	}
	on, err := x.s.Store.UserOnDevice(x.ctx, d.ID, x.viewer.ID)
	return d, x.ok(err) && on
}

func (x *exec) library(u *store.User) map[string]any { return stateObj(x.stateOf(u.ID), "library") }

func installedVersions(lib map[string]any) map[string]int64 {
	out := map[string]int64{}
	for id, v := range lib {
		if m, ok := v.(map[string]any); ok && scalar(m["appStatus"]) != "NOT_INSTALLED" {
			n, _ := strconv.ParseInt(scalar(m["versionCode"]), 10, 64)
			out[id] = n
		}
	}
	return out
}

func (x *exec) manifestObj(u *store.User) Obj {
	id := "manifest:" + u.OculusID
	on := x.stateOf(u.ID)["media_auto_sync"] == true
	at, _ := strconv.ParseInt(scalar(x.stateOf(u.ID)["media_auto_sync_at"]), 10, 64)
	return Obj{"__typename": "DeviceManifest", "id": id, "device_id": x.device, "is_vr_media_auto_sync_enabled": on, "vr_media_auto_sync_enabled_time": at,
		"app_install_info": func() any {
			nodes := []Obj{}
			for app, v := range x.library(u) {
				m, _ := v.(map[string]any)
				raw, _ := json.Marshal(m)
				play, _ := strconv.ParseInt(scalar(m["playTime"]), 10, 64)
				info := Obj{"current_trial_play_time": 0, "is_trial_achievement_unlocked": m["isTrialAchievementUnlocked"] == true, "manifest": string(raw), "play_time": play}
				nodes = append(nodes, Obj{"id": app, "library_info": info, "application": func() any { return x.appByID(app) }})
			}
			return x.page(nodes)
		}}
}

var remoteStates = []string{"FAILED", "INSTALLED", "NOT_INSTALLED", "PENDING", "UNKNOWN"}

func (x *exec) remoteOps(d store.Device) Obj {
	rs, err := x.s.Store.Records(x.ctx, "remote_op", "", d.ID, maxPage)
	x.fail(err)
	nodes := []Obj{}
	for _, r := range rs {
		if r.UserID != x.viewer.ID && r.UserID != d.UserID {
			continue
		}
		app := scalar(r.Data["app_id"])
		nodes = append(nodes, Obj{"id": r.ID, "trace_id": r.ID, "operation_type": scalar(r.Data["operation_type"]), "status": r.Status, "update_time": unix(r.UpdatedAt),
			"application": func() any { return x.appByID(app) }})
	}
	return Obj{"operations": x.page(nodes)}
}

// setHidden toggles a per-user set of app ids.
func (x *exec) setApps(u *store.User, key string, on bool, keys ...string) []string {
	list := x.strs(keys...)
	set := stateObj(x.stateOf(u.ID), key)
	for _, id := range list {
		if on {
			set[id] = true
		} else {
			delete(set, id)
		}
	}
	if len(list) > 0 {
		x.setState(u.ID, key, set)
	}
	return list
}

func (x *exec) packages() []Obj {
	out := []Obj{}
	pk := x.strs("package_names", "packageNames", "package_name", "item_ids")
	if len(pk) > maxPage {
		pk = pk[:maxPage]
	}
	for _, p := range pk {
		a, err := x.s.Store.AppByPackage(x.ctx, p)
		if x.ok(err) && x.visible(a) {
			out = append(out, x.appObj(a))
		}
	}
	return out
}

// testUser returns a test account created by the viewer.
func (x *exec) testUser(u *store.User) *store.User {
	t := x.target("test_user_id")
	if t == nil || t.ID == u.ID {
		return nil
	}
	if stateString(x.stateOf(t.ID), "created_by", "") != u.ID {
		return nil
	}
	return t
}

// itemApps maps item ids (app ids or package names) to published apps.
func (x *exec) itemApps() []store.App {
	out := []store.App{}
	for _, id := range x.strs("item_ids", "app_ids") {
		a, err := x.s.Store.AppByID(x.ctx, id)
		if err != nil {
			a, err = x.s.Store.AppByPackage(x.ctx, id)
		}
		if x.ok(err) && a.Published {
			out = append(out, a)
		}
	}
	return out
}

var appRoots = map[string]rootFunc{
	"app_binary_info": authed(func(x *exec, u *store.User) any {
		info := []Obj{}
		x.eachApp(func() {
			if a, b := x.requestedBinary(); b != nil {
				info = append(info, Obj{"binary": x.binaryFull(a, *b)})
			}
		})
		return Obj{"info": info}
	}),
	"app_binary_updates": authed(func(x *exec, u *store.User) any {
		updates := []Obj{}
		x.eachApp(func() {
			a, ok := x.findApp()
			if !ok || !x.entitled(a.ID) {
				return
			}
			b := x.latestBinary(a)
			have := int64(x.integer(0, "installed_version_code"))
			want := int64(x.integer(0, "target_version_code"))
			if b == nil || b.VersionCode <= have || (want != 0 && want != b.VersionCode) {
				return
			}
			updates = append(updates, Obj{"app_id": a.ID, "is_required": false, "application": x.appObj(a), "new_binary": x.binaryFull(a, *b), "patch": nil})
		})
		return Obj{"updates": updates}
	}),
	"sync_device_manifest": authed(func(x *exec, u *store.User) any {
		in, _ := x.args["app_library"].([]any)
		lib := x.library(u)
		if x.boolean(false, "is_full_library_sync") {
			lib = map[string]any{}
		}
		for i, v := range in {
			m, _ := v.(map[string]any)
			if id := scalar(m["appID"]); id != "" && i < 5000 {
				lib[id] = m
			}
		}
		x.setState(u.ID, "library", lib)
		up := []Obj{}
		if x.boolean(false, "fetchUpdates") {
			up = x.updates(installedVersions(lib))
		}
		return Obj{"manifest": x.manifestObj(u), "sync_result": Obj{"app_binary_updates": up}}
	}),
	"fetch__DeviceManifest": authed(func(x *exec, u *store.User) any { return x.manifestObj(u) }),
	"device_manifest":       authed(func(x *exec, u *store.User) any { return x.manifestObj(u) }),
	"set_vr_media_auto_sync_status": authed(func(x *exec, u *store.User) any {
		if v, ok := x.args["enabled"].(bool); ok {
			x.setState(u.ID, "media_auto_sync", v)
		}
		x.setState(u.ID, "media_auto_sync_at", time.Now().Unix())
		return Obj{"device_manifest": x.manifestObj(u)}
	}),
	"entitlements": authed(func(x *exec, u *store.User) any {
		skip := x.strs("excludePackages")
		only := x.strs("entitlement_ids")
		on, off := []Obj{}, []Obj{}
		for _, e := range x.entitlements() {
			id, _ := e["id"].(string)
			if len(only) > 0 && !contains(only, id) {
				continue
			}
			if len(skip) > 0 {
				if a, ok := e["item"].(func() any)().(Obj); ok && contains(skip, scalar(a["package_name"])) {
					continue
				}
			}
			if e["active_state"] == "PERMANENT" {
				on = append(on, e)
			} else {
				off = append(off, e)
			}
		}
		// No PC software and no in-app purchases exist on this server.
		return Obj{"active_android_entitlements": x.page(on), "expired_android_entitlements": x.page(off), "expired_entitlements": x.page(off),
			"active_pc_entitlements": conn(nil), "active_durable_iap_entitlements": conn(nil), "durable_iap_entitlements": conn(nil)}
	}),
	"app_store_item": authed(func(x *exec, u *store.User) any {
		if a, ok := x.findApp(); ok {
			return x.appObj(a)
		}
		return nil
	}),
	"xoc_apps_for_package_names": authed(func(x *exec, u *store.User) any { return x.packages() }),
	"fetch__AppStore": authed(func(x *exec, u *store.User) any {
		return Obj{"default_applications": x.apps()}
	}),
	"fetch__Application": authed(func(x *exec, u *store.User) any {
		if a, ok := x.findApp(); ok {
			return x.appObj(a)
		}
		return nil
	}),
	"multifetch__Application": authed(func(x *exec, u *store.User) any {
		out := []Obj{}
		for _, id := range x.strs("appIds", "app_ids", "app_id", "ids") {
			if a, ok := x.appByID(id).(Obj); ok && len(out) < maxPage {
				a["node"] = func() any { return x.appByID(id) }
				out = append(out, a)
			}
		}
		return out
	}),
	"user_edit_release_channel_settings": authed(func(x *exec, u *store.User) any {
		a, ok := x.findApp()
		if !ok {
			return nil
		}
		ch := x.str("release_channel_id")
		ch = ch[strings.LastIndex(ch, ":")+1:]
		if ch == "" {
			ch = store.Live
		}
		if !x.ok(x.s.Store.UseChannel(x.ctx, a.ID, u.ID, ch)) {
			return nil // not a channel for this user
		}
		return Obj{"application": x.appObj(a)}
	}),
	"entitlement_set_hidden": authed(func(x *exec, u *store.User) any {
		if x.args["hidden"] == nil {
			return x.unresolved("hidden")
		}
		ids := x.setApps(u, "hidden_apps", x.boolean(false, "hidden"), "item_id", "app_id_list", "app_id", "entitlement_id")
		if len(ids) == 0 {
			return x.unresolved("item_id")
		}
		for _, e := range x.entitlements() {
			if e["id"] == ids[0] {
				return Obj{"entitlement": e}
			}
		}
		return Obj{"entitlement": nil}
	}),
	"xoc_app_grouping_hide": authed(func(x *exec, u *store.User) any {
		x.setApps(u, "restricted_groupings", true, "application_grouping", "application_grouping_id", "app_grouping_id")
		return x.viewerResult()
	}),
	"xoc_app_grouping_unhide": authed(func(x *exec, u *store.User) any {
		x.setApps(u, "restricted_groupings", false, "application_grouping", "application_grouping_id", "app_grouping_id")
		return x.viewerResult()
	}),
	"asset_file_delete":      constant(Obj{"asset_parent": nil}), // deletes a device-side file; nothing is stored per device here
	"xoc_app_update_ranking": constant([]Obj{}),
	"xoc_user_installed_app_time_spent": authed(func(x *exec, u *store.User) any {
		out := []Obj{}
		for id, v := range x.library(u) {
			m, _ := v.(map[string]any)
			n, _ := strconv.ParseInt(scalar(m["playTime"]), 10, 64)
			out = append(out, Obj{"immersive_time_spent_sec_28d": n, "platform_app": func() any { return x.appByID(id) }})
		}
		return out
	}),
	"xoc_app_remote_operations": authed(func(x *exec, u *store.User) any {
		d, ok := x.myDevice()
		if !ok {
			return Obj{"operations": conn(nil)}
		}
		return x.remoteOps(d)
	}),
	"xoc_update_app_remote_operations": authed(func(x *exec, u *store.User) any {
		d, ok := x.myDevice()
		if !ok {
			return nil
		}
		in, _ := x.args["operations"].([]any)
		if len(in) == 0 {
			in = []any{x.args}
		}
		rs, err := x.s.Store.Records(x.ctx, "remote_op", "", d.ID, maxPage)
		x.fail(err)
		for _, v := range in {
			m, _ := v.(map[string]any)
			st := scalar(m["status"])
			if !contains(remoteStates, st) {
				continue
			}
			for _, r := range rs {
				if (r.UserID == u.ID || r.UserID == d.UserID) && scalar(r.Data["app_id"]) == scalar(m["app_id"]) && scalar(r.Data["operation_type"]) == scalar(m["operation_type"]) {
					r.Status = st
					_, err := x.s.Store.PutRecord(x.ctx, r, 0)
					x.fail(err)
					break // newest first; older duplicates are history
				}
			}
		}
		return x.remoteOps(d)
	}),
	"xoc_oculus_cloud_backups": authed(func(x *exec, u *store.User) any {
		bs, err := x.s.Store.ListBackups(x.ctx, u.ID)
		x.fail(err)
		apps, serials := x.strs("application_ids"), x.strs("device_serials")
		nodes := []Obj{}
		for _, b := range bs {
			o := x.backupObj(b)
			if (len(apps) == 0 || contains(apps, b.AppID)) && (len(serials) == 0 || contains(serials, scalar(o["device_serial"]))) {
				nodes = append(nodes, o)
			}
		}
		return x.page(nodes)
	}),
	"fetch__UserCloudBackup": authed(func(x *exec, u *store.User) any {
		b, err := x.s.Store.BackupByID(x.ctx, u.ID, x.str("id", "backup_id", "user_cloud_backup_id"))
		if !x.ok(err) {
			return nil
		}
		return x.backupObj(b)
	}),
	"delete_user_cloud_backup": authed(func(x *exec, u *store.User) any {
		id := x.str("user_cloud_backup_id", "backup_id", "id")
		if !x.ok(x.s.Store.DeleteBackup(x.ctx, u.ID, id)) {
			return nil
		}
		return Obj{"id": id, "deleted_id": id}
	}),
	"restore_to_device_user_cloud_backup": authed(func(x *exec, u *store.User) any {
		b, err := x.s.Store.BackupByID(x.ctx, u.ID, x.str("backup_id"))
		if !x.ok(err) {
			return nil
		}
		if d, ok := x.myDevice(); ok {
			x.put("remote_op", u.ID, d.ID, "PENDING", map[string]any{"app_id": b.AppID, "operation_type": "RESTORE_BACKUP", "backup_id": b.ID})
		}
		return Obj{"user_cloud_backup": x.backupObj(b)}
	}),
	"entitle_test_user": authed(func(x *exec, u *store.User) any {
		t := x.testUser(u)
		if t == nil {
			return nil
		}
		for _, a := range x.itemApps() {
			x.fail(x.s.Store.GrantEntitlement(x.ctx, t.ID, a.ID, "test_user"))
		}
		return success
	}),
	"test_user_revoke_entitlements": authed(func(x *exec, u *store.User) any {
		t := x.testUser(u)
		if t == nil {
			return nil
		}
		for _, a := range x.itemApps() {
			if err := x.s.Store.RevokeEntitlement(x.ctx, t.ID, a.ID); !errors.Is(err, store.ErrNotFound) {
				x.fail(err)
			}
		}
		return success
	}),
	"application_version_check": constant(Obj{"banner_message": "", "errors": []any{}, "explanation_message": ""}),

	// Capabilities gate Meta-run programs; none are enabled here.
	"xoc_all_capabilities":                          constant([]Obj{}),
	"xoc_account_capabilities":                      constant([]Obj{}),
	"xoc_account_application_grouping_capabilities": constant([]Obj{}),
}
