package graphapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quest-private/meta-backend/internal/store"
)

func (w *world) post(token string, form url.Values) map[string]any {
	w.t.Helper()
	form.Set("access_token", token)
	r := httptest.NewRequest("POST", "/graphql", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	w.s.ServeHTTP(rec, r)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		w.t.Fatal(err)
	}
	return out
}

func (w *world) legacy(token, q string, input map[string]any) map[string]any {
	b, _ := json.Marshal(map[string]any{"input": input})
	return w.post(token, url.Values{"q": {q}, "query_params": {string(b)}})
}

func (w *world) doc(token, id string, vars map[string]any) map[string]any {
	w.t.Helper()
	b, _ := json.Marshal(vars)
	out := w.post(token, url.Values{"doc_id": {id}, "variables": {string(b)}})
	if out["errors"] != nil {
		w.t.Fatalf("%s: %v", id, out["errors"])
	}
	return out
}

func TestFixedDocs(t *testing.T) {
	w := newWorld(t)
	known := map[string]bool{}
	for _, op := range w.s.catalog {
		for _, id := range op.IDs {
			known[id[0]] = true
		}
	}
	for id, text := range fixedDocs {
		d, err := parseText(text, nil)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if known[id] || w.s.byDocID[id] != "" {
			t.Errorf("%s is already served by the catalog", id)
		}
		for _, s := range d.sels {
			if roots[s.name] == nil {
				t.Errorf("%s: no resolver for %s", id, s.name)
			}
		}
		if out := w.doc(w.ta, id, map[string]any{}); out["data"] == nil {
			t.Errorf("%s: %v", id, out)
		}
	}
}

func TestLegacyQueries(t *testing.T) {
	w := newWorld(t)
	w.befriend(w.a, w.b)
	out := w.legacy(w.ta, `me() { id, blocked_users { count, nodes { id } }, payment_account { stored_credit { id, balance }, digital_orders.is_completed(true).platform(ANDROID).orderby(most_recent) { nodes } }, device_secret }`, nil)
	w.same(out, "me.id", w.a.OculusID)
	w.same(out, "me.blocked_users", map[string]any{"count": 0, "nodes": []any{}})
	w.same(out, "me.payment_account.digital_orders", map[string]any{"nodes": []any{}})
	if s, _ := at(out, "me.device_secret").(string); !regexp.MustCompile("^[0-9a-f]{64}$").MatchString(s) {
		t.Fatal("device secret isn't hex:", s)
	}
	out = w.legacy(w.ta, `viewer() { user { alias, friends { count }, is_pin_set }, privacy_audience_options.privacy_concept(FRIENDS) as privacy_friends { edges { is_currently_selected, node { base_state } } } }`, nil)
	w.same(out, "viewer.user", map[string]any{"alias": "alice", "friends": map[string]any{"count": 1}, "is_pin_set": false})
	w.same(out, "viewer.privacy_friends.edges.0", map[string]any{"is_currently_selected": true, "node": map[string]any{"base_state": "ANYONE"}})
	if len(w.legacy(w.ta, `viewer() { user { id } }`, nil)) != 1 {
		t.Fatal("legacy replies must have a single entry")
	}
	out = w.legacy(w.ta, `Mutation A : B { set_device_owner(<input>) { client_mutation_id, user { id } } }`, map[string]any{"client_mutation_id": "m1"})
	w.same(out, "set_device_owner", map[string]any{"client_mutation_id": "m1", "user": map[string]any{"id": w.a.OculusID}})
	out = w.post(w.ta, url.Values{"doc": {"\nquery UniversalShareSheetFetchDataForDestinationsQuery {\n  me {\n    ... on User {\n      groups(first: 5, selected_head_groups: [1, 2]) {\n        edges {\n          node {\n            id\n name }\n        }\n      }\n    }\n  }\n  message_threads(id: [7]) {\n    updated_time\n  }\n}\n"}})
	w.same(out, "data.me.groups.edges", []any{})
	w.same(out, "data.message_threads", []any{})
	out = w.post(w.ta, url.Values{"doc": {`query UniversalShareSheetFetchMessageThreadsWithSearchQuery { viewer { participant_search: message_threads(with_participants: "a", last: 10) { nodes { updated_time } } title_search: message_threads(with_thread_name: "a", last: 10) { nodes { name } } account_user { friends (orderby: [featured], first: 10, named: "a") { nodes { id, name } } } } }`}})
	w.same(out, "data.viewer.participant_search.nodes", []any{})
	w.same(out, "data.viewer.account_user.friends.nodes", []any{})
	if out := w.legacy("", `me() { id }`, nil); out["error"] == nil {
		t.Fatalf("anonymous: %v", out)
	}
	// Someone else's private data is never in reach of a query's author.
	out = w.post(w.tb, url.Values{"doc": {`query($i: ID){ node(id: $i) { ... on User { alias email device_secret } } }`}, "variables": {`{"i":"` + w.a.OculusID + `"}`}})
	w.same(out, "data.node", map[string]any{"alias": "alice", "email": nil, "device_secret": nil})
}

func TestPasswordChange(t *testing.T) {
	w := newWorld(t)
	other, _ := w.s.Auth.IssueUserToken(context.Background(), w.a.ID, "", "user", time.Hour)
	change := func(tok, cur, next string) any {
		in := map[string]any{"current_password": cur, "new_password": next, "new_password_confirm": next}
		return at(w.legacy(tok, `Mutation P : R { user_password_change(<input>) { user { id } } }`, in), "user_password_change")
	}
	const old = "correct horse battery"
	if change(w.ta, "wrong password", "another password") != nil || change(w.ta, old, "short") != nil || change(w.appToken(w.a), old, "another password") != nil {
		t.Fatal("change was accepted")
	}
	if change(w.ta, old, "another password") == nil {
		t.Fatal("change was refused")
	}
	if _, err := w.s.Auth.Resolve(context.Background(), other); err == nil {
		t.Fatal("other sessions must end")
	}
	if _, err := w.s.Auth.Resolve(context.Background(), w.ta); err != nil {
		t.Fatal("the changing session must survive")
	}
}

func (w *world) addMedia(u store.User, key string, extra map[string]any) store.Record {
	w.t.Helper()
	d := map[string]any{"mime": "image/jpeg", "name": key + ".jpg", "size": 10, "source_item_key": key, "width": 200, "height": 100}
	for k, v := range extra {
		d[k] = v
	}
	r, err := w.st.PutRecord(context.Background(), store.Record{Kind: "media", UserID: u.ID, Status: "ACTIVE", Data: d}, 0)
	if err != nil {
		w.t.Fatal(err)
	}
	return r
}

func TestGallery(t *testing.T) {
	w := newWorld(t)
	a := w.addMedia(w.a, "k1", nil)
	w.addMedia(w.a, "k2", nil)
	w.addMedia(w.b, "k1", nil)
	const list = "data.viewer.account.photos_hub.filtered_media_items"
	out := w.doc(w.ta, "28111976788498058", map[string]any{"first": 1})
	w.same(out, list+".page_info.has_next_page", true)
	out = w.doc(w.ta, "28111976788498058", map[string]any{"first": 1, "after": at(out, list+".page_info.end_cursor")})
	w.same(out, list+".page_info.has_next_page", false)
	w.same(out, list+".edges.0.node.source_item_key", "k1")
	w.same(out, list+".edges.0.node.aspect_ratio", 2)
	link, _ := at(out, list+".edges.0.node.screen_size_media_url").(string)
	u, err := url.Parse(link)
	if err != nil || u.Path != "/media/"+a.ID || !w.s.VerifySigned(context.Background(), u.Path, u.Query()) || w.s.VerifySigned(context.Background(), "/media/other", u.Query()) {
		t.Fatalf("link %q", link)
	}
	w.doc(w.ta, "26903925259192274", map[string]any{"input": map[string]any{"source_item_keys": []string{"k1"}, "is_favorited": true}})
	out = w.doc(w.ta, "28079025345070147", map[string]any{"sourceItemKeys": []string{"k1"}})
	w.same(out, "data.viewer.account.photos_hub.search_media_items.edges.0.node.is_favorited", true)
	w.same(w.doc(w.tb, "5550846531652495", map[string]any{"media_ids": []string{a.ID}}), "data.photos_hub_delete_media", []any{})
	w.same(w.doc(w.ta, "5550846531652495", map[string]any{"media_ids": []string{a.ID}}), "data.photos_hub_delete_media", []any{map[string]any{"id": a.ID}})
	w.same(w.doc(w.ta, "26500076239675426", nil), "data.viewer.account.photos_hub.pending_media_deletions.edges.0.node.source_item_key", "k1")
}

func TestBackupTransport(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	for _, serial := range []string{"SERIAL1", "OTHER"} {
		if _, err := w.st.CreateBackup(ctx, store.CloudBackup{UserID: w.a.ID, AppID: w.app.ID, Size: 3, BlobPath: "blobs/ab/x", Metadata: []byte(`{"backup_type":"full","apk_version_code":"12","device_serial":"` + serial + `"}`)}); err != nil {
			t.Fatal(err)
		}
	}
	in := map[string]any{"package_name": "com.example.game", "device_serial": "SERIAL1"}
	w.same(w.doc(w.ta, "8200611409976244", in), "data.xoc_apps_for_package_names", []any{map[string]any{"cloud_backup_enabled": true, "cloud_backup_rules": map[string]any{"excluded_file_paths": []any{}}}})
	out := w.doc(w.ta, "9568737829816919", in)
	w.same(out, "data.xoc_oculus_cloud_backup_for_restore.apk_version_code", 12)
	w.same(w.doc(w.tb, "9568737829816919", in), "data.xoc_oculus_cloud_backup_for_restore", nil)
	w.same(w.doc(w.ta, "26413050195007401", in), "data.xoc_delete_all_user_cloud_backups.deleted_count", 2)
}

func TestRemoteWipeStatus(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	dev, err := w.s.Auth.CreateDeviceSession(ctx, w.dev.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	status := func() any {
		out := w.post(dev, url.Values{"doc": {`query WipeStatus { me { hwm_device { ... on HWMOculusDevice { serial persisted_config { remote_wipe_status } } } } }`}})
		return at(out, "data.me.hwm_device.persisted_config.remote_wipe_status")
	}
	if s := status(); s != "NONE" {
		t.Fatalf("status %v", s)
	}
	if _, err := w.st.PutRecord(ctx, store.Record{ID: "wipe:" + w.dev.ID, Kind: "remote_wipe", UserID: w.a.ID, Status: "PENDING"}, 0); err != nil {
		t.Fatal(err)
	}
	if s := status(); s != "PENDING" {
		t.Fatalf("status %v", s)
	}
	up := url.Values{"doc": {`mutation U($input: X!) { update_remote_wipe_status(request: $input) { persisted_config { remote_wipe_status } error } }`}, "variables": {`{"input":{"remote_wipe_status":"SUCCESS"}}`}}
	w.same(w.post(dev, up), "data.update_remote_wipe_status", map[string]any{"error": nil, "persisted_config": map[string]any{"remote_wipe_status": "SUCCESS"}})
	if w.post(w.ta, up)["errors"] == nil {
		t.Fatal("only the headset may report")
	}
}

// myUserProfile is the query that a real headset sent. Its reader gives up on
// everything if a single object is a list, and friends then stay as they were.
const myUserProfile = `viewer() { user { id, email, name, account_creation_time, notifications .notification_type(room_invite) .application_platform(android) .notification_is_read(false) .sent_after(0) { nodes { id, }, }, profile_photo.size(240x240) { name, uri, width, height, }, avatar_image.size(240x240) { name, uri, width, height, }, friend_requests_received_2 { count, }, friends { count, }, alias, is_pin_set, current_room { nodes { app { display_name, }, }, }, payment_methods { nodes { id, last4, card_type, }, }, all_payment_methods { nodes { id, last4, card_type, display_name, paypal_context, }, }, client_preference_data { type, value, }, reachability_data { type, value, }, }, privacy_audience_options .privacy_concept(REAL_WORLD_IDENTITY) as privacy_real_world_identity {identity_in_search_state,edges { is_currently_selected, is_default_option, node {base_state,included_users { count, nodes { id, },}, }}, }, privacy_audience_options .privacy_concept(CURRENT_ACTIVITY) as privacy_current_activity {identity_in_search_state,edges { is_currently_selected, is_default_option, node {base_state,included_users { count, nodes { id, },}, }}, }, privacy_audience_options .privacy_concept(FRIENDS) as privacy_friends {identity_in_search_state,edges { is_currently_selected, is_default_option, node {base_state,included_users { count, nodes { id, },}, }}, }, linked_accounts_info { facebook_account { friend_policy, facebook_id, facebook_email, needs_password_to_unlink, } }}`

func TestMyUserProfile(t *testing.T) {
	w := newWorld(t)
	out := w.legacy(w.ta, myUserProfile, map[string]any{})
	if out["error"] != nil || at(out, "viewer.user.alias") != "alice" {
		t.Fatal(out)
	}
	for _, p := range []string{"user", "user.notifications", "user.friend_requests_received_2", "user.friends", "user.current_room", "user.payment_methods", "user.all_payment_methods",
		"privacy_real_world_identity.edges.0.node.included_users", "privacy_current_activity.edges.0.node.included_users", "privacy_friends.edges.0.node.included_users"} {
		if _, ok := at(out, "viewer."+p).(map[string]any); !ok {
			t.Errorf("%s must be an object: %v", p, at(out, "viewer."+p))
		}
	}
	for _, p := range []string{"user.notifications.nodes", "user.current_room.nodes", "user.client_preference_data", "user.reachability_data", "privacy_friends.edges", "privacy_friends.edges.0.node.included_users.nodes"} {
		if _, ok := at(out, "viewer."+p).([]any); !ok {
			t.Errorf("%s must be a list: %v", p, at(out, "viewer."+p))
		}
	}
	for _, p := range []string{"user.profile_photo", "user.avatar_image", "linked_accounts_info"} {
		if _, list := at(out, "viewer."+p).([]any); list {
			t.Errorf("%s must not be a list", p)
		}
	}
}

// The chat screen knows a 1:1 chat by the other person's ID.
func TestDirectThreadByPerson(t *testing.T) {
	w := newWorld(t)
	g, err := w.s.Store.CreateGroup(t.Context(), store.Group{IsDirect: true, Creator: w.a.ID}, []string{w.b.ID})
	if err != nil {
		t.Fatal(err)
	}
	x := w.s.webExec(t.Context(), w.a)
	got, err := x.byThread(w.b.OculusID)
	if err != nil || got.ID != g.ID || x.threadID(got) != w.b.OculusID {
		t.Fatal(got, err)
	}
	if _, err := x.byThread(w.a.OculusID); err == nil {
		t.Fatal("nobody chats with themselves")
	}
}

// The Presence service sends the heartbeat and joins calls by their door.
func TestPresenceService(t *testing.T) {
	w := newWorld(t)
	w.expect(at(w.call(w.ta, "PresenceProxyUserIDQuery", m{}), "viewer.user.proxy_user_id"), w.a.OculusID, "own ID")
	w.expect(at(w.call(w.ta, "PresenceHeartbeatMutation", m{"input": m{}}), "xoc_presence_heartbeat.is_success"), true, "heartbeat")
	if p, err := w.st.PresenceOf(t.Context(), w.a.ID); err != nil || !p.Online() {
		t.Fatal(p, err)
	}
	g, err := w.st.CreateGroup(t.Context(), store.Group{IsDirect: true, Creator: w.a.ID}, []string{w.b.ID})
	if err != nil {
		t.Fatal(err)
	}
	made, err := w.st.EnsureParty(t.Context(), g.ID, w.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	w.expect(at(w.call(w.ta, "PartyIdToDoorId", m{"partyId": made.ID, "id": made.ID}), "node.call_door.id"), made.ID, "door")
}
