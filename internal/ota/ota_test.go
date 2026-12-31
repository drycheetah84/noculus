package ota

import (
	"archive/zip"
	"bytes"
	"testing"
	"time"
)

func TestParseFieldsOS(t *testing.T) {
	q, err := ParseFields("update_interval,ota.eureka.version(53145330037100520).requested_version(7).delay_in_days(3).sdk_version(34).security_patch_time(2026-01-01).show_all_paths(true){download_uri,target_version,extra_install_options}")
	if err != nil {
		t.Fatal(err)
	}
	if q.Kind != KindOS || q.DeviceType != "eureka" || !q.HasVersion || q.CurrentVersion != 53145330037100520 {
		t.Fatalf("bad query: %+v", q)
	}
	if q.RequestedVersion != 7 || q.DelayInDays != 3 || q.SDKVersion != 34 || q.SecurityPatch != "2026-01-01" || !q.ShowAllPaths {
		t.Fatalf("bad args: %+v", q)
	}
	if len(q.Selection) != 3 || q.Selection[2] != "extra_install_options" {
		t.Fatalf("bad selection: %v", q.Selection)
	}
}

// The exact selector built by OSUpdateProvider in build 53145330037100520:
// no device type and no version() in fields.
func TestParseFieldsStockClient(t *testing.T) {
	q, err := ParseFields("update_interval,ota.sdk_version(34).security_patch_time(2026-10-08).show_all_paths(false).requested_version(9).delay_in_days(2){download_uri,target_version,base_version,extra_install_options,file_checksum,release_channel_id,release_channel_name,creation_time,release_tag,formatted_build_number,build_number_display_name,controller_fw_version,semantic_version}")
	if err != nil {
		t.Fatal(err)
	}
	if q.Kind != KindOS || q.DeviceType != "" || q.HasVersion || q.SDKVersion != 34 || q.SecurityPatch != "2026-10-08" || q.ShowAllPaths || q.RequestedVersion != 9 || q.DelayInDays != 2 || len(q.Selection) != 13 {
		t.Fatalf("bad query: %+v", q)
	}
	if ClampUpdateInterval(0) != 1440 || ClampUpdateInterval(86400) != 4320 || ClampUpdateInterval(60) != 60 {
		t.Fatal("interval clamp")
	}
}

func TestParseFieldsVariants(t *testing.T) {
	q, err := ParseFields("update_interval,ota.ota.eureka.user.version(5){download_uri}")
	if err != nil || q.DeviceType != "eureka.user" {
		t.Fatalf("doubled prefix: %+v %v", q, err)
	}
	q, err = ParseFields("update_interval,app_update.os_build_number(123).app_version(9){application_id,download_uri}")
	if err != nil || q.Kind != KindTrain || q.OSBuildNumber != "123" || q.AppVersion != "9" {
		t.Fatalf("train: %+v %v", q, err)
	}
	if _, err := ParseFields("update_interval"); err == nil {
		t.Fatal("expected error for selector without an edge")
	}
	if got := NormalizeDeviceType("ota.Eureka_User-x"); got != "eureka.user.x" {
		t.Fatalf("normalize=%q", got)
	}
}

func TestSelect(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	old := now.Add(-30 * 24 * time.Hour)
	rels := []Release{
		{ID: "full200", DeviceType: "eureka", TargetVersion: 200, CreatedAt: old},
		{ID: "inc100to200", DeviceType: "eureka", TargetVersion: 200, BaseVersion: 100, CreatedAt: old},
		{ID: "inc150to200", DeviceType: "eureka", TargetVersion: 200, BaseVersion: 150, CreatedAt: old},
		{ID: "full300fresh", DeviceType: "eureka", TargetVersion: 300, CreatedAt: now.Add(-time.Hour)},
		{ID: "other", DeviceType: "panther", TargetVersion: 900, CreatedAt: old},
	}
	ids := func(rs []Release) string {
		s := ""
		for _, r := range rs {
			s += r.ID + " "
		}
		return s
	}
	q := Query{Kind: KindOS, DeviceType: "eureka", CurrentVersion: 100, HasVersion: true}
	if got := ids(Select(q, false, now, rels)); got != "full300fresh " {
		t.Fatalf("latest: %q", got)
	}
	q.DelayInDays = 7
	if got := ids(Select(q, false, now, rels)); got != "inc100to200 " {
		t.Fatalf("delayed prefers matching incremental: %q", got)
	}
	if got := ids(Select(q, true, now, rels)); got != "full200 " {
		t.Fatalf("full only: %q", got)
	}
	q.ShowAllPaths = true
	if got := ids(Select(q, false, now, rels)); got != "inc100to200 full200 " {
		t.Fatalf("all paths: %q", got)
	}
	q = Query{Kind: KindOS, DeviceType: "eureka", CurrentVersion: 300, HasVersion: true}
	if got := Select(q, false, now, rels); len(got) != 0 {
		t.Fatalf("up to date device offered %q", ids(got))
	}
	q.RequestedVersion = 200
	if got := ids(Select(q, false, now, rels)); got != "full200 " {
		t.Fatalf("on-demand downgrade: %q", got)
	}
}

func TestInspectZipAndRaw(t *testing.T) {
	payload := append([]byte("CrAU"), bytes.Repeat([]byte{0xAB}, 1000)...)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.CreateHeader(&zip.FileHeader{Name: "META-INF/com/android/metadata", Method: zip.Deflate})
	w.Write([]byte("ota-type=AB\npre-device=eureka\npost-build-incremental=200\npre-build-incremental=100\n"))
	w, _ = zw.CreateHeader(&zip.FileHeader{Name: "payload.bin", Method: zip.Store})
	w.Write(payload)
	w, _ = zw.CreateHeader(&zip.FileHeader{Name: "payload_properties.txt", Method: zip.Deflate})
	w.Write([]byte("FILE_HASH=abc=\nFILE_SIZE=1004\nMETADATA_HASH=def=\nMETADATA_SIZE=10\n\n"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	info, err := Inspect(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsZip || info.PayloadSize != int64(len(payload)) || len(info.Headers) != 4 || info.Headers[0] != "FILE_HASH=abc=" {
		t.Fatalf("bad info: %+v", info)
	}
	if !bytes.Equal(data[info.PayloadOffset:info.PayloadOffset+info.PayloadSize], payload) {
		t.Fatal("offset/size do not address payload.bin")
	}
	dev, target, base := MetadataVersions(info.Metadata)
	if dev != "eureka" || target != 200 || base != 100 {
		t.Fatalf("metadata: %s %d %d", dev, target, base)
	}

	raw, err := Inspect(bytes.NewReader(payload), int64(len(payload)))
	if err != nil || raw.IsZip || raw.PayloadOffset != 0 || raw.PayloadSize != int64(len(payload)) {
		t.Fatalf("raw: %+v %v", raw, err)
	}
	if _, err := Inspect(bytes.NewReader([]byte("not an ota at all")), 17); err != ErrUnknownPackage {
		t.Fatalf("junk: %v", err)
	}

	// Compressed payload.bin must be rejected: Range offsets would be meaningless.
	buf.Reset()
	zw = zip.NewWriter(&buf)
	w, _ = zw.CreateHeader(&zip.FileHeader{Name: "payload.bin", Method: zip.Deflate})
	w.Write(payload)
	zw.Close()
	if _, err := Inspect(bytes.NewReader(buf.Bytes()), int64(buf.Len())); err == nil {
		t.Fatal("compressed payload.bin accepted")
	}
}

func TestReleaseInfo(t *testing.T) {
	typ := "full"
	m := ReleaseInfo(Release{ID: "x", Channel: "stable", TargetVersion: 53145330037100520, PayloadOffset: 10, PayloadSize: 20, Headers: []string{"A=b"}, InstallType: typ, CreatedAt: time.Date(2026, 12, 9, 0, 2, 11, 0, time.UTC)}, "https://h/ota/payload/x")
	if m["target_version"] != "53145330037100520" || m["base_version"] != "0" || m["build_number_display_name"] != "53145330037100520" {
		t.Fatalf("versions: %v", m)
	}
	if m["creation_time"] != "2026-12-09T00:02:11+0000" || m["release_cms_id"] != 0 {
		t.Fatalf("creation_time/release_cms_id: %v %v", m["creation_time"], m["release_cms_id"])
	}
	opts := m["extra_install_options"].(map[string]any)
	if opts["offset"] != int64(10) || opts["size"] != int64(20) || opts["type"] != "full" {
		t.Fatalf("opts: %v", opts)
	}
}
