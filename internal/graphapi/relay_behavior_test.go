package graphapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"

	"github.com/quest-private/meta-backend/internal/store"
)

// rn runs the first React Native document with the given name, or whose only
// root field is name, over HTTP. It returns the data and the error message.
func (w *world) rn(token, name string, vars map[string]any) (map[string]any, string) {
	w.t.Helper()
	ids := []string{}
	for id, op := range relay.Ops {
		sels := relay.Sets[op.Set]
		if op.Name == name || len(sels) == 1 && sels[0].Name == name {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		w.t.Fatalf("no document for %s", name)
	}
	sort.Strings(ids)
	b, _ := json.Marshal(vars)
	form := url.Values{"doc_id": {ids[0]}, "variables": {string(b)}}
	if token != "" {
		form.Set("access_token", token)
	}
	r := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	w.s.ServeHTTP(rec, r)
	var out struct {
		Data   map[string]any
		Errors []struct{ Message string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		w.t.Fatalf("%s: %v", name, err)
	}
	if len(out.Errors) > 0 {
		return out.Data, out.Errors[0].Message
	}
	return out.Data, ""
}

// as makes an exec the way runRelay does.
func (w *world) as(u store.User, args map[string]any) *exec {
	x := w.s.newExec(w.t.Context(), "test", &Request{Variables: args})
	x.relay, x.viewer = true, &u
	return x
}

func in(kv ...any) map[string]any {
	m := map[string]any{}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return map[string]any{"input": m}
}

func (w *world) newApp(name, cat, metadata string) store.App {
	w.t.Helper()
	a, err := w.st.CreateApp(w.t.Context(), store.App{PackageName: "com.example." + strings.ToLower(name), DisplayName: name, DeveloperName: "Me", Category: cat, Published: true, Metadata: json.RawMessage(metadata)})
	if err != nil {
		w.t.Fatal(err)
	}
	return a
}

func (w *world) owns(u store.User, a store.App) bool {
	ok, err := w.st.UserHasEntitlement(w.t.Context(), u.ID, a.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	return ok
}

func TestStoreGivesOutOnlyFreeApps(t *testing.T) {
	w := newWorld(t)
	free, paid := w.newApp("Freebie", "GAMES", `{"free":true}`), w.newApp("Locked", "TOOLS", `{}`)
	soon := w.newApp("Later", "TOOLS", `{"free":true,"coming_soon":true}`)
	for _, a := range []store.App{paid, soon} {
		for _, f := range []string{"entitle_user", "create_order"} {
			if _, msg := w.rn(w.tb, f, in("offer_id", "offer:"+a.ID)); msg != errNoPayments.message {
				t.Errorf("%s of %s: %q", f, a.DisplayName, msg)
			}
		}
		if _, msg := w.rn(w.tb, "confirm_order", in("order_id", "order:"+a.ID)); msg != errNoPayments.message || w.owns(w.b, a) {
			t.Errorf("%s was given away", a.DisplayName)
		}
	}
	if _, msg := w.rn("", "entitle_user", in("offer_id", "offer:"+free.ID)); msg != "" && !strings.Contains(strings.ToLower(msg), "auth") {
		t.Errorf("signed out: %q", msg)
	}
	d, msg := w.rn(w.tb, "entitle_user", in("offer_id", "offer:"+free.ID))
	if msg != "" || !w.owns(w.b, free) {
		t.Fatalf("free app: %q %v", msg, d)
	}
	w.same(d, "entitle_user.entitlement.item.id", free.ID)
}

func TestStoreHomeAndSearch(t *testing.T) {
	w := newWorld(t)
	w.newApp("Zebra", "GAMES", `{"free":true}`)
	for i := range 5 {
		w.newApp(fmt.Sprintf("Tool%d", i), "TOOLS", `{}`)
	}
	d, msg := w.rn(w.ta, "StoreHomeRootPageQuery", map[string]any{"count": 10})
	b, _ := json.Marshal(d)
	for _, want := range []string{"New on this server", "Free to get", "Games", "Tools", "All apps", "Zebra"} {
		if msg != "" || !strings.Contains(string(b), want) {
			t.Errorf("the Store's first page lacks %q %s", want, msg)
		}
	}
	x := w.as(w.a, map[string]any{"filters": []any{map[string]any{"values": []any{"category:TOOLS"}}}})
	if got := x.sectionApps("section:all"); len(got) != 5 {
		t.Errorf("filter: %d apps", len(got))
	}
	x = w.as(w.a, map[string]any{"args": map[string]any{"query_string": "zeb"}})
	r := x.searchResults()["nodes"].([]Obj)
	if len(r) != 1 || x.err != nil {
		t.Fatalf("search: %v %v", r, x.err)
	}
	id := r[0]["id"].(string)
	if again, ok := x.node(id).(Obj); !ok || again["id"] != id {
		t.Errorf("%s can't be loaded again", id)
	}
	w.rn(w.ta, "recent_search_result_event", map[string]any{"data": map[string]any{"object_id": w.app.ID, "query": "exam"}})
	if l := w.as(w.a, nil).recentSearches(); len(l) != 1 || l[0]["keyword"] != "exam" {
		t.Errorf("recent searches: %v", l)
	}
}

func TestReviewsAndWishlist(t *testing.T) {
	w := newWorld(t)
	rate := func(tok string, n int) {
		w.rn(tok, "rate_application", in("application_id", w.app.ID, "quality_rating", n, "review_title", "T", "review_description", "D"))
	}
	count := func() int {
		rs, err := w.st.Records(t.Context(), "app_review", "", w.app.ID, 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(rs)
	}
	rate(w.tb, 5) // does not own the app
	rate(w.ta, 9)
	if count() != 0 {
		t.Fatal("an invalid review was stored")
	}
	rate(w.ta, 2)
	rate(w.ta, 4)
	if count() != 1 {
		t.Fatal("one review per person")
	}
	o := w.as(w.a, nil).appObj(w.app)
	if got := o["quality_rating_score"].(func() any)(); got != 4.0 {
		t.Errorf("score %v", got)
	}
	w.rn(w.tb, "unrate_application", in("application_id", w.app.ID))
	if count() != 1 {
		t.Error("somebody else's review was removed")
	}
	w.rn(w.ta, "unrate_application", in("application_id", w.app.ID))
	if count() != 0 {
		t.Error("the review is still there")
	}

	w.rn(w.ta, "wishlist_item_add", in("item_id", w.app.ID))
	if l := w.as(w.a, nil).wishlist(w.a)["items"].(func() any)().(Obj)["nodes"].([]Obj); len(l) != 1 {
		t.Errorf("wish list: %v", l)
	}
	w.rn(w.ta, "wishlist_item_remove", in("item_id", w.app.ID))
	if l := w.as(w.a, nil).wishlist(w.a)["items"].(func() any)().(Obj)["nodes"].([]Obj); len(l) != 0 {
		t.Errorf("wish list: %v", l)
	}
}

func TestContentReports(t *testing.T) {
	w := newWorld(t)
	w.rn(w.ta, "xoc_create_app_flag_report_app_flag_report", in("application", w.app.ID, "reason", "FAKE_APP", "additional_details", "It is"))
	w.rn(w.ta, "xfb_create_srt_job_horizon_user_conduct_report", in("reportee_id", w.b.OculusID, "report_reason", "SPAM"))
	rs, err := w.st.Records(t.Context(), "abuse_report", w.a.ID, "", 10)
	if err != nil || len(rs) != 2 {
		t.Fatalf("%v %v", rs, err)
	}
	subjects := rs[0].Subject + rs[1].Subject
	if !strings.Contains(subjects, w.b.ID) || !strings.Contains(subjects, w.app.ID) {
		t.Errorf("subjects %q", subjects)
	}
}

func TestShareMediaLink(t *testing.T) {
	w := newWorld(t)
	mine, theirs := w.addMedia(w.a, "k1", nil), w.addMedia(w.b, "k2", nil)
	vars := map[string]any{"media_ids": []string{mine.ID, theirs.ID}, "mediaIds": []string{mine.ID, theirs.ID}, "data": map[string]any{"media_ids": []string{mine.ID, theirs.ID}}}
	w.rn(w.ta, "photos_hub_enable_quest_media_link_sharing", vars)
	rs, err := w.st.Records(t.Context(), "media_link", w.a.ID, "", 5)
	if err != nil || len(rs) != 1 {
		t.Fatalf("%v %v", rs, err)
	}
	if ids := rs[0].Data["media_ids"].([]any); len(ids) != 1 || ids[0] != mine.ID {
		t.Errorf("shared %v", ids)
	}
}
