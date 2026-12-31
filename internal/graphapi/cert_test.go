package graphapi

import (
	"os"
	"testing"

	"github.com/quest-private/meta-backend/internal/blob"
	"github.com/quest-private/meta-backend/internal/store"
)

// The installer compares this with the downloaded file and refuses a mismatch.
func TestBuildHasCertificateHash(t *testing.T) {
	w := newWorld(t)
	f, err := os.Open("../apksig/testdata/v2.apk")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sha, _, rel, err := w.s.Blob.Save(f)
	if err != nil {
		t.Fatal(err)
	}
	x := w.as(w.a, nil)
	for range 2 { // read, then remembered
		get, _ := x.binaryFull(w.app, store.Binary{ID: "b", SHA256: sha, BlobPath: rel})["apk_cert_signature"].(func() any)
		if get == nil || get() != "gjKQtZV4MBfyOTCDnXZSsptRVxQ" {
			t.Fatal("wrong certificate hash")
		}
	}
	if x.s.certHash(store.Binary{SHA256: "none", BlobPath: "missing"}) != "" {
		t.Fatal("hash of a missing file")
	}
}

func testBlobs(t *testing.T) *blob.Store {
	t.Helper()
	b, err := blob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// As GraphQLMethods in OCMS builds them.
func TestInstallerAsksWithLists(t *testing.T) {
	w := newWorld(t)
	other := w.newApp("Other", "GAMES", `{}`)
	params := func(version string) m {
		return m{"fetch_all_assets": false, "includeLatestAvailableBinary": true, "params": m{"telemetry": nil, "app_params": []any{
			m{"app_id": w.app.ID, "device_serial": nil, "installed_version_code": version, "target_version_code": nil, "has_source_stamp": false, "supported_patch_algorithms": []any{}, "for_pre_download": false, "installed_apk_cert_signature": nil},
			m{"app_id": other.ID, "installed_version_code": "0"}, nil, "x",
		}}}
	}
	for _, version := range []string{"0", "-1", "11"} {
		d := w.call(w.ta, "EntitlementInstallData", params(version))
		w.expect(at(d, "app_binary_updates.updates.0.app_id"), w.app.ID, "app to install, with version "+version)
		w.expect(at(d, "app_binary_updates.updates.0.new_binary.__typename"), "AndroidBinary", "type of the build")
		w.expect(at(d, "app_binary_updates.updates.0.new_binary.version_code"), 12, "version")
	}
	w.expect(at(w.call(w.ta, "EntitlementInstallData", params("12")), "app_binary_updates.updates"), []any{}, "already current")
	d := w.call(w.ta, "AssetListAndBinaryIdQuery", m{"params": m{"telemetry": nil, "app_params": []any{m{"app_id": w.app.ID, "version_code": "12"}}}})
	w.expect(at(d, "app_binary_info.info.0.binary.__typename"), "AndroidBinary", "assets")
}
