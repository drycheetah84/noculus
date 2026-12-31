package graphapi

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/quest-private/meta-backend/internal/store"
)

const (
	docSilent, docVisible, docBoot = "3785908261537705", "9598711796827800", "9274201842626448"
)

var pollVars = map[string]any{"sentSecondsAgo": 30, "includedInFeed": "true", "supportedByCaller": "true"}

// shown asks like VrShell and checks what its converter relies on. A field
// that is missing here would end the headset's home screen.
func (w *world) shown(token, doc string, vars map[string]any) []map[string]any {
	w.t.Helper()
	edges, ok := at(w.doc(token, doc, vars), "data.notifications.edges").([]any)
	if !ok {
		w.t.Fatal("edges must always be a list")
	}
	out := []map[string]any{}
	for _, e := range edges {
		n := e.(map[string]any)["node"].(map[string]any)
		text := func(paths ...string) {
			for _, p := range paths {
				if _, ok := at(n, p).(string); !ok {
					w.t.Fatalf("%s must be text: %v", p, at(n, p))
				}
			}
		}
		text("uuid", "ndid", "notification_type", "xnotif_type", "notification_seen_state", "notification_request.application.package_name",
			"rendered_notification.title", "rendered_notification.message", "rendered_notification.category", "rendered_notification.display_decision", "rendered_notification.action_display_type",
			"rendered_notification.deeplink_uri", "rendered_notification.extra_data", "rendered_notification.destination.package", "rendered_notification.destination.launch_params")
		// Its reader turns JSON numbers into 32 bits, but reads text as 64.
		for _, p := range []string{"id", "send_time", "expiry_timestamp", "notification_request.id", "notification_request.application.id"} {
			s, _ := at(n, p).(string)
			if _, err := strconv.ParseInt(s, 10, 64); err != nil {
				w.t.Fatalf("%s must be a whole number as text: %v", p, at(n, p))
			}
		}
		var extra map[string]any
		if json.Unmarshal([]byte(at(n, "rendered_notification.extra_data").(string)), &extra) != nil || extra == nil {
			w.t.Fatal("extra_data must be an object")
		}
		if at(n, "rendered_notification.deeplink_uri") == "" || at(n, "rendered_notification.use_deeplink") != true {
			w.t.Fatal("no deeplink")
		}
		if _, ok := at(n, "rendered_notification.actions").([]any); !ok {
			w.t.Fatal("actions must be a list")
		}
		out = append(out, n)
	}
	return out
}

func TestShellNotifications(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	poll := func(token string) []map[string]any { t.Helper(); return w.shown(token, docVisible, pollVars) }
	title := func(ns []map[string]any) any { return at(ns[0], "rendered_notification.title") }
	for _, d := range []string{docSilent, docVisible, docBoot} {
		if n := w.shown(w.tb, d, map[string]any{"sentSecondsAgo": 30}); len(n) != 0 {
			t.Fatal(d, n)
		}
	}

	// Following, and friends.
	if _, err := w.s.Relate(ctx, w.a, "bobby", "follow"); err != nil {
		t.Fatal(err)
	}
	n := poll(w.tb)
	if len(n) != 1 || title(n) != "ALICE" || at(n[0], "rendered_notification.display_decision") != "FEED_AND_TOAST" {
		t.Fatal(n)
	}
	if n := poll(w.tb); len(n) != 0 {
		t.Fatal("popped up twice", n)
	}
	if n := w.shown(w.tb, docBoot, map[string]any{"includedInFeed": "true"}); len(n) != 1 || at(n[0], "rendered_notification.display_decision") != "FEED" {
		t.Fatal("not in the list after a start", n)
	}
	if n := poll(w.ta); len(n) != 0 {
		t.Fatal(n)
	}
	if _, err := w.s.Relate(ctx, w.b, "alice", "follow"); err != nil {
		t.Fatal(err)
	}
	if n := poll(w.ta); len(n) != 1 || at(n[0], "rendered_notification.message") != "Follows you back. You’re friends now." {
		t.Fatal(n)
	}

	// Two messages in a chat are one notification, and none for the sender.
	id, err := w.s.StartChat(ctx, w.a, []string{"bobby"}, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"Hi", "Are you there?"} {
		if _, err := w.s.Say(ctx, w.a, id, s); err != nil {
			t.Fatal(err)
		}
	}
	if n := poll(w.tb); len(n) != 1 || at(n[0], "rendered_notification.message") != "Are you there?" || len(poll(w.ta)) != 0 ||
		at(n[0], "rendered_notification.deeplink_uri") != "systemux://browser?uri=https%3A%2F%2Fapi.example.test%2Fchats%2F"+id {
		t.Fatal(n)
	}
	if n := w.shown(w.tb, docBoot, map[string]any{"includedInFeed": "true"}); len(n) != 1 {
		t.Fatal("a chat stays in the list", n)
	}
	for i := 3; i <= maxStarts+1; i++ {
		if n := w.shown(w.tb, docBoot, map[string]any{"includedInFeed": "true"}); len(n) != 1 && i <= maxStarts || len(n) != 0 && i > maxStarts {
			t.Fatal(i, n)
		}
	}
	if err := w.s.InviteToParty(ctx, w.a, "bobby"); err != nil {
		t.Fatal(err)
	}
	if n := poll(w.tb); len(n) != 1 || at(n[0], "xnotif_type") != "party_invite" {
		t.Fatal(n)
	}

	// Whatever an administrator or an app writes, the answer stays complete.
	w.s.Notify(ctx, w.b.ID, "ADMIN", "", "", "not a link", nil)
	if n := poll(w.tb); len(n) != 1 || title(n) != "Noculus" || at(n[0], "rendered_notification.deeplink_uri") != defaultLink {
		t.Fatal(n)
	}
	if _, err := w.st.PutRecord(ctx, store.Record{ID: "old-id", Kind: "notification", UserID: w.b.ID, Subject: "ADMIN", Status: "PENDING"}, time.Hour); err != nil {
		t.Fatal(err)
	}
	if n := poll(w.tb); len(n) != 0 {
		t.Fatal(n)
	}
	w.s.Notify(ctx, w.b.ID, "ADMIN", "Hello", "", "", nil)
	one := poll(w.tb)[0]["id"]
	seen := func(token string) any {
		return at(w.doc(token, "28001289549517065", map[string]any{"input_data": map[string]any{"client_mutation_id": "1", "notification": one, "seen_state": "SEEN_AND_READ"}}), "data.shell_seen.success")
	}
	if seen(w.ta) != false || seen(w.tb) != true {
		t.Fatal("seen")
	}
	if r, err := w.st.RecordByID(ctx, "notification", one.(string)); err != nil || r.Status != "READ" {
		t.Fatal(r, err)
	}
	w.same(w.doc(w.tb, "7453235678045498", map[string]any{"data": map[string]any{"token": "x"}}), "data.shell_push_token.success", true)
}

func TestQueriesDontChange(t *testing.T) {
	w := newWorld(t)
	for name, op := range w.s.catalog {
		for _, f := range changes {
			if len(name) > 5 && name[len(name)-5:] == "Query" && op.Shape[f] != nil {
				t.Errorf("%s runs %s", name, f)
			}
		}
	}
	if err := w.st.Block(t.Context(), w.a.ID, w.b.ID); err != nil {
		t.Fatal(err)
	}
	d := w.call(w.ta, "PrivacySocialBlockedUsersQuery", map[string]any{"cursor": "", "user_id": w.b.OculusID})
	w.same(d, "viewer.user.blocked_users.edges.0.node.alias", "bobby")
	w.same(d, "viewer.user.blocked_users.page_info.has_next_page", false)
	d = w.call(w.ta, "CheckBlockingConsentFlowsQuery", map[string]any{"caller_id": "x", "device_id": "y"})
	if l, ok := at(d, "rl_consent_wrapper.check_blocking_consent_flows.flows").([]any); !ok || len(l) != 0 {
		t.Fatal(d)
	}
}
