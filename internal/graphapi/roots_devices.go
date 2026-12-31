package graphapi

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"time"

	"github.com/quest-private/meta-backend/internal/store"
)

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // the OS random source is gone; nothing safe can be issued
	}
	return hex.EncodeToString(b)
}

const codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

func randomCode(n int) string {
	out := make([]byte, n)
	for i := range out {
		v, err := rand.Int(rand.Reader, big.NewInt(int64(len(codeAlphabet))))
		if err != nil {
			panic(err)
		}
		out[i] = codeAlphabet[v.Int64()]
	}
	return string(out)
}

const joinCodeTTL = 24 * time.Hour

func joinCode() string { return randomCode(8) }

func (x *exec) joinCodeObj(r store.Record) any {
	owner, err := x.s.Store.UserByID(x.ctx, r.Subject)
	if !x.ok(err) || x.relation(owner.ID).blocked() {
		return nil
	}
	p, err := x.s.Store.PresenceOf(x.ctx, owner.ID)
	if !x.ok(err) || !p.Online() {
		return nil
	}
	code := r.ID[len("join:"):]
	return Obj{"id": r.ID, "code": code, "share_text": "Join me: " + code,
		"deeplink_target": func() any {
			return x.targetObj(p.ID, p.AppID, p.Destination, p.Deeplink, true, func() any { return x.userByUUID(owner.ID) })
		}}
}

func (x *exec) joinCode(uid string) any {
	rs, err := x.s.Store.Records(x.ctx, "join_code", uid, "", 1)
	if !x.ok(err) || len(rs) == 0 {
		return nil
	}
	return x.joinCodeObj(rs[0])
}

// secondaryUser creates a guest or test account that signs in with a
// generated code instead of an e-mail address and password.
func (x *exec) secondaryUser(u *store.User, kind string) any {
	name := clip(x.str("guest_first_name", "name", "display_name"), 60)
	if name == "" {
		name = map[string]string{"guest": "Guest", "test": "Test user"}[kind]
	}
	d, onDevice := x.myDevice()
	alias := kind + "_" + randomHex(5)
	code := randomCode(12)
	created, _, err := x.s.Auth.Register(x.ctx, alias+"@"+kind+".invalid", alias, name, code)
	if err != nil {
		x.fail(err)
		return nil
	}
	x.setState(created.ID, "created_by", u.ID)
	x.setState(created.ID, "account_kind", kind)
	if onDevice {
		x.fail(x.s.Store.AddDeviceUser(x.ctx, d.ID, created.ID, x.str("client_session_id")))
	}
	return Obj{"id": created.OculusID, "name": created.DisplayName, "alias": created.Username, "code": code}
}

func (x *exec) removeFrom(d store.Device, t store.User) any {
	x.fail(x.s.Store.RemoveDeviceUser(x.ctx, d.ID, t.ID))
	return x.userObj(t)
}

func (x *exec) invite(u *store.User) any {
	d, ok := x.myDevice()
	if !ok || d.UserID != u.ID {
		return Obj{"success": false} // only the owner may add people
	}
	to := x.str("invitee_email", "email_address", "invitee_phone_number")
	if to == "" {
		x.unresolved("invitee")
		return Obj{"success": false}
	}
	// No mail or SMS leaves this server: an existing account sees the
	// invitation on the headset, anyone else has to register first.
	_, ok = x.put("device_invite", u.ID, d.ID, "PENDING", map[string]any{"to": to, "guest_id": x.str("allowed_user_id")})
	return Obj{"success": ok}
}

func (x *exec) managedDevice() any {
	m, err := x.s.hwmDeviceObject(x.ctx)
	x.fail(err)
	return raw(x.legacyDevice(m))
}

func (x *exec) launchObj(r store.Record) Obj {
	app, dest := scalar(r.Data["app_id"]), scalar(r.Data["destination"])
	link, _ := json.Marshal(map[string]string{"destination": dest})
	return Obj{"id": r.ID, "status": r.Status, "deeplink_target": x.targetObj(r.ID, app, dest, string(link), true, func() any { return x.userByUUID(r.UserID) })}
}

func (x *exec) deviceConfigObj() any {
	m, err := x.s.deviceConfig(x.ctx)
	x.fail(err)
	if m != nil {
		m["kiosk_config"] = raw{"is_enabled": false}
	}
	return raw(m)
}

func launchStatus(status string) rootFunc {
	return authed(func(x *exec, u *store.User) any {
		r, err := x.s.Store.RecordByID(x.ctx, "remote_launch", x.str("queued_remote_launch_id", "remote_launch_id", "id"))
		if !x.ok(err) || r.UserID != u.ID {
			return nil
		}
		r.Status = status
		if status == "" {
			r.Status = clip(x.str("status"), 40)
		}
		if e := x.str("error_reason"); e != "" {
			r.Data["error_reason"] = clip(e, 500)
		}
		r, err = x.s.Store.PutRecord(x.ctx, r, 0)
		x.fail(err)
		return Obj{"queued_remote_launch": x.launchObj(r)}
	})
}

// peers are colocation adverts: opaque metadata another headset looks up by
// the random UUID it received over Bluetooth.
const peerTTL = 24 * time.Hour

func uuid4() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func (x *exec) ownPeer(u *store.User) (store.Record, bool) {
	r, err := x.s.Store.RecordByID(x.ctx, "xr_peer", x.str("peer_uuid", "uuid"))
	return r, x.ok(err) && r.UserID == u.ID
}

func (x *exec) castLink(u *store.User) Obj {
	pin := randomCode(6)
	id := randomHex(16)
	url := x.s.PublicBaseURL + "/cast/" + id
	_, err := x.s.Store.PutRecord(x.ctx, store.Record{ID: id, Kind: "cast_link", UserID: u.ID, Subject: x.str("session_id"), Status: "ACTIVE", Data: map[string]any{"pin": pin, "service": x.str("casting_service")}}, 12*time.Hour)
	x.fail(err)
	return Obj{"id": id, "casting_id": id, "casting_link_id": id, "casting_link": url, "shareable_link": url, "pin": pin, "contact_email": "", "client_mutation_id": x.str("client_mutation_id"),
		"guest_user_id": nil, "guest_user_token": nil}
}

var deviceRoots = map[string]rootFunc{
	"add_to_device": authed(func(x *exec, u *store.User) any {
		d, ok := x.deviceBySerial("serial", "device_serial")
		if !ok {
			return nil
		}
		// The device-scoped token proves the request comes from that headset.
		if x.device != d.ID {
			p, err := x.s.Auth.Resolve(x.ctx, x.str("dsat"))
			if err != nil || p.DeviceID != d.ID {
				return nil
			}
		}
		sid := x.str("client_session_id")
		if sid == "" {
			sid = uuid4()
		}
		x.fail(x.s.Store.AddDeviceUser(x.ctx, d.ID, u.ID, sid))
		return Obj{"sid": sid}
	}),
	"remove_from_device": authed(func(x *exec, u *store.User) any {
		d, ok := x.myDevice()
		if !ok {
			return nil
		}
		return Obj{"user": x.removeFrom(d, *u)}
	}),
	"remove_user_from_device": authed(func(x *exec, u *store.User) any {
		d, ok := x.myDevice()
		t := x.target("allowed_user_id")
		if !ok || t == nil || (d.UserID != u.ID && t.ID != u.ID) {
			return nil
		}
		return Obj{"removed_user": x.removeFrom(d, *t)}
	}),
	"set_family_device": authed(func(x *exec, u *store.User) any {
		d, ok := x.myDevice()
		if !ok || d.UserID != u.ID {
			return nil
		}
		x.setState(u.ID, "family_device", d.ID)
		return Obj{"user": x.userObj(*u)}
	}),
	"current_device": authed(func(x *exec, u *store.User) any {
		d, ok := x.myDevice()
		if !ok {
			return nil
		}
		owner := x.stateOf(d.UserID)
		return Obj{"id": d.ID, "serial": d.Serial, "is_app_sharing_enabled": scalar(owner["family_device"]) == d.ID}
	}),
	"xhw_users_on_device": authed(func(x *exec, u *store.User) any {
		d, ok := x.myDevice()
		if !ok {
			return []Obj{}
		}
		us, err := x.s.Store.DeviceUsers(x.ctx, d.ID)
		x.fail(err)
		out := []Obj{}
		for _, t := range us {
			o := x.userObj(t.User)
			o["client_session_id"], o["is_owner"], o["user_status"] = t.ClientSessionID, t.IsOwner, "ACTIVE"
			out = append(out, o)
		}
		return out
	}),
	"create_guest_user":             authed(func(x *exec, u *store.User) any { return x.secondaryUser(u, "guest") }),
	"create_test_user":              authed(func(x *exec, u *store.User) any { return x.secondaryUser(u, "test") }),
	"secondary_user_invite_link":    authed(func(x *exec, u *store.User) any { return x.invite(u) }),
	"invite_to_claim_guest_account": authed(func(x *exec, u *store.User) any { return x.invite(u) }),
	"hw_secondary_user_cancel_invite": authed(func(x *exec, u *store.User) any {
		d, ok := x.myDevice()
		if !ok {
			return Obj{"success": false}
		}
		rs, err := x.s.Store.Records(x.ctx, "device_invite", u.ID, d.ID, maxPage)
		x.fail(err)
		to := x.str("invitee_email", "email_address", "invitee_phone_number")
		for _, r := range rs {
			if to == "" || scalar(r.Data["to"]) == to {
				_, err := x.s.Store.DeleteRecord(x.ctx, "device_invite", u.ID, r.ID)
				x.fail(err)
			}
		}
		return Obj{"success": x.err == nil}
	}),
	"xhw_vr_lockscreen_content": constant([]Obj{}), // the lock screen falls back to its built-in art

	// A nonce shown on the headset is approved from a signed-in session.
	"hw_device_accept_login_nonce": func(x *exec) any {
		if x.relay { // a signed-out headset that has scanned a phone's code
			return x.claimHeadsetCode()
		}
		return acceptLoginNonce(x)
	},
	"hw_device_register_push_token": authed(func(x *exec, u *store.User) any {
		tok := x.str("push_token", "token", "device_token")
		if tok == "" {
			return x.unresolved("push_token")
		}
		r, err := x.s.Store.PutRecord(x.ctx, store.Record{ID: "push:" + u.ID + ":" + x.device, Kind: "push_token", UserID: u.ID, Subject: x.device, Data: map[string]any{"token": clip(tok, 4096)}}, 0)
		x.fail(err)
		return Obj{"push_token_id": r.ID}
	}),
	"oculus_device_state_update": authed(func(x *exec, u *store.User) any {
		x.setState(u.ID, "device_state."+x.device, x.args)
		return Obj{"success": true, "device_state_id": firstNonEmpty(x.device, u.OculusID)}
	}),
	"viewer_set_device_preferences": authed(func(x *exec, u *store.User) any {
		x.setState(u.ID, "device_preferences", x.args)
		return x.viewerResult()
	}),
	"assistant_privacy_device_registration": authed(func(x *exec, u *store.User) any {
		// Stable, random, and unrelated to the serial number.
		id, err := x.s.Store.InitUserState(x.ctx, u.ID, "assistant_device_id", randomHex(16))
		x.fail(err)
		return Obj{"device_privacy_identifier": id}
	}),
	"assistant_privacy_setting_update_voice_setting": authed(func(x *exec, u *store.User) any {
		x.setState(u.ID, "assistant_voice", x.args)
		return success
	}),
	"set_device_active_status_remote_launch_ping_event_stream": authed(func(x *exec, u *store.User) any {
		x.fail(x.s.Store.TouchPresence(x.ctx, u.ID))
		return Obj{"remote_launch_ping_event_stream": Obj{"id": u.OculusID}}
	}),
	"mark_as_launched_queued_remote_launch": launchStatus("LAUNCHED"),
	"mark_as_failed_queued_remote_launch":   launchStatus("FAILED"),
	"update_status_queued_remote_launch":    launchStatus(""),

	// ----- managed devices -----
	"update_oculus_device_managed_default_apps": authed(func(x *exec, u *store.User) any {
		x.setState(u.ID, "managed_default_apps", x.args["managed_default_apps_to_is_shown"])
		return Obj{"id": x.str("device_config_id"), "device_config": x.deviceConfigObj()}
	}),
	"xhw_q4b_update_managed_store_config": authed(func(x *exec, u *store.User) any { return Obj{"device_config": x.deviceConfigObj()} }),
	"update_oculus_device_config_oem_configs": authed(func(x *exec, u *store.User) any {
		x.setState(u.ID, "oem_config."+x.device, x.args)
		return Obj{"device_config": x.deviceConfigObj()}
	}),
	"xhw_q4b_managed_apps_state_update": logged("install_state", success),
	"migrate_oculus_device_from_xr_mdm": noService, // no MDM company exists here

	// ----- casting -----
	"xoc_create_cast_link":                              authed(func(x *exec, u *store.User) any { return x.castLink(u) }),
	"xoc_create_cast_anywhere_link":                     authed(func(x *exec, u *store.User) any { return x.castLink(u) }),
	"xhw_create_guest_user_casting":                     authed(func(x *exec, u *store.User) any { return x.castLink(u) }),
	"xhw_create_guest_user_for_admin_initiated_casting": authed(func(x *exec, u *store.User) any { return x.castLink(u) }),
	"casting_state_update": authed(func(x *exec, u *store.User) any {
		x.setState(u.ID, "casting", map[string]any{"state": x.str("device_casting_state"), "event": x.str("device_casting_event"), "room_id": x.str("room_id")})
		return success
	}),
	"cast_notification_send":   noService,
	"cast_anywhere_send_email": constant(Obj{"success": false}), // no mail leaves this server
	// The headset uploads a WebRTC offer, gets a handshake id back and polls
	// it until the viewer (the /cast page) has stored an answer.
	"viewer_set_cast_session_handshake": authed(func(x *exec, u *store.User) any {
		offer := x.str("offer")
		if len(offer) > 256<<10 {
			return nil
		}
		old, err := x.s.Store.Records(x.ctx, "cast_handshake", u.ID, "", 20)
		x.fail(err)
		for _, r := range old {
			_, err := x.s.Store.DeleteRecord(x.ctx, "cast_handshake", u.ID, r.ID)
			x.fail(err)
		}
		if offer == "" { // clearing the previous session
			return Obj{"cast_session_handshake": nil}
		}
		r, err := x.s.Store.PutRecord(x.ctx, store.Record{ID: randomHex(16), Kind: "cast_handshake", UserID: u.ID, Subject: x.str("session_id"), Data: map[string]any{"offer": offer}}, 10*time.Minute)
		x.fail(err)
		return Obj{"cast_session_handshake": Obj{"id": r.ID, "pin": nil}}
	}),
	"fetch_webrtc_handshake_for_id_legacy": authed(func(x *exec, u *store.User) any {
		r, err := x.s.Store.RecordByID(x.ctx, "cast_handshake", x.str("id", "handshake_id", "handshakeId"))
		if !x.ok(err) || r.UserID != u.ID {
			return nil
		}
		return Obj{"id": r.ID, "answer": r.Data["answer"]}
	}),

	// ----- colocation -----
	"xfb_xr_create_discoverable_peer": authed(func(x *exec, u *store.User) any {
		meta := x.args["metadata"]
		if meta == nil {
			meta = x.args["host_participant_app_info"]
		}
		m := scalar(meta)
		if m == "" && meta != nil {
			b, _ := json.Marshal(meta)
			m = string(b)
		}
		if len(m) > 64<<10 {
			return nil
		}
		mode := x.str("discoverability_mode")
		if mode == "" {
			mode = "DISCOVERABLE"
		}
		r, err := x.s.Store.PutRecord(x.ctx, store.Record{ID: uuid4(), Kind: "xr_peer", UserID: u.ID, Status: mode, Data: map[string]any{"client_app": x.str("client_app"), "metadata": m}}, peerTTL)
		x.fail(err)
		return Obj{"uuid": r.ID}
	}),
	"xr_query_discoverable_peer": authed(func(x *exec, u *store.User) any {
		r, err := x.s.Store.RecordByID(x.ctx, "xr_peer", x.str("peer_uuid", "uuid"))
		if !x.ok(err) || (r.UserID != u.ID && (r.Status == "HIDDEN" || x.relation(r.UserID).blocked())) {
			return nil
		}
		return Obj{"uuid": r.ID, "client_app": r.Data["client_app"], "metadata": r.Data["metadata"]}
	}),
	"xfb_xr_update_discoverable_peer": authed(func(x *exec, u *store.User) any {
		r, ok := x.ownPeer(u)
		if !ok {
			return Obj{"success": false}
		}
		r.Status = x.str("discoverability_mode")
		_, err := x.s.Store.PutRecord(x.ctx, r, peerTTL)
		return Obj{"success": x.ok(err), "uuid": r.ID}
	}),
	"xfb_xr_delete_discoverable_peer": authed(func(x *exec, u *store.User) any {
		ok, err := x.s.Store.DeleteRecord(x.ctx, "xr_peer", u.ID, x.str("peer_uuid", "uuid"))
		x.fail(err)
		return Obj{"success": ok}
	}),
	"xr_mark_system_colocation_peer_as_discovered_v2": authed(func(x *exec, u *store.User) any {
		id := x.str("discovered_peer_uuid")
		r, err := x.s.Store.RecordByID(x.ctx, "xr_peer", id)
		if !x.ok(err) || r.Status == "HIDDEN" {
			return nil
		}
		if r.UserID != u.ID {
			x.put("xr_discovery", u.ID, id, "", nil)
		}
		return Obj{"uuid": id}
	}),
	// One salt for everybody: headsets must hash the same Wi-Fi name to the
	// same value to notice that they share a room.
	"xfb_xr_wifi_hashing_salt_get":         authed(func(x *exec, u *store.User) any { return x.wifiSalt() }),
	"xfb_xr_wifi_hashing_salt_create":      authed(func(x *exec, u *store.User) any { return x.wifiSalt() }),
	"xr_delete_personal_map_data_mutation": constant(Obj{"result": "NO_MAP_DATA"}), // maps are never uploaded here
	"inflight_auto_detection_heuristics":   noService,
	"wps_anonymous_local_index":            noService,
	"xhw_estimate_timezone":                noService,

	// ----- key attestation -----
	"xfb_app_attestation_android_keystore_challenge_create": authed(func(x *exec, u *store.User) any { return x.attestationNonce(u) }),
	"xfb_app_attestation_android_keystore_key_nonce_create": authed(func(x *exec, u *store.User) any { return x.attestationNonce(u) }),
}

func (x *exec) attestationNonce(u *store.User) any {
	c, k := make([]byte, 32), make([]byte, 32)
	if _, err := rand.Read(c); err != nil {
		x.fail(err)
		return nil
	}
	if _, err := rand.Read(k); err != nil {
		x.fail(err)
		return nil
	}
	cs, ks := base64.StdEncoding.EncodeToString(c), base64.StdEncoding.EncodeToString(k)
	_, err := x.s.Store.PutRecord(x.ctx, store.Record{Kind: "attestation_nonce", UserID: u.ID, Subject: x.device, Data: map[string]any{"challenge": cs, "key": ks}}, 10*time.Minute)
	x.fail(err)
	return Obj{"challenge_nonce": cs, "key_nonce": ks}
}

func (x *exec) wifiSalt() any {
	r, err := x.s.Store.RecordByID(x.ctx, "wifi_salt", "wifi_salt")
	if errors.Is(err, store.ErrNotFound) {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			x.fail(err)
			return nil
		}
		r, err = x.s.Store.InitRecord(x.ctx, store.Record{ID: "wifi_salt", Kind: "wifi_salt", Data: map[string]any{"salt": base64.StdEncoding.EncodeToString(b)}})
	}
	if x.fail(err); x.err != nil {
		return nil
	}
	return Obj{"id": r.ID, "salt": r.Data["salt"]}
}

// acceptLoginNonce lets a signed-in headset approve a sign-in elsewhere.
var acceptLoginNonce = authed(func(x *exec, u *store.User) any {
	n := x.str("nonce", "login_nonce")
	if n == "" {
		return x.unresolved("nonce")
	}
	r, err := x.s.Store.RecordByID(x.ctx, "login_nonce", n)
	if !x.ok(err) || r.Status != "PENDING" {
		return nil
	}
	r.Status, r.Data["approved_by"] = "APPROVED", u.ID
	_, err = x.s.Store.PutRecord(x.ctx, r, 5*time.Minute)
	x.fail(err)
	return success
})
