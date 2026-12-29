// Package ota implements the pure (database-free) parts of the OSUpdater
// `/firmware_ota_update` protocol: parsing the GraphQL-style `fields`
// selector, inspecting uploaded OTA packages and choosing which release a
// device should be offered. See docs/RESEARCH_OTA.md for provenance.
package ota

import (
	"archive/zip"
	"bufio"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Kinds of release check carried by the `fields` selector.
const (
	KindOS    = "ota"
	KindTrain = "app_update"
)

// Query is a parsed `/firmware_ota_update` request.
type Query struct {
	Kind             string
	DeviceType       string // normalised, e.g. "eureka"
	CurrentVersion   int64
	HasVersion       bool
	RequestedVersion int64
	DelayInDays      int
	SDKVersion       int
	SecurityPatch    string
	ShowAllPaths     bool
	OSBuildNumber    string
	AppVersion       string
	Selection        []string
	Args             map[string]string
}

var callRe = regexp.MustCompile(`\.?([A-Za-z_][A-Za-z0-9_]*)\(([^)]*)\)`)

// NormalizeDeviceType turns "ota.eureka", "ota.eureka.user" or "Eureka" into a
// comparable lower-case token without the "ota." namespace. OSUpdater replaces
// '-' and '_' with '.' before sending, so all three separators are folded.
func NormalizeDeviceType(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.NewReplacer("-", ".", "_", ".").Replace(s)
	for strings.HasPrefix(s, "ota.") {
		s = strings.TrimPrefix(s, "ota.")
	}
	return strings.Trim(s, ".")
}

// ParseFields parses the `fields` query parameter. The build analysed
// (53145330037100520) sends the device type and current version as separate
// query parameters and only the modifiers in `fields`:
//
//	update_interval,ota.sdk_version(34).security_patch_time(2026-10-08).show_all_paths(false){download_uri,...}
//	update_interval,app_update.os_build_number(123){application_id,download_uri}
//
// Older clients inlined them (`ota.eureka.version(123)...`); both are accepted.
func ParseFields(fields string) (Query, error) {
	q := Query{Args: map[string]string{}}
	fields = strings.TrimSpace(fields)
	if fields == "" {
		return q, errors.New("empty fields")
	}
	start := -1
	for _, kind := range []string{KindOS, KindTrain} {
		for _, prefix := range []string{kind + ".", kind + "{", kind + "("} {
			idx := indexToken(fields, prefix)
			if idx >= 0 && (start < 0 || idx < start) {
				start = idx
				q.Kind = kind
			}
		}
	}
	if start < 0 {
		return q, errors.New("fields has no ota/app_update edge")
	}
	edge := fields[start:]
	head := edge
	if i := strings.IndexByte(edge, '{'); i >= 0 {
		head = edge[:i]
		sel := edge[i+1:]
		if j := strings.LastIndexByte(sel, '}'); j >= 0 {
			sel = sel[:j]
		}
		q.Selection = splitSelection(sel)
	}
	body := strings.TrimPrefix(head, q.Kind)
	firstCall := callRe.FindStringIndex(body)
	deviceType := body
	if firstCall != nil {
		deviceType = body[:firstCall[0]]
	}
	if q.Kind == KindOS {
		q.DeviceType = NormalizeDeviceType(strings.Trim(deviceType, "."))
	}
	for _, m := range callRe.FindAllStringSubmatch(body, -1) {
		name, arg := m[1], strings.Trim(strings.TrimSpace(m[2]), `"'`)
		q.Args[name] = arg
		switch name {
		case "version":
			if v, err := strconv.ParseInt(arg, 10, 64); err == nil {
				q.CurrentVersion, q.HasVersion = v, true
			}
		case "requested_version":
			q.RequestedVersion, _ = strconv.ParseInt(arg, 10, 64)
		case "delay_in_days":
			q.DelayInDays, _ = strconv.Atoi(arg)
		case "sdk_version":
			q.SDKVersion, _ = strconv.Atoi(arg)
		case "security_patch_time":
			q.SecurityPatch = arg
		case "show_all_paths":
			q.ShowAllPaths = strings.EqualFold(arg, "true") || arg == "1"
		case "os_build_number":
			q.OSBuildNumber = arg
		case "app_version":
			q.AppVersion = arg
		}
	}
	return q, nil
}

// indexToken finds prefix at the start of fields or right after a comma.
func indexToken(fields, prefix string) int {
	off := 0
	for {
		i := strings.Index(fields[off:], prefix)
		if i < 0 {
			return -1
		}
		i += off
		if i == 0 || fields[i-1] == ',' || fields[i-1] == ' ' {
			return i
		}
		off = i + 1
	}
}

func splitSelection(sel string) []string {
	var out []string
	depth := 0
	cur := strings.Builder{}
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			out = append(out, s)
		}
		cur.Reset()
	}
	for _, r := range sel {
		switch {
		case r == '{':
			depth++
		case r == '}':
			depth--
		case r == ',' && depth == 0:
			flush()
			continue
		}
		if depth == 0 && r != '}' {
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

// Release is the subset of a stored OTA release needed for selection and for
// rendering an OSReleaseInfo JSON object.
type Release struct {
	ID                     string
	Channel                string
	DeviceType             string
	TargetVersion          int64
	BaseVersion            int64 // 0 = full update
	PayloadOffset          int64
	PayloadSize            int64
	Headers                []string
	InstallType            string
	FileChecksum           string
	ReleaseTag             string
	FormattedBuildNumber   string
	BuildNumberDisplayName string
	SemanticVersion        string
	ReleaseNotes           string
	CreatedAt              time.Time
}

func (r Release) Incremental() bool { return r.BaseVersion != 0 }

// Select returns the releases to offer for q, best first. Without
// show_all_paths at most one release is returned.
//
// Rules (mirroring the client-side checks in OSUpdateManager):
//   - a release for another device type is never offered;
//   - only strictly newer targets are offered, unless requested_version names
//     an explicit target (on-demand check);
//   - an incremental is offered only when base_version equals the device's
//     current version (otherwise the client fails with
//     SOFT_ERROR_INCREMENTAL_UPDATE_MISMATCH) and full_update_only is unset;
//   - delay_in_days hides releases younger than that many days;
//   - the highest target wins, an incremental beating a full package to it.
func Select(q Query, fullOnly bool, now time.Time, releases []Release) []Release {
	var cands []Release
	for _, r := range releases {
		if dt := NormalizeDeviceType(r.DeviceType); dt != "" && q.DeviceType != "" && dt != q.DeviceType {
			continue
		}
		if q.RequestedVersion > 0 {
			if r.TargetVersion != q.RequestedVersion {
				continue
			}
		} else if q.HasVersion && r.TargetVersion <= q.CurrentVersion {
			continue
		}
		if q.HasVersion && r.TargetVersion == q.CurrentVersion {
			continue
		}
		if r.Incremental() && (fullOnly || !q.HasVersion || r.BaseVersion != q.CurrentVersion) {
			continue
		}
		if q.DelayInDays > 0 && !r.CreatedAt.IsZero() && now.Sub(r.CreatedAt) < time.Duration(q.DelayInDays)*24*time.Hour {
			continue
		}
		cands = append(cands, r)
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.TargetVersion != b.TargetVersion {
			return a.TargetVersion > b.TargetVersion
		}
		if a.Incremental() != b.Incremental() {
			return a.Incremental()
		}
		return a.CreatedAt.After(b.CreatedAt)
	})
	if !q.ShowAllPaths && len(cands) > 1 {
		cands = cands[:1]
	}
	return cands
}

// CreationTimeLayout is the format OSUpdateManager parses creation_time with
// (Java "yyyy-MM-dd'T'HH:mm:ssZ") on device-owner managed headsets.
const CreationTimeLayout = "2006-01-02T15:04:05-0700"

// ReleaseInfo renders the OSReleaseInfo JSON object (Gson model
// com.oculus.updater.net.provider.methods.OSReleaseInfo). target_version and
// base_version are Java longs; they are emitted as decimal strings because
// HorizonOS build numbers exceed 2^53 and Gson parses a quoted number into a
// long. release_cms_id is always present: the client unboxes it unchecked.
func ReleaseInfo(r Release, downloadURI string) map[string]any {
	opts := map[string]any{
		"offset":  r.PayloadOffset,
		"size":    r.PayloadSize,
		"headers": append([]string{}, r.Headers...),
	}
	if r.InstallType != "" {
		opts["type"] = r.InstallType
	}
	display := r.BuildNumberDisplayName
	if display == "" {
		display = strconv.FormatInt(r.TargetVersion, 10)
	}
	formatted := r.FormattedBuildNumber
	if formatted == "" {
		formatted = strconv.FormatInt(r.TargetVersion, 10)
	}
	return map[string]any{
		"download_uri":              downloadURI,
		"target_version":            strconv.FormatInt(r.TargetVersion, 10),
		"base_version":              strconv.FormatInt(r.BaseVersion, 10),
		"extra_install_options":     opts,
		"file_checksum":             r.FileChecksum,
		"release_channel_id":        r.Channel,
		"release_channel_name":      r.Channel,
		"creation_time":             r.CreatedAt.UTC().Format(CreationTimeLayout),
		"release_cms_id":            0,
		"release_tag":               r.ReleaseTag,
		"formatted_build_number":    formatted,
		"build_number_display_name": display,
		"controller_fw_version":     map[string]string{},
		"semantic_version":          r.SemanticVersion,
		"release_notes_cms":         r.ReleaseNotes,
	}
}

// PackageInfo describes where update_engine must read inside an uploaded file.
type PackageInfo struct {
	IsZip         bool
	PayloadOffset int64
	PayloadSize   int64
	Headers       []string          // payload_properties.txt lines (KEY=VALUE)
	Metadata      map[string]string // META-INF/com/android/metadata
}

// ErrUnknownPackage is returned for files that are neither an A/B OTA zip nor
// a raw update_engine payload.
var ErrUnknownPackage = errors.New("file is neither an A/B OTA zip nor a payload.bin")

const payloadMagic = "CrAU"

// Inspect locates the update_engine payload inside an uploaded package.
// A/B OTA zips store payload.bin uncompressed so that update_engine can stream
// it with HTTP Range requests; offset/size then address the payload inside the
// zip. A bare payload.bin is served from offset 0.
func Inspect(ra io.ReaderAt, size int64) (PackageInfo, error) {
	info := PackageInfo{Metadata: map[string]string{}}
	magic := make([]byte, 4)
	if _, err := ra.ReadAt(magic, 0); err != nil {
		return info, fmt.Errorf("read package header: %w", err)
	}
	if string(magic) == payloadMagic {
		info.PayloadSize = size
		return info, nil
	}
	zr, err := zip.NewReader(ra, size)
	if err != nil {
		return info, ErrUnknownPackage
	}
	info.IsZip = true
	found := false
	for _, f := range zr.File {
		switch f.Name {
		case "payload.bin":
			if f.Method != zip.Store {
				return info, errors.New("payload.bin is compressed inside the zip; update_engine needs it stored")
			}
			off, err := f.DataOffset()
			if err != nil {
				return info, fmt.Errorf("locate payload.bin: %w", err)
			}
			head := make([]byte, 4)
			if _, err := ra.ReadAt(head, off); err != nil || string(head) != payloadMagic {
				return info, errors.New("payload.bin does not start with the CrAU magic")
			}
			info.PayloadOffset, info.PayloadSize, found = off, int64(f.UncompressedSize64), true
		case "payload_properties.txt":
			text, err := readSmall(f)
			if err != nil {
				return info, err
			}
			info.Headers = ParseProperties(text)
		case "META-INF/com/android/metadata":
			text, err := readSmall(f)
			if err != nil {
				return info, err
			}
			for _, line := range ParseProperties(text) {
				k, v, _ := strings.Cut(line, "=")
				info.Metadata[k] = v
			}
		}
	}
	if !found {
		return info, errors.New("zip has no payload.bin (not an A/B OTA package)")
	}
	return info, nil
}

func readSmall(f *zip.File) (string, error) {
	rc, err := f.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, 1<<20))
	return string(b), err
}

// ParseProperties returns the non-empty, non-comment KEY=VALUE lines of a
// payload_properties.txt / OTA metadata file.
func ParseProperties(text string) []string {
	var out []string
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, "=") {
			continue
		}
		out = append(out, line)
	}
	return out
}

// MetadataVersions extracts (device, target, base) from OTA metadata. Target
// and base come from post-/pre-build-incremental, which on HorizonOS is the
// numeric OS version OSUpdater reports as `version`.
func MetadataVersions(md map[string]string) (device string, target, base int64) {
	device = strings.TrimSpace(strings.Split(md["pre-device"], "|")[0])
	target, _ = strconv.ParseInt(strings.TrimSpace(md["post-build-incremental"]), 10, 64)
	base, _ = strconv.ParseInt(strings.TrimSpace(md["pre-build-incremental"]), 10, 64)
	return
}

// Update-check interval bounds, in minutes. IdleUpdateManager ignores (and
// reports) an update_interval that is <= 0 or above three days.
const (
	MinUpdateIntervalMinutes     = 1
	MaxUpdateIntervalMinutes     = 3 * 24 * 60
	DefaultUpdateIntervalMinutes = 24 * 60
)

// ClampUpdateInterval forces minutes into the range the client accepts.
func ClampUpdateInterval(minutes int64) int64 {
	if minutes < MinUpdateIntervalMinutes {
		return DefaultUpdateIntervalMinutes
	}
	if minutes > MaxUpdateIntervalMinutes {
		return MaxUpdateIntervalMinutes
	}
	return minutes
}
