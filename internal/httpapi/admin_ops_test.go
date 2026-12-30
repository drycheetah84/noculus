package httpapi

import (
	"net/url"
	"testing"

	"github.com/quest-private/meta-backend/internal/store"
)

func TestSystemAppUpdatesAndAppChanges(t *testing.T) {
	w := newWorld(t)
	b, err := w.s.Store.CreateBinary(t.Context(), store.Binary{AppID: w.app.ID, PackageName: w.app.PackageName, Version: "2.0", VersionCode: 20, Size: 7, SHA256: "ab", BlobPath: "x"})
	must(t, err)
	must(t, w.s.Store.SetAppBinary(t.Context(), w.app.ID, b.Version, b.VersionCode, b.ID))
	check := func(channel string) []any {
		t.Helper()
		if channel != "" {
			w.want(200, w.call("PATCH", "/admin/v1/apps/"+w.app.ID, "admin-secret", map[string]any{"metadata": map[string]any{"update_channel": channel}}))
		}
		r := w.want(200, w.call("GET", "/firmware_ota_update?fields="+url.QueryEscape("update_interval,app_update.os_build_number(1){application_id,download_uri}"), "", nil))
		return r.j["app_update"].([]any)
	}
	if l := check(""); len(l) != 0 {
		t.Fatalf("an ordinary app was offered as a system update: %v", l)
	}
	w.want(401, w.call("PATCH", "/admin/v1/apps/"+w.app.ID, w.ta, map[string]any{"description": "x"}))
	r := w.want(200, w.call("PATCH", "/admin/v1/apps/"+w.app.ID, "admin-secret", map[string]any{"description": "New", "metadata": map[string]any{"system_update": true}}))
	if r.str("description") != "New" || r.str("display_name") != "Example Game" {
		t.Fatalf("changed app: %s", r.raw)
	}
	l := check("")
	if len(l) != 1 {
		t.Fatalf("updates: %v", l)
	}
	u := l[0].(map[string]any)
	if u["version_code"] != 20.0 || u["download_uri"] != "https://api.example.test/binaries/download/"+b.ID || u["train_version"] == "" {
		t.Errorf("update: %v", u)
	}
	if len(check("beta")) != 0 || len(check("stable")) != 1 {
		t.Error("the update channel is ignored")
	}
	w.want(200, w.call("GET", "/admin/v1/operations", "admin-secret", nil))
	w.want(200, w.call("GET", "/admin/v1/reports", "admin-secret", nil))
	w.want(401, w.call("GET", "/admin/v1/reports", w.ta, nil))
}

// A paired accessory asks with its own device type and no current version in
// the selector.
func TestAccessoryUpdateCheck(t *testing.T) {
	w := newWorld(t)
	f := url.QueryEscape("update_interval,ota.paired_headset_version(5).paired_headset_model(Quest 3).paired_headset_flavor(user).paired_headset_serial(S).paired_headset_challenge(c){download_uri,target_version}")
	r := w.want(200, w.call("GET", "/firmware_ota_update?device_type=ota.starlet&version=1&fields="+f, "", nil))
	if l, ok := r.j["ota"].([]any); !ok || len(l) != 0 {
		t.Fatalf("%s", r.raw)
	}
}
