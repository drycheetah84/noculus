package httpapi

import (
	"testing"
)

func TestSitePeople(t *testing.T) {
	w := newWorld(t)
	al, bob := w.signedIn("alice"), w.signedIn("bobby")
	you := func(b *browser, name string) any {
		t.Helper()
		return b.want(200, "GET", "/web/people/"+name, nil)["you"]
	}
	if l := al.want(200, "GET", "/web/people?q=bob", nil)["people"]; names(l, "username") != "bobby" {
		t.Fatal(l)
	}
	al.want(404, "GET", "/web/people/nobody", nil)
	al.want(403, "POST", "/web/people/alice/follow", nil)
	// A private profile answers with a request.
	bob.want(200, "PATCH", "/web/settings", map[string]any{"privacy": map[string]any{"OC_VR_PRIVATE_PROFILE": "ON"}, "biography": "Hello"})
	bob.want(400, "PATCH", "/web/settings", map[string]any{"privacy": map[string]any{"OC_VR_PRIVATE_PROFILE": "MAYBE"}})
	al.want(200, "POST", "/web/people/bobby/follow", nil)
	if you(al, "bobby") != "requested" || bob.want(200, "GET", "/web/notifications", nil)["follow_requests"] != 1.0 {
		t.Fatal(you(al, "bobby"))
	}
	bob.want(200, "POST", "/web/people/alice/accept", nil)
	bob.want(200, "POST", "/web/people/alice/follow", nil)
	if you(al, "bobby") != "friends" {
		t.Fatal(you(al, "bobby"))
	}
	if l := al.want(200, "GET", "/web/people", nil)["friends"]; names(l, "username") != "bobby" {
		t.Fatal(l)
	}

	// Chats
	id := al.want(200, "POST", "/web/chats", map[string]any{"people": []any{"bobby"}})["id"].(string)
	if again := bob.want(200, "POST", "/web/chats", map[string]any{"people": []any{"alice"}})["id"]; again != id {
		t.Fatal(again, id)
	}
	al.want(400, "POST", "/web/chats/"+id, map[string]any{"text": " "})
	al.want(200, "POST", "/web/chats/"+id, map[string]any{"text": "Hi"})
	if c := bob.want(200, "GET", "/web/chats", nil)["chats"].([]any)[0].(map[string]any); c["last"] != "Hi" || c["unread"] != true || c["mine"] != false {
		t.Fatal(c)
	}
	c := bob.want(200, "GET", "/web/chats/"+id, nil)
	if names(c["messages"], "body") != "Hi" || bob.want(200, "GET", "/web/chats", nil)["chats"].([]any)[0].(map[string]any)["unread"] != false {
		t.Fatal(c)
	}
	g := al.want(200, "POST", "/web/chats", map[string]any{"people": []any{"bobby"}, "name": "Crew"})["id"].(string)
	al.want(200, "DELETE", "/web/chats/"+g, nil)
	al.want(404, "GET", "/web/chats/"+g, nil)
	bob.want(200, "DELETE", "/web/chats/"+g, nil)

	// Party
	al.want(200, "POST", "/web/party/invite/bobby", nil)
	in := bob.want(200, "GET", "/web/party", nil)["invited"].([]any)[0].(map[string]any)
	bob.want(200, "POST", "/api/v1/parties/"+in["id"].(string)+"/join", nil)
	if p := bob.want(200, "GET", "/web/party", nil)["current"].(map[string]any); names(p["people"], "username") == "" || p["leads"] != false {
		t.Fatal(p)
	}
	bob.want(403, "PATCH", "/web/party", map[string]any{"open": true})
	al.want(200, "PATCH", "/web/party", map[string]any{"open": true})

	// Blocking hides one from the other and closes the chat.
	bob.want(200, "POST", "/web/people/alice/block", nil)
	al.want(404, "GET", "/web/people/bobby", nil)
	al.want(403, "POST", "/web/chats/"+id, map[string]any{"text": "Hey"})
	if you(bob, "alice") != "blocked" {
		t.Fatal(you(bob, "alice"))
	}
}

func TestSiteSettingsAndAccounts(t *testing.T) {
	w := newWorld(t)
	bob, phone := w.signedIn("bobby"), w.signedIn("bobby")
	bob.want(400, "PATCH", "/web/settings", map[string]any{"username": "alice"})
	bob.want(400, "PATCH", "/web/settings", map[string]any{"username": "a b"})
	bob.want(200, "PATCH", "/web/settings", map[string]any{"name": "Rob", "username": "rob99"})
	s := bob.want(200, "GET", "/web/settings", nil)
	if s["name"] != "Rob" || s["username"] != "rob99" || len(s["choices"].([]any)) != 7 {
		t.Fatal(s)
	}
	for _, x := range s["sign_ins"].([]any) {
		if x := x.(map[string]any); x["kind"] == "web" && x["here"] == false {
			bob.want(200, "DELETE", "/web/settings/sign-ins/"+x["id"].(string), nil)
		}
	}
	phone.want(401, "GET", "/web/library", nil)
	bob.want(403, "POST", "/web/settings/password", map[string]any{"current": "wrong", "next": "another good one"})
	bob.want(200, "POST", "/web/settings/password", map[string]any{"current": "correct horse battery", "next": "another good one"})
	bob.want(200, "GET", "/web/library", nil)

	al := w.signedIn("alice")
	al.want(403, "GET", "/web/admin/users", nil)
	al.want(200, "POST", "/web/admin", map[string]any{"token": "admin-secret"})
	al.want(200, "POST", "/web/admin/users", map[string]any{"email": "d@example.test", "username": "dora", "name": "Dora", "password": "correct horse battery"})
	al.want(409, "POST", "/web/admin/users", map[string]any{"email": "e@example.test", "username": "dora", "password": "correct horse battery"})
	dora := w.signedIn("dora")
	id := ""
	for _, u := range al.want(200, "GET", "/web/admin/users", nil)["users"].([]any) {
		if u := u.(map[string]any); u["username"] == "dora" {
			id = u["id"].(string)
		}
	}
	al.want(200, "PATCH", "/web/admin/users/"+id, map[string]any{"disabled": true})
	dora.want(401, "GET", "/web/library", nil)
	al.want(400, "PATCH", "/web/admin/users/"+w.a.ID, map[string]any{"admin": false})
	bob.want(200, "POST", "/web/people/alice/report", map[string]any{"reason": "Rude"})
	r := al.want(200, "GET", "/web/admin/reports", nil)["people"].([]any)[0].(map[string]any)
	if r["reason"] != "Rude" || r["closed"] != false {
		t.Fatal(r)
	}
	al.want(200, "POST", "/web/admin/reports/abuse/"+r["id"].(string)+"/close", nil)
	al.want(404, "POST", "/web/admin/reports/other/"+r["id"].(string)+"/close", nil)
	for _, p := range []string{"ota", "unknown", "review"} {
		al.want(200, "GET", "/web/admin/"+p, nil)
		bob.want(403, "GET", "/web/admin/"+p, nil)
	}
}

// The phone app uses the pages' calls with its own session, but neither the
// developer portal nor the administration.
func TestSiteFromPhone(t *testing.T) {
	w := newWorld(t)
	r := w.want(200, w.call("POST", "/api/v1/auth/login", "", map[string]any{"email": "alice", "password": "correct horse battery"}))
	phone := r.str("access_token")
	for _, p := range []string{"/web/people", "/web/party", "/web/chats", "/web/photos", "/web/notifications", "/web/settings", "/web/library", "/web/headsets"} {
		w.want(200, w.call("GET", p, phone, nil))
		w.want(401, w.call("GET", p, "", nil))
		w.want(401, w.call("GET", p, "nonsense", nil))
	}
	must(t, w.s.Store.SetUserAdmin(t.Context(), w.a.ID, true))
	for _, p := range []string{"/web/dev/apps", "/web/admin/apps", "/web/admin/unknown"} {
		w.want(401, w.call("GET", p, phone, nil))
	}
	w.want(401, w.call("POST", "/web/admin", phone, map[string]any{"token": "x"}))

	// It approves a headset's code without a password.
	code := w.want(200, w.call("POST", "/device/login", "", map[string]any{})).str("user_code")
	w.want(401, w.call("POST", "/device", "nonsense", map[string]any{"user_code": code, "action": "approve"}))
	if s := w.want(200, w.call("POST", "/device", phone, map[string]any{"user_code": code, "action": "approve"})); s.str("status") != "APPROVED" || s.str("username") != "alice" {
		t.Fatal(s)
	}
}

func TestSmallAnswers(t *testing.T) {
	w := newWorld(t)
	w.want(200, w.call("GET", "/react_native_update?update=x", "", nil))
	if r := w.want(200, w.call("GET", "/vesta_get_user_info_with_ocid_based_auth?access_token="+w.ta, "", nil)); r.j["is_registered"] != false {
		t.Fatal(r)
	}
	for _, p := range []string{"/apple-touch-icon.png", "/apple-touch-icon-precomposed.png", "/favicon.ico"} {
		w.want(200, w.call("GET", p, "", nil))
	}
	must(t, w.s.Store.SetUserAdmin(t.Context(), w.a.ID, true))
	al := w.signedIn("alice")
	for range 2 { // recorded again after it was cleared
		w.want(404, w.call("GET", "/nobody_knows_this", "", nil))
		if l := al.want(200, "GET", "/web/admin/unknown", nil)["operations"]; names(l, "operation_name") != "GET /nobody_knows_this" {
			t.Fatal(l)
		}
		al.want(200, "DELETE", "/web/admin/unknown", nil)
	}
	w.signedIn("bobby").want(403, "DELETE", "/web/admin/unknown", nil)
}
