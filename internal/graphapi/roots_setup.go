package graphapi

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/store"
)

// First-time setup (com.oculus.firsttimenux) and the profile pages it shares
// with the Store. The headset is signed out during the first steps, so those
// resolvers must work without a user.

// HeadsetCodeID is the record id of a code that a phone shows as a QR code.
func HeadsetCodeID(code string) string {
	h := sha256.Sum256([]byte(code))
	return "hc:" + hex.EncodeToString(h[:])
}

// headsetCode finds the code the headset has scanned. Whoever holds the code
// may see whose it is, but gets a token only after the phone has confirmed.
func (x *exec) headsetCode() (store.Record, *store.User, bool) {
	r, err := x.s.Store.RecordByID(x.ctx, "headset_code", HeadsetCodeID(x.str("code", "device_code")))
	if !x.ok(err) {
		return r, nil, false
	}
	u, err := x.s.Store.UserByID(x.ctx, r.UserID)
	if !x.ok(err) || u.Disabled {
		return r, nil, false
	}
	if id := x.str("frl_account_id"); id != "" && id != u.OculusID {
		return r, nil, false
	}
	return r, &u, true
}

// claimHeadsetCode is the headset's half of the exchange: it shows the
// returned number, which the user types into the phone.
func (x *exec) claimHeadsetCode() any {
	r, _, ok := x.headsetCode()
	if !ok || r.Status != "CREATED" {
		return Obj{"nonce_status": "EXPIRED", "code": "", "exception_message": "This code has expired. Create a new one on your phone."}
	}
	confirm := randomDigits(6)
	name := "Headset"
	if x.device != "" {
		if d, err := x.s.Store.DeviceByID(x.ctx, x.device); x.ok(err) {
			name = d.Model + " " + d.Serial
		}
	}
	r.Status, r.Data = "CLAIMED", map[string]any{"confirm": confirm, "device": name, "device_id": x.device}
	_, err := x.s.Store.PutRecord(x.ctx, r, 5*time.Minute)
	x.fail(err)
	return Obj{"nonce_status": "ACCEPTED", "code": confirm, "exception_message": nil}
}

func (x *exec) verifyHeadsetCode() any {
	r, u, ok := x.headsetCode()
	if !ok || r.Status != "ACCEPTED" || scalar(r.Data["device_id"]) != x.device {
		return Obj{"nonce_status": "EXPIRED", "token": nil, "is_salsa": false, "salsa_status": false}
	}
	if _, err := x.s.Store.TakeRecord(x.ctx, "headset_code", r.ID); !x.ok(err) { // one token per code
		return nil
	}
	tok, err := x.s.Auth.IssueUserToken(x.ctx, u.ID, x.device, "user", 0)
	if !x.ok(err) {
		return nil
	}
	if x.device != "" {
		d, err := x.s.Store.DeviceByID(x.ctx, x.device)
		switch {
		case err != nil:
		case d.UserID == "":
			err = x.s.Store.BindDeviceUser(x.ctx, d.ID, u.ID)
		case d.UserID != u.ID:
			err = x.s.Store.AddDeviceUser(x.ctx, d.ID, u.ID, "")
		}
		x.fail(err)
	}
	x.s.Store.Audit(x.ctx, u.ID, "user.headset_code_login", u.ID, []byte(`{}`))
	return Obj{"nonce_status": "ACCEPTED", "token": tok, "is_salsa": false, "salsa_status": false}
}

// usernameStatus is an FXIM validation status code.
func (x *exec) usernameStatus(name string) (code, message string) {
	switch {
	case len(name) < 2:
		return "ERROR_TOO_SHORT", "This username is too short."
	case len(name) > 20:
		return "ERROR_TOO_LONG", "This username is too long."
	case !ValidAlias(name):
		return "ERROR_SPECIAL_CHAR", "Usernames can only contain letters, numbers, dots, dashes and underscores."
	}
	u, err := x.s.Store.UserByUsername(x.ctx, name)
	if !x.ok(err) {
		return "OK_UNUSED", ""
	}
	if x.viewer != nil && u.ID == x.viewer.ID {
		return "OK_OWNED_BY_IDENTITY", ""
	}
	return "ERROR_OWNED_BY_USER", "This username isn't available."
}

func (x *exec) usernameSuggestions() []string {
	base := strings.ToLower(strings.Join(x.strs("username_parts", "suggestion_base"), ""))
	base = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
			return r
		}
		return -1
	}, base)
	if base == "" && x.viewer != nil {
		base = strings.ToLower(x.viewer.Username)
	}
	base = clip(base, 14)
	out := []string{}
	want := min(max(x.integer(3, "num_username_suggestions"), 1), 10)
	for i := 0; i < 5*want && len(out) < want && base != ""; i++ {
		name := base
		if i > 0 {
			name += randomDigits(4)
		}
		if code, _ := x.usernameStatus(name); code == "OK_UNUSED" {
			out = append(out, name)
		}
	}
	return out
}

func randomDigits(n int) string {
	s := ""
	for len(s) < n {
		for _, c := range randomHex(8) {
			if c >= '0' && c <= '9' && len(s) < n {
				s += string(c)
			}
		}
	}
	return s
}

// ---------- privacy pages ----------

// privacyOptions are the choices offered for one privacy concept.
func privacyOptions(key, def string) []Obj {
	opt := func(k, n, d string) Obj { return Obj{"key": k, "name": n, "description": d, "icon": nil} }
	if def == "ON" || def == "OFF" {
		return []Obj{opt("ON", "On", ""), opt("OFF", "Off", "")}
	}
	return []Obj{opt("ANYONE", "Anyone", "Everyone on this server"), opt("FOLLOWERS", "People you follow", "Only people you follow"),
		opt("FRIENDS", "Friends", "People you follow who follow you back"), opt("SELF", "Only me", "Nobody else")}
}

// privacyBundles are the presets of the "who can see you" step. A base state
// names the value each concept gets when the preset is chosen.
func (x *exec) privacyBundles() []Obj {
	type kv struct{ concept, state string }
	bundle := func(key, head, sub, det string, states ...kv) Obj {
		bs := []Obj{}
		for i, s := range states {
			bs = append(bs, Obj{"base_state": s.state, "concept": s.concept, "index": i, "sub_index": 0})
		}
		return Obj{"key": key, "heading": head, "subheading": sub, "details": det, "image": image(x.s.PublicBaseURL + DefaultAvatarPath + strings.ToLower(key)), "base_states": bs}
	}
	return []Obj{
		bundle("OPEN", "Open", "Anyone can follow you", "People on this server can find you, follow you and see when you are online.",
			kv{"OC_VR_PRIVATE_PROFILE", "OFF"}, kv{"ACTIVE_STATUS", "ON"}, kv{"CURRENT_ACTIVITY", "ANYONE"}),
		bundle("FRIENDS", "Friends", "You approve who follows you", "Only people you follow can see what you are doing.",
			kv{"OC_VR_PRIVATE_PROFILE", "ON"}, kv{"ACTIVE_STATUS", "ON"}, kv{"CURRENT_ACTIVITY", "FOLLOWERS"}),
		bundle("SOLO", "Solo", "Keep to yourself", "Nobody can see when you are online or what you are doing.",
			kv{"OC_VR_PRIVATE_PROFILE", "ON"}, kv{"ACTIVE_STATUS", "OFF"}, kv{"CURRENT_ACTIVITY", "SELF"}),
	}
}

// setupUserFields are the parts of User that only the React Native apps read.
func (x *exec) setupUserFields(u store.User, st map[string]any, self bool, o Obj) {
	pic, _ := o["profile_picture"].(Obj)
	o["vr_profile_picture"] = pic["uri"]
	o["vr_follow_status"] = o["follow_status"]
	o["mutual_friends"] = func() any {
		if x.viewer == nil {
			return conn(nil)
		}
		mine, err := x.mutuals(x.viewer.ID)
		x.fail(err)
		theirs, err := x.mutuals(u.ID)
		x.fail(err)
		return x.page(x.users(intersect(mine, theirs), nil))
	}
	if !self {
		return
	}
	done := st["profile_setup_complete"] == true
	o["setup_user_type"], o["is_profile_setup_complete"] = "NEW_USER", done
	if done {
		o["setup_user_type"] = "EDIT_PROFILE"
	}
	o["social_graph_connections"] = []Obj{} // imports from Facebook and Instagram
	o["privacy_bundles"] = func() any { return x.privacyBundles() }
	o["privacy_bundle_settings"] = func() any { return x.privacyList(u.ID)["nodes"] }
	o["privacy_settings_list"] = func() any { return x.privacyList(u.ID, x.strs("key", "keys")...) }
	o["number_of_times_nux_seen"] = func() any { return x.nuxSeen(st) }
}

func (x *exec) nuxSeen(st map[string]any) any {
	n := stateObj(st, "nux_seen")[x.str("nux_key", "nux", "key", "nux_type")]
	if n == nil {
		return 0
	}
	return n
}

// ---------- roots ----------

var noWork = constant(nil) // work accounts come from Meta's device manager

var setupRoots = map[string]rootFunc{
	// ----- signing in with a code from the phone -----
	"oculus_device_fetch_login_nonce_detail": func(x *exec) any {
		r, u, ok := x.headsetCode()
		if !ok {
			return Obj{"device": nil, "user": nil, "status": "EXPIRED", "client_session_id": nil}
		}
		photo := stateString(x.stateOf(u.ID), "photo_uri", x.s.PublicBaseURL+DefaultAvatarPath+u.OculusID)
		o := Obj{"device": nil, "status": r.Status, "client_session_id": r.ID,
			"user": Obj{"oc_user_id": u.OculusID, "username": u.Username, "alias": u.Username, "avatar_uri": photo, "profile_picture_uri": photo}}
		if d, err := x.s.Store.DeviceByID(x.ctx, x.device); x.device != "" && x.ok(err) {
			o["device"] = Obj{"device_id": d.ID, "device_serial": d.Serial, "device_name": d.Model, "device_type": d.Model}
		}
		return o
	},
	"hw_device_verify_login_nonce": func(x *exec) any { return x.verifyHeadsetCode() },

	// ----- profile -----
	"create_vr_profile": authed(func(x *exec, u *store.User) any {
		if n := x.str("username", "alias", "handle", "vr_username"); n != "" && n != u.Username {
			if code, _ := x.usernameStatus(n); !strings.HasPrefix(code, "OK") || !x.saveNames(u, n, u.DisplayName) {
				return Obj{"success": false, "profile_id": u.OculusID, "access_token": nil}
			}
		}
		tok, err := x.s.issue(x.ctx, PrincipalFrom(x.ctx), "profile")
		x.fail(err)
		return Obj{"success": true, "profile_id": u.OculusID, "access_token": tok}
	}),
	"fxim_get_username_suggestions_from_username_parts": func(x *exec) any {
		return Obj{"username_suggestions": x.usernameSuggestions(), "error": nil}
	},
	"fxim_sync_resources_v2": authed(func(x *exec, u *store.User) any { return Obj{"central_identity_id": u.OculusID, "error": nil} }),
	"input_validation":       constant(nil), // names are checked by fx_identity_management
	"xfr_profile_setup_step_started": authed(func(x *exec, u *store.User) any {
		return Obj{"client_mutation_id": x.mutationID()}
	}),
	"xoc_profile_setup_step_completed": authed(func(x *exec, u *store.User) any {
		x.setState(u.ID, "profile_setup_complete", true)
		return Obj{"client_mutation_id": x.mutationID()}
	}),
	// Only linked Facebook and Instagram accounts have such settings.
	"xfb_batch_set_social_settings": authed(func(x *exec, u *store.User) any {
		return Obj{"__typename": "XFBBatchSetSocialSettingsResponsePayload", "client_mutation_id": x.mutationID(), "success": true}
	}),
	"hide_app_grouping": authed(func(x *exec, u *store.User) any {
		x.setApps(u, "restricted_groupings", true, "application_grouping", "application_grouping_id")
		return Obj{"client_mutation_id": x.mutationID()}
	}),
	"unhide_app_grouping": authed(func(x *exec, u *store.User) any {
		x.setApps(u, "restricted_groupings", false, "application_grouping", "application_grouping_id")
		return Obj{"client_mutation_id": x.mutationID()}
	}),
	"oc_first_time_nux_hands_privacy_strings": constant(Obj{"hands_privacy_enable_hands_button": "Enable"}),

	// ----- device setup -----
	"xhw_evaluate_first_time_nux_sessionless":              constant(Obj{"evaluations": []Obj{}}),
	"xhw_hwm_first_time_nux_pre_ota_work_enrollment_check": constant(Obj{"is_work_device": false}),
	"xfr_guide_video": noService,
	"xoc_continuing_education_get_upsell_dialog_video_data": noService,
	"localized_string":            constant(nil), // Facebook upsell texts
	"account_unification_strings": noService,

	// ----- work accounts -----
	"create_work_profile_user":                          noWork,
	"set_enterprise_device_owner":                       noWork,
	"set_enterprise_device_owner_with_enrollment_token": noWork,
	"set_work_device_owner":                             noWork,
	"work_dbl_get_access_token":                         noWork,
	"work_dbl_poll_auth_code":                           noWork,
	"xfb_exchange_wa_for_frl_and_oculus_tokens":         noWork,
	"xhw_create_hwm_first_time_nux_qr_pairing_code":     noWork,
}

// mutationID echoes the client's own id, which Relay requires on mutations.
func (x *exec) mutationID() any {
	if s := x.str("client_mutation_id"); s != "" {
		return s
	}
	return nil
}
