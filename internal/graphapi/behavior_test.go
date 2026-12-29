package graphapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/quest-private/meta-backend/internal/store"
)

type m = map[string]any

func (w *world) expect(got any, want any, what string) {
	w.t.Helper()
	g, _ := json.Marshal(got)
	e, _ := json.Marshal(want)
	if string(g) != string(e) {
		w.t.Errorf("%s: got %.300s, want %s", what, g, e)
	}
}

func (w *world) edges(token, op, path string, vars any) int {
	w.t.Helper()
	l, _ := at(w.call(token, op, vars), path+".edges").([]any)
	return len(l)
}

func TestFollowPrivacyAndBlock(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	rel := func(a, b store.User) map[string]bool {
		out, _, err := w.st.Relations(ctx, a.ID, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	// Public profile: following is immediate.
	w.call(w.ta, "SendFollowRequestMutation", m{"input": m{"follow_requestee": w.b.OculusID}})
	w.expect(rel(w.a, w.b)[store.EdgeFollow], true, "follow a public profile")

	// Private profile, toggled the way the Settings app does it.
	w.call(w.tb, "PrivateProfileMutation", m{"input": m{"privacy_concept": "OC_VR_PRIVATE_PROFILE", "privacy": m{"base_state": "ON"}}})
	w.call(w.tc, "SendFollowRequestMutation", m{"input": m{"follow_requestee": w.b.OculusID}})
	w.expect(rel(w.c, w.b)[store.EdgeFollow], false, "follow a private profile")
	w.expect(rel(w.c, w.b)[store.EdgeFollowRequest], true, "request to a private profile")
	// Someone else cannot accept it.
	w.call(w.ta, "AcceptFollowRequestMutation", m{"input": m{"follow_requester": w.c.OculusID}})
	w.expect(rel(w.c, w.b)[store.EdgeFollow], false, "acceptance by a stranger")
	w.call(w.tb, "AcceptFollowRequestMutation", m{"input": m{"follow_requester": w.c.OculusID}})
	w.expect(rel(w.c, w.b)[store.EdgeFollow], true, "accepted request")

	w.call(w.tb, "UserBlockMutation", m{"input": m{"oc_user_id": w.c.OculusID}})
	w.expect(rel(w.c, w.b)[store.EdgeFollow], false, "block removes the follow")
	w.call(w.tc, "SendFollowRequestMutation", m{"input": m{"follow_requestee": w.b.OculusID}})
	w.expect(len(rel(w.c, w.b)), 0, "a blocked user cannot follow again")
	w.call(w.tb, "UserUnblockMutation", m{"input": m{"oc_user_id": w.c.OculusID}})
	w.expect(rel(w.b, w.c)[store.EdgeBlock], false, "unblock")
}

func TestGroupPermissions(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	g, err := w.st.CreateGroup(ctx, store.Group{Name: "Secret", Creator: w.a.ID}, nil)
	if err != nil {
		t.Fatal(err)
	}
	role := func(u store.User) string {
		r, err := w.st.GroupRole(ctx, g.ID, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	op := func(root string) string {
		for n, o := range w.s.catalog {
			if _, ok := o.Shape[root]; ok && !o.Unreferenced {
				return n
			}
		}
		t.Fatalf("no operation with root %s", root)
		return ""
	}
	id := m{"input": m{"group_id": g.ID}}
	w.expect(at(w.call(w.tb, op("xoc_group_join"), id), "xoc_group_join"), nil, "join a private group uninvited")
	w.expect(role(w.b), "", "role after refused join")
	w.expect(at(w.call(w.tb, op("vr_group"), m{"group_id": g.ID}), "vr_group"), nil, "private group is invisible")
	w.call(w.tb, op("xoc_group_delete"), id)
	w.call(w.tb, op("xoc_group_update"), m{"input": m{"group_id": g.ID, "name": "Hacked"}})
	if f, err := w.st.GroupByID(ctx, g.ID); err != nil || f.Name != "Secret" {
		t.Errorf("outsider changed the group: %v %v", f, err)
	}
	send := func(tok string) any {
		return at(w.call(tok, op("send_message_to_thread"), m{"input": m{"thread_id": g.ID, "message": "hi"}}), "send_message_to_thread.success")
	}
	w.expect(send(w.tb), false, "outsider posts")
	w.call(w.ta, op("xoc_group_add_participants"), m{"input": m{"group_id": g.ID, "oc_user_ids": []string{w.b.OculusID}}})
	w.expect(role(w.b), "invited", "invited role")
	w.call(w.tb, op("xoc_group_join"), id)
	w.expect(role(w.b), "member", "joined role")
	w.expect(send(w.tb), true, "member posts")
	ban := m{"input": m{"group_id": g.ID, "user_ids": []string{w.a.OculusID}}}
	w.call(w.tb, op("xoc_public_group_ban"), ban)
	w.expect(role(w.a), "admin", "member cannot ban the admin")
	ban["input"].(m)["user_ids"] = []string{w.b.OculusID}
	w.call(w.ta, op("xoc_public_group_ban"), ban)
	w.call(w.tb, op("xoc_group_join"), id)
	w.expect(role(w.b), "banned", "banned member rejoins")
}

func TestStoreUpdates(t *testing.T) {
	w := newWorld(t)
	vars := m{"app_id": w.app.ID, "installed_version_code": "11"}
	u := at(w.call(w.ta, "EntitlementInstallData", vars), "app_binary_updates.updates.0")
	w.expect(at(u, "new_binary.checksum_hash"), strings.Repeat("ab", 32), "update checksum")
	w.expect(at(u, "new_binary.size"), 1000, "update size")
	w.expect(at(w.call(w.tb, "EntitlementInstallData", vars), "app_binary_updates.updates"), []any{}, "no entitlement, no update")
	vars["installed_version_code"] = "12"
	w.expect(at(w.call(w.ta, "EntitlementInstallData", vars), "app_binary_updates.updates"), []any{}, "already current")

	lib := m{"input": m{"device_serial": "SERIAL1", "is_full_library_sync": true, "app_library": []any{m{"appID": w.app.ID, "appStatus": "INSTALLED", "versionCode": 11, "playTime": "77"}}}, "fetchUpdates": true}
	d := w.call(w.ta, "SyncDeviceManifest", lib)
	w.expect(at(d, "sync_device_manifest.sync_result.app_binary_updates.0.app_id"), w.app.ID, "manifest sync finds the update")
	w.expect(at(w.call(w.ta, "UserInstalledAppTimeSpent", m{}), "xoc_user_installed_app_time_spent.0.immersive_time_spent_sec_28d"), 77, "play time")
	w.expect(w.edges(w.ta, "ActiveEntitlements", "entitlements.active_android_entitlements", m{}), 1, "entitlements of the owner")
	w.expect(w.edges(w.tb, "ActiveEntitlements", "entitlements.active_android_entitlements", m{}), 0, "entitlements of another user")
}

func TestDeviceUsersAndConsent(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	serial := m{"input": m{"serial": "SERIAL1"}}
	// Knowing a serial number is not enough to join or read a headset.
	w.expect(at(w.call(w.tb, "AddToDeviceMutation", serial), "add_to_device"), nil, "join a headset with only its serial")
	w.expect(at(w.call(w.tb, "HwGetUsersOnDevice", m{"serial": "SERIAL1"}), "xhw_users_on_device"), []any{}, "list users of a foreign headset")
	dsat, err := w.s.Auth.CreateDeviceSession(ctx, w.dev.ID, 1e12)
	if err != nil {
		t.Fatal(err)
	}
	if at(w.call(w.tb, "AddToDeviceMutation", m{"input": m{"serial": "SERIAL1", "dsat": dsat}}), "add_to_device.sid") == nil {
		t.Error("join with the device token failed")
	}
	us, _ := at(w.call(w.ta, "HwGetUsersOnDevice", m{"serial": "SERIAL1"}), "xhw_users_on_device").([]any)
	w.expect(len(us), 2, "users on device")
	w.call(w.tb, "RemoveUserFromDeviceMutation", m{"input": m{"serial": "SERIAL1", "allowed_user_id": w.a.OculusID}})
	g := w.call(w.ta, "CreateGuestUserMutation", m{"input": m{"serial": "SERIAL1", "guest_first_name": "Zed"}})
	w.expect(at(g, "create_guest_user.name"), "Zed", "guest name")
	if _, _, err := w.s.Auth.Login(ctx, at(g, "create_guest_user.alias").(string)+"@guest.invalid", at(g, "create_guest_user.code").(string)); err != nil {
		t.Errorf("guest code does not sign in: %v", err)
	}

	set := func(state string, at int) any {
		return w.call(w.ta, "RLCPConsentMutation", m{"input": m{"consent_type": "OCULUS_HANDS_TRACKING", "state": state, "decision_time": at}})
	}
	w.expect(at(set("CONSENTED", 200), "set_rl_xdevice_consent.description"), "SUCCESS", "consent")
	w.expect(at(set("WITHDRAWN", 100), "set_rl_xdevice_consent.description"), "FAILED_NEWER_DECISION_ON_SERVER", "older consent")
	w.expect(at(w.call(w.ta, "UpdatedConsentDecisionsQuery", m{}), "rl_consent_wrapper.updated_rl_xdevice_decisions.0.state"), "CONSENTED", "stored consent")
}

func TestPartyInviteAndPeers(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	g, err := w.st.CreateGroup(ctx, store.Group{Name: "P", Creator: w.a.ID}, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := w.st.EnsureParty(ctx, g.ID, w.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.st.JoinParty(ctx, p.ID, w.a.ID); err != nil {
		t.Fatal(err)
	}
	joined := func() int {
		us, err := w.st.PartyUsers(ctx, p.ID, "joined")
		if err != nil {
			t.Fatal(err)
		}
		return len(us)
	}
	// Accepting a request nobody made must not pull a user in.
	w.call(w.ta, "OCAcceptRequestToJoinMutation", m{"input": m{"party_id": p.ID, "requester_id": w.c.OculusID}})
	if by, _ := w.st.PartyInviter(ctx, p.ID, w.c.ID); by != "" {
		t.Error("user invited without having asked")
	}
	w.call(w.tc, "OCRequestToJoinMutation", m{"input": m{"party_id": p.ID}})
	w.call(w.ta, "OCAcceptRequestToJoinMutation", m{"input": m{"party_id": p.ID, "requester_id": w.c.OculusID}})
	if by, _ := w.st.PartyInviter(ctx, p.ID, w.c.ID); by != w.a.ID {
		t.Errorf("accepted request did not invite: %q", by)
	}
	w.expect(joined(), 1, "party size before joining")
	w.call(w.ta, "PartyLeaveQuery", m{"input": m{"party_id": p.ID}})

	id := at(w.call(w.ta, "XRCreateDiscoverablePeer", m{"input": m{"client_app": "x", "metadata": "blob", "discoverability_mode": "DISCOVERABLE"}}), "xfb_xr_create_discoverable_peer.uuid")
	q := m{"peer_uuid": id, "client_app": "x"}
	w.expect(at(w.call(w.tb, "XRQueryDiscoverablePeer", q), "xr_query_discoverable_peer.metadata"), "blob", "peer lookup")
	w.expect(at(w.call(w.tb, "XRDeleteDiscoverablePeer", m{"input": q}), "xfb_xr_delete_discoverable_peer.success"), false, "delete a foreign peer")
	w.expect(at(w.call(w.ta, "XRDeleteDiscoverablePeer", m{"input": q}), "xfb_xr_delete_discoverable_peer.success"), true, "delete own peer")
	w.expect(at(w.call(w.ta, "GetWifiHashingSalt", m{}), "xfb_xr_wifi_hashing_salt_get.salt"), at(w.call(w.tb, "GetWifiHashingSalt", m{}), "xfb_xr_wifi_hashing_salt_get.salt"), "shared salt")

	hs := at(w.call(w.ta, "ViewerSetCastSessionHandshakeMutation", m{"input": m{"session_id": "s", "offer": "sdp"}}), "viewer_set_cast_session_handshake.cast_session_handshake.id")
	if hs == nil {
		t.Fatal("no handshake id")
	}
	w.expect(at(w.call(w.tb, "FetchWebRtcHandshakeForIdLegacy", m{"id": hs}), "fetch_webrtc_handshake_for_id_legacy"), nil, "foreign handshake")
}
