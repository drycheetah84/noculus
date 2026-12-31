package httpapi

import (
	"net/url"
	"strings"
	"testing"
)

func TestUpdateCheckBeforeSignIn(t *testing.T) {
	w := newWorld(t)
	w.s.Cfg.OTARequireDevice = true
	f := url.QueryEscape("update_interval,ota.sdk_version(34).security_patch_time(2026-10-08).show_all_paths(false){download_uri}")
	r := w.call("GET", "/firmware_ota_update?access_token=OC%7C3733290306686872%7C&device_type=ota.eureka.user&version=53145330037100520&fields="+f, "", nil)
	if r.code != 200 || !strings.Contains(string(r.raw), `"ota":[]`) {
		t.Fatalf("%d %s", r.code, r.raw)
	}
}
