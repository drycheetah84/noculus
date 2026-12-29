package graphapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/quest-private/meta-backend/internal/store"
)

func TestParseText(t *testing.T) {
	names := func(ss []selection) string {
		var out []string
		for _, s := range ss {
			out = append(out, s.alias)
		}
		return strings.Join(out, " ")
	}
	d, err := parseText(`Mutation A : B { do_it(<input>) { client_mutation_id, thing { id } } }`, map[string]any{"input": map[string]any{"x": "1"}})
	if err != nil || d.name != "A" || d.sels[0].name != "do_it" || d.sels[0].args["x"] != "1" || names(d.sels[0].subs) != "client_mutation_id thing" {
		t.Fatalf("%v %+v", err, d)
	}
	d, err = parseText(`viewer() { user { friends.first(5).orderby(most_recent) as pals { nodes { id } }, photo.size(10, 20) { uri } } }`, nil)
	if err != nil {
		t.Fatal(err)
	}
	u := d.sels[0].subs[0].subs
	if names(u) != "pals photo" || u[0].name != "friends" || u[0].args["first"] != json.Number("5") || u[0].args["orderby"] != "most_recent" {
		t.Fatalf("%+v", u)
	}
	d, err = parseText(`query Q($id: ID!, $n: [Int!] = [1 2]) { a: node(id: $id, o: {k: "v\"x", l: $n}) @include(if: true) { ... on User { name } ...F } } fragment F on User { alias }`, map[string]any{"id": "7"})
	if err != nil {
		t.Fatal(err)
	}
	a := d.sels[0]
	if a.alias != "a" || a.name != "node" || names(a.subs) != "name alias" || a.args["id"] != "7" ||
		!reflect.DeepEqual(a.args["o"], map[string]any{"k": `v"x`, "l": []any{json.Number("1"), json.Number("2")}}) {
		t.Fatalf("%+v", a)
	}
	f, err := parseFields("id,start_date.date_format(U),leaderboard{id,api_name}")
	if err != nil || names(f) != "id start_date leaderboard" {
		t.Fatalf("%v %+v", err, f)
	}
	for _, bad := range []string{"{", "{a", "}", `{a(b: "x}`, "{a(}", "query Q(", "{a{b}", "a(<x)", "...", "{... on", "fragment ", strings.Repeat("{a", 200), "\"", "{a(x: 1.2.3)}"} {
		if _, err := parseText(bad, nil); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func FuzzParseText(f *testing.F) {
	for _, s := range []string{`viewer() { user { friends.first(5) as x { nodes } } }`, `query Q($a: B = {c: [1]}) { a: b(c: $a) { ...F } } fragment F on X { y }`, `Mutation A : B {r(<input>){id}}`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = parseText(s, map[string]any{"input": map[string]any{}})
		_, _ = parseFields(s)
	})
}

// sdk calls the Platform SDK API; status 0 means "expect 200".
func (w *world) sdk(token, method, path string, params url.Values, status int) map[string]any {
	w.t.Helper()
	target, body := path, ""
	if method == "GET" {
		target += "?" + params.Encode()
	} else {
		body = params.Encode()
	}
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	if !w.s.ServeSDK(rec, r) {
		w.t.Fatalf("%s %s is not routed", method, path)
	}
	if status == 0 {
		status = 200
	}
	if rec.Code != status {
		w.t.Fatalf("%s %s: status %d, want %d: %s", method, path, rec.Code, status, rec.Body)
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		w.t.Fatalf("%s %s: %v", method, path, err)
	}
	return out
}

func (w *world) appToken(u store.User) string {
	w.t.Helper()
	tok, err := w.s.Auth.IssueAppToken(context.Background(), u.ID, "", "app", w.app.ID, time.Hour)
	if err != nil {
		w.t.Fatal(err)
	}
	return tok
}

func (w *world) same(got any, path string, want any) {
	w.t.Helper()
	g, _ := json.Marshal(at(got, path))
	e, _ := json.Marshal(want)
	if string(g) != string(e) {
		all, _ := json.Marshal(got)
		w.t.Fatalf("%s = %s, want %s in %s", path, g, e, all)
	}
}

func (w *world) befriend(a, b store.User) {
	w.t.Helper()
	for _, e := range [][2]string{{a.ID, b.ID}, {b.ID, a.ID}} {
		if err := w.st.AddEdge(context.Background(), e[0], e[1], store.EdgeFollow); err != nil {
			w.t.Fatal(err)
		}
	}
}

func TestSDKAchievements(t *testing.T) {
	w := newWorld(t)
	ta := w.appToken(w.a)
	v := url.Values{}
	w.sdk(w.ta, "POST", "/me/achievements", url.Values{"api_name": {"x"}, "force_unlock": {"true"}}, 400) // no app
	w.sdk("nope", "GET", "/me", v, 401)
	if err := w.st.PutAchievement(context.Background(), store.Achievement{AppID: w.app.ID, APIName: "ten", Type: "COUNT", Target: 10}); err != nil {
		t.Fatal(err)
	}
	add := func(n, just string) {
		t.Helper()
		w.same(w.sdk(ta, "POST", "/me/achievements", url.Values{"api_name": {"ten"}, "add_count": {n}}, 0), "just_unlocked", just == "yes")
	}
	add("4", "no")
	add("6", "yes")
	add("6", "no")
	w.same(w.sdk(ta, "POST", "/me/achievements", url.Values{"api_name": {"first"}, "force_unlock": {"true"}}, 0), "just_unlocked", true)
	w.sdk(ta, "POST", "/me/achievements", url.Values{"api_name": {"bits"}, "add_bits": {"0101"}}, 0)
	w.sdk(ta, "POST", "/me/achievements", url.Values{"api_name": {"bits"}, "add_bits": {"0011"}}, 0)
	w.sdk(ta, "POST", "/me/achievements", url.Values{"api_name": {"bits"}, "add_bits": {"012"}}, 400)
	w.sdk(ta, "POST", "/me/achievements", url.Values{"api_name": {"bits"}, "add_count": {"-1"}}, 400)
	out := w.sdk(ta, "GET", "/me/achievements", url.Values{"fields": {"definition{api_name},bitfield_progress,count_progress,is_unlocked,unlock_time"}, "api_names": {`["ten","bits"]`}}, 0)
	w.same(out, "data.0.bitfield_progress", "0111")
	w.same(out, "data.0.is_unlocked", false)
	w.same(out, "data.1.definition.api_name", "ten")
	w.same(out, "data.1.count_progress", "10")
	out = w.sdk(ta, "GET", "/application/achievement_definitions", url.Values{"fields": {"achievement_type,api_name,target"}, "limit": {"2"}}, 0)
	w.same(out, "summary.total_count", 3)
	next, _ := at(out, "paging.next").(string)
	if !strings.HasPrefix(next, "https://api.example.test/application/achievement_definitions?") || strings.Contains(next, "token") {
		t.Fatalf("next = %q", next)
	}
	u, _ := url.Parse(next)
	out = w.sdk(ta, "GET", u.Path, u.Query(), 0)
	w.same(out, "data.0", map[string]any{"achievement_type": "BITFIELD", "api_name": "bits", "target": "0"})
	// Another player's progress is separate.
	w.same(w.sdk(w.appToken(w.b), "GET", "/me/achievements", v, 0), "data", []any{})
}

func TestSDKLeaderboardsAndChallenges(t *testing.T) {
	w := newWorld(t)
	ta, tb, tc := w.appToken(w.a), w.appToken(w.b), w.appToken(w.c)
	w.befriend(w.a, w.b)
	put := func(tok, score string, extra ...string) map[string]any {
		t.Helper()
		v := url.Values{"api_name": {"laps"}, "score": {score}}
		for i := 0; i+1 < len(extra); i += 2 {
			v.Set(extra[i], extra[i+1])
		}
		return w.sdk(tok, "POST", "/leaderboard_submit_entry", v, 0)
	}
	list := func(tok string, kv ...string) map[string]any {
		t.Helper()
		v := url.Values{"api_name": {"laps"}, "fields": {"rank,score,user{alias},supplementary_metric{metric},extra_data_base64"}}
		for i := 0; i+1 < len(kv); i += 2 {
			v.Set(kv[i], kv[i+1])
		}
		return w.sdk(tok, "GET", "/leaderboard_entries", v, 0)
	}
	w.same(list(ta), "data", []any{}) // no board yet: empty, not an error
	w.same(put(ta, "50", "extra_data_base64", "aGk=", "supplementary_metric", "7"), "did_update", true)
	w.same(put(ta, "40"), "did_update", false)
	put(tb, "70")
	put(tc, "9223372036854775807")
	w.sdk(ta, "POST", "/leaderboard_submit_entry", url.Values{"api_name": {"laps"}, "score": {"1.5"}}, 400)
	out := list(ta)
	w.same(out, "data.0.score", "9223372036854775807")
	w.same(out, "data.2", map[string]any{"rank": 3, "score": "50", "user": map[string]any{"alias": "alice"}, "supplementary_metric": map[string]any{"metric": 7}, "extra_data_base64": "aGk="})
	out = list(ta, "filter", "FRIENDS")
	w.same(out, "summary.total_count", 2)
	w.same(out, "data.0.user.alias", "bobby")
	w.same(list(ta, "filter", "USER_IDS", "user_ids", `["`+w.c.OculusID+`"]`), "summary.total_count", 1)
	w.same(list(ta, "filter", "USER_IDS", "user_ids", `[]`), "summary.total_count", 0)
	w.same(list(ta, "start_at", "CENTERED_ON_VIEWER", "limit", "1"), "data.0.user.alias", "alice")
	w.same(list(ta, "start_at", "OFFSET", "offset", "1", "limit", "1"), "data.0.user.alias", "bobby")

	ch := w.sdk(ta, "POST", "/"+w.app.ID+"/challenges", url.Values{"leaderboard_api_name": {"laps"}, "title": {"Race"}, "visibility": {"INVITE_ONLY"}}, 0)
	id := ch["id"].(string)
	w.sdk(tb, "GET", "/"+id, url.Values{}, 404)
	w.sdk(tb, "POST", "/"+id+"/join", url.Values{}, 404)
	out = w.sdk(ta, "POST", "/"+id+"/invite_users", url.Values{"invitees": {`["` + w.b.OculusID + `"]`}, "fields": {"invited_users{alias},participants{alias},start_date.date_format(U),leaderboard{api_name}"}}, 0)
	w.same(out, "invited_users.data.0.alias", "bobby")
	w.same(out, "participants.data.0.alias", "alice")
	w.same(out, "leaderboard.api_name", "laps")
	w.same(w.sdk(tb, "GET", "/application/challenges", url.Values{"viewer_filter": {"INVITED"}}, 0), "data.0.title", "Race")
	w.sdk(tb, "POST", "/"+id+"/join", url.Values{}, 0)
	w.same(put(tb, "80"), "updated_challenge_ids", []any{id})
	w.same(put(tc, "1", "force_update", "true"), "updated_challenge_ids", []any{})
	out = w.sdk(ta, "GET", "/"+id+"/entries", url.Values{"fields": {"score,user{alias}"}}, 0)
	w.same(out, "data", []any{map[string]any{"score": "80", "user": map[string]any{"alias": "bobby"}}})
	w.sdk(tb, "DELETE", "/"+id, url.Values{}, 403)
	w.sdk(ta, "POST", "/"+id, url.Values{"start_date": {"200"}, "end_date": {"100"}}, 400)
	w.sdk(ta, "POST", "/"+id, url.Values{"visibility": {"PUBLIC"}, "end_date": {"4000000000"}, "fields": {"visibility,end_date.date_format(U)"}}, 0)
	w.same(w.sdk(tc, "GET", "/"+id, url.Values{}, 0), "visibility", "PUBLIC")
	w.sdk(ta, "DELETE", "/"+id, url.Values{}, 0)
	w.sdk(ta, "GET", "/"+id, url.Values{}, 404)
	w.sdk(ta, "POST", "/leaderboard_remove_all_entries", url.Values{"api_name": {"laps"}}, 403)
}

func TestSDKUsersPresenceAndPurchases(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	ta, tb := w.appToken(w.a), w.appToken(w.b)
	w.befriend(w.a, w.b)
	w.same(w.sdk(ta, "GET", "/me", url.Values{"fields": {"id,alias"}}, 0), "alias", "alice")
	w.same(w.sdk(ta, "GET", "/me/friends", url.Values{"fields": {"alias"}}, 0), "data", []any{map[string]any{"alias": "bobby"}})
	org := w.sdk(ta, "GET", "/"+w.a.OculusID, url.Values{"fields": {"org_scoped_id"}}, 0)
	w.same(w.sdk(tb, "GET", "/"+w.a.OculusID, url.Values{"fields": {"org_scoped_id"}}, 0), "org_scoped_id", org["org_scoped_id"])
	if s, _ := org["org_scoped_id"].(string); len(s) != 17 || s == w.a.OculusID {
		t.Fatalf("org scoped id %q", s)
	}
	n := w.sdk(ta, "POST", "/user_nonce_generate", url.Values{}, 0)["nonce"].(string)
	check := func(uid string, want bool) {
		t.Helper()
		w.same(w.sdk(tb, "POST", "/user_nonce_validate", url.Values{"nonce": {n}, "user_id": {uid}}, 0), "is_valid", want)
	}
	check(w.a.OculusID, true)
	check(w.a.OculusID, false) // single use

	send := url.Values{"recipient_ids": {`["` + w.b.OculusID + `","` + w.c.OculusID + `"]`}, "fields": {"invites{id,recipient{alias},is_active,destination{api_name}}"}}
	w.sdk(ta, "POST", "/me/send_application_invites", send, 400)
	if _, err := w.st.SetPresence(ctx, store.Presence{UserID: w.a.ID, AppID: w.app.ID, Destination: "arena", Lobby: "L1", Joinable: true}); err != nil {
		t.Fatal(err)
	}
	out := w.sdk(ta, "POST", "/me/send_application_invites", send, 0)
	w.same(out, "invites.data.0.recipient.alias", "bobby")
	w.same(out, "invites.data.0.destination.api_name", "arena")
	w.same(out, "invites.data.1", nil) // carol is a stranger
	w.same(w.sdk(ta, "GET", "/me/sent_application_invites", url.Values{"fields": {"is_active,lobby_session_id"}}, 0), "data.0", map[string]any{"is_active": true, "lobby_session_id": "L1"})
	w.same(w.sdk(tb, "GET", "/"+w.a.OculusID, url.Values{"fields": {"presence_destination_api_name,presence_status"}}, 0), "presence_destination_api_name", "arena")

	for _, p := range []store.Product{{AppID: w.app.ID, SKU: "gem", Type: "CONSUMABLE", Name: "Gem"}, {AppID: w.app.ID, SKU: "hat", Type: "DURABLE", Name: "Hat"}} {
		if err := w.st.PutProduct(ctx, p); err != nil {
			t.Fatal(err)
		}
		if _, err := w.st.GrantPurchase(ctx, w.app.ID, p.SKU, w.a.ID, nil); err != nil {
			t.Fatal(err)
		}
	}
	w.same(w.sdk(ta, "GET", "/application/available_purchases", url.Values{"skus": {"hat"}, "fields": {"sku,current_offer{price{formatted}}"}}, 0), "data", []any{map[string]any{"sku": "hat", "current_offer": map[string]any{"price": map[string]any{"formatted": "$0.00"}}}})
	w.sdk(ta, "POST", "/application/consume_entitlement", url.Values{"sku": {"gem"}}, 0)
	w.sdk(ta, "POST", "/application/consume_entitlement", url.Values{"sku": {"gem"}}, 404)
	w.sdk(ta, "POST", "/application/consume_entitlement", url.Values{"sku": {"hat"}}, 404)
	w.same(w.sdk(ta, "GET", "/application/viewer_purchases", url.Values{"fields": {"item{sku}"}}, 0), "data", []any{map[string]any{"item": map[string]any{"sku": "hat"}}})
	w.same(w.sdk(ta, "GET", "/"+w.app.ID, url.Values{"fields": {"can_viewer_rate_and_review"}}, 0), "can_viewer_rate_and_review", true)

	p := w.sdk(ta, "POST", "/party_create", url.Values{"fields": {"id,leader{alias},users{alias}"}}, 0)
	w.same(p, "users.data.0.alias", "alice")
	w.same(w.sdk(ta, "GET", "/me", url.Values{"fields": {"current_party{id}"}}, 0), "current_party.id", p["id"])
	w.sdk(ta, "POST", "/room_create", url.Values{}, 501)
	w.sdk(ta, "POST", "/client_sdk_test_user", url.Values{"password": {"long enough pw"}}, 403)
	w.s.OpenRegistration = true
	w.sdk(ta, "POST", "/client_sdk_test_user", url.Values{"password": {"long enough pw"}}, 0)
}
