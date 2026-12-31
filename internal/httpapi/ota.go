package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/ota"
	"github.com/quest-private/meta-backend/internal/store"
)

// OSUpdater release check (com.oculus.updater ApiDispatcher, Retrofit GET):
//
//	GET /firmware_ota_update?fields=...&access_token=...&device_type=ota.eureka
//	    &device_serial=...&version=<current>&full_update_only=<bool>
//	    Header device-access-token: <dva_...>
//
// The body is plain JSON (no GraphQL `data` envelope):
//
//	{"update_interval": N, "ota": [OSReleaseInfo...]}          OS check
//	{"update_interval": N, "app_update": [TrainReleasesInfo...]} train check
//
// See docs/RESEARCH_OTA.md.

func otaRelease(r store.OTARelease) ota.Release {
	return ota.Release{
		ID: r.ID, Channel: r.Channel, DeviceType: r.DeviceType,
		TargetVersion: r.TargetVersion, BaseVersion: r.BaseVersion,
		PayloadOffset: r.PayloadOffset, PayloadSize: r.PayloadBytes, Headers: r.PayloadHeaders,
		InstallType: r.InstallType, FileChecksum: r.FileChecksum, ReleaseTag: r.ReleaseTag,
		FormattedBuildNumber: r.Version, BuildNumberDisplayName: r.BuildDisplayName,
		SemanticVersion: r.SemanticVersion, ReleaseNotes: r.ReleaseNotes, CreatedAt: r.CreatedAt,
	}
}

func parseBoolLoose(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v == "true" || v == "1" || v == "yes"
}

func (s *Server) handleFirmwareOTAUpdate(w http.ResponseWriter, r *http.Request) {
	qv := r.URL.Query()
	interval := ota.ClampUpdateInterval(s.Cfg.OTAUpdateInterval)

	channel := "stable"
	deviceID := ""
	token := strings.TrimSpace(r.Header.Get("device-access-token"))
	if token == "" {
		token = strings.TrimSpace(qv.Get("device_access_token"))
	}
	if token != "" {
		if p, err := s.Auth.Resolve(r.Context(), token); err == nil && p.DeviceID != "" {
			deviceID = p.DeviceID
			if ch, err := s.Store.DeviceOTAChannel(r.Context(), deviceID); err == nil && ch != "" {
				channel = ch
			}
			_ = s.Store.TouchDevice(r.Context(), deviceID)
		}
	}
	q, err := ota.ParseFields(qv.Get("fields"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid fields: "+err.Error(), "GraphMethodException", 100)
		return
	}
	if deviceID == "" && s.Cfg.OTARequireDevice {
		// Strangers learn nothing about releases. It isn't an error, though: a
		// new headset checks before anybody signed in, and its setup (NuxOta)
		// can't go on after OTA_CHECK_ERROR.
		s.Log.Info("ota_check without a headset's session", "serial", qv.Get("device_serial"), "version", qv.Get("version"))
		key := "ota"
		if q.Kind == ota.KindTrain {
			key = "app_update"
		}
		writeJSON(w, http.StatusOK, map[string]any{"update_interval": interval, key: []any{}})
		return
	}
	if q.Kind == ota.KindTrain {
		apps, err := s.trainUpdates(r, channel)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"update_interval": interval, "app_update": apps})
		return
	}
	if q.DeviceType == "" {
		q.DeviceType = ota.NormalizeDeviceType(qv.Get("device_type"))
	}
	if !q.HasVersion {
		if v, err := strconv.ParseInt(strings.TrimSpace(qv.Get("version")), 10, 64); err == nil {
			q.CurrentVersion, q.HasVersion = v, true
		}
	}
	fullOnly := parseBoolLoose(qv.Get("full_update_only"))

	stored, err := s.Store.ListOTAReleases(r.Context(), channel, true)
	if err != nil {
		s.Log.Error("ota release lookup failed", "err", err)
		writeAPIError(w, http.StatusInternalServerError, "release lookup failed", "ServerError", 2)
		return
	}
	releases := make([]ota.Release, 0, len(stored))
	for _, sr := range stored {
		releases = append(releases, otaRelease(sr))
	}
	offers := ota.Select(q, fullOnly, time.Now(), releases)
	out := make([]any, 0, len(offers))
	offered := make([]string, 0, len(offers))
	for _, rel := range offers {
		out = append(out, ota.ReleaseInfo(rel, s.PublicURL("/ota/payload/"+rel.ID)))
		offered = append(offered, strconv.FormatInt(rel.TargetVersion, 10))
	}
	s.Log.Info("ota_check", "device_id", deviceID, "serial", qv.Get("device_serial"), "device_type", q.DeviceType,
		"channel", channel, "version", q.CurrentVersion, "requested_version", q.RequestedVersion,
		"full_update_only", fullOnly, "offered", strings.Join(offered, ","))
	writeJSON(w, http.StatusOK, map[string]any{"update_interval": interval, "ota": out})
}

// handleOTAPayload streams the stored package. update_engine fetches
// [offset, offset+size) with Range requests and sends no credentials, so the
// URL is a capability: the release id is an unguessable UUID and only
// published releases are served.
func (s *Server) handleOTAPayload(w http.ResponseWriter, r *http.Request) {
	rel, err := s.Store.OTAReleaseByID(r.Context(), r.PathValue("id"))
	if err != nil || !rel.Published {
		writeAPIError(w, http.StatusNotFound, "release not found", "NotFound", 404)
		return
	}
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("ETag", `"`+rel.PayloadSHA256+`"`)
	s.serveBlob(w, r, rel.PayloadPath, "", "application/octet-stream", rel.CreatedAt)
}

var channelNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// adminCreateOTARelease ingests an OTA package as a streamed multipart upload.
//
// File parts:  payload (A/B OTA zip, or a bare payload.bin), properties
// (payload_properties.txt; only needed for a bare payload.bin).
// Value parts: channel, version, target_version, base_version, device_type,
// build_fingerprint, rollback_index, install_type, file_checksum, release_tag,
// build_display_name, semantic_version, release_notes, published.
// For an OTA zip, device type and target/base versions default to the
// package's own META-INF metadata.
func (s *Server) adminCreateOTARelease(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, s.Cfg.MaxOTAUploadBytes+8<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "multipart/form-data upload required: "+err.Error(), "BadRequest", 400)
		return
	}
	form := map[string]string{}
	var sha, rel, propsText string
	var size int64
	havePayload := false
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid multipart upload: "+err.Error(), "BadRequest", 400)
			return
		}
		if err := s.readOTAPart(part, form, &sha, &size, &rel, &propsText, &havePayload); err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
			return
		}
	}
	if !havePayload {
		writeAPIError(w, http.StatusBadRequest, "multipart field 'payload' is required", "BadRequest", 400)
		return
	}
	// A multi-gigabyte upload can outlive the per-request deadline set by the
	// middleware; the bookkeeping below must not inherit an expired context.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
	defer cancel()
	r = r.WithContext(ctx)
	f, _, err := s.Blob.Open(rel)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reopen stored payload", "ServerError", 500)
		return
	}
	info, err := ota.Inspect(f, size)
	_ = f.Close()
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "unusable OTA package: "+err.Error(), "BadRequest", 400)
		return
	}
	if propsText != "" {
		info.Headers = ota.ParseProperties(propsText)
	}
	if len(info.Headers) == 0 {
		writeAPIError(w, http.StatusBadRequest, "payload properties missing: upload an OTA zip containing payload_properties.txt or add a 'properties' part", "BadRequest", 400)
		return
	}
	device, target, base := ota.MetadataVersions(info.Metadata)
	formInt := func(key string, def int64) (int64, error) {
		v := strings.TrimSpace(form[key])
		if v == "" {
			return def, nil
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			return 0, errors.New(key + " must be a non-negative integer")
		}
		return n, nil
	}
	version := strings.TrimSpace(form["version"])
	if target, err = formInt("target_version", target); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	if target == 0 && version != "" {
		target, _ = strconv.ParseInt(version, 10, 64)
	}
	if target <= 0 {
		writeAPIError(w, http.StatusBadRequest, "target_version is required (not found in package metadata)", "BadRequest", 400)
		return
	}
	if base, err = formInt("base_version", base); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	if version == "" {
		version = strconv.FormatInt(target, 10)
	}
	rollback, err := formInt("rollback_index", 1)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	installType := strings.TrimSpace(form["install_type"])
	channel := strings.ToLower(strings.TrimSpace(form["channel"]))
	if channel == "" {
		channel = "stable"
	}
	if !channelNameRe.MatchString(channel) {
		writeAPIError(w, http.StatusBadRequest, "invalid channel name", "BadRequest", 400)
		return
	}
	if err := s.Store.EnsureChannel(r.Context(), channel, ""); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to create channel", "ServerError", 500)
		return
	}
	if v := strings.TrimSpace(form["device_type"]); v != "" {
		device = v
	}
	fingerprint := strings.TrimSpace(form["build_fingerprint"])
	if fingerprint == "" {
		fingerprint = info.Metadata["post-build"]
	}
	checksum := strings.TrimSpace(form["file_checksum"])
	if checksum == "" {
		checksum = sha
	}
	published := true
	if v, ok := form["published"]; ok {
		published = parseBoolLoose(v)
	}
	release, err := s.Store.CreateOTARelease(r.Context(), store.OTARelease{
		Channel: channel, Version: version, BuildFingerprint: fingerprint,
		PayloadPath: rel, PayloadSize: size, PayloadSHA256: sha,
		RollbackIndex: rollback, Published: published,
		DeviceType: ota.NormalizeDeviceType(device), TargetVersion: target, BaseVersion: base,
		PayloadOffset: info.PayloadOffset, PayloadBytes: info.PayloadSize, PayloadHeaders: info.Headers,
		InstallType: installType, FileChecksum: checksum,
		ReleaseTag: strings.TrimSpace(form["release_tag"]), BuildDisplayName: strings.TrimSpace(form["build_display_name"]),
		SemanticVersion: strings.TrimSpace(form["semantic_version"]), ReleaseNotes: form["release_notes"],
	})
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to create release: "+err.Error(), "ServerError", 500)
		return
	}
	detail, _ := json.Marshal(map[string]any{"version": version, "channel": channel, "sha256": sha, "size": size,
		"target_version": target, "base_version": base, "device_type": release.DeviceType})
	s.Store.Audit(r.Context(), "admin", "ota.release.create", release.ID, detail)
	writeJSON(w, http.StatusCreated, s.adminOTAView(release))
}

func (s *Server) readOTAPart(part *multipart.Part, form map[string]string, sha *string, size *int64, rel, propsText *string, havePayload *bool) error {
	defer part.Close()
	name := part.FormName()
	switch {
	case name == "payload":
		if *havePayload {
			return errors.New("only one 'payload' part is allowed")
		}
		sh, sz, rl, err := s.Blob.Save(part)
		if err != nil {
			return errors.New("failed to store payload: " + err.Error())
		}
		*sha, *size, *rel, *havePayload = sh, sz, rl, true
	case name == "properties":
		b, err := io.ReadAll(io.LimitReader(part, 1<<20))
		if err != nil {
			return errors.New("failed to read properties")
		}
		*propsText = string(b)
	case name != "":
		b, err := io.ReadAll(io.LimitReader(part, 1<<20))
		if err != nil {
			return errors.New("failed to read field " + name)
		}
		form[name] = string(b)
	}
	return nil
}

// adminOTAView hides internal storage paths and adds the public payload URL.
func (s *Server) adminOTAView(r store.OTARelease) map[string]any {
	r.PayloadPath, r.PropertiesPath = "", ""
	b, _ := json.Marshal(r)
	m := map[string]any{}
	_ = json.Unmarshal(b, &m)
	m["download_uri"] = s.PublicURL("/ota/payload/" + r.ID)
	m["incremental"] = r.BaseVersion != 0
	return m
}

func (s *Server) adminListOTAReleases(w http.ResponseWriter, r *http.Request) {
	rels, err := s.Store.ListOTAReleases(r.Context(), strings.TrimSpace(r.URL.Query().Get("channel")), false)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to list releases", "ServerError", 500)
		return
	}
	out := make([]any, 0, len(rels))
	for _, rel := range rels {
		out = append(out, s.adminOTAView(rel))
	}
	writeJSON(w, http.StatusOK, map[string]any{"releases": out})
}

func (s *Server) adminUpdateOTARelease(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Published *bool `json:"published"`
	}
	if err := decodeJSONBody(r, &req, 1<<20); err != nil || req.Published == nil {
		writeAPIError(w, http.StatusBadRequest, `body must be {"published": true|false}`, "BadRequest", 400)
		return
	}
	id := r.PathValue("id")
	if err := s.Store.SetOTAReleasePublished(r.Context(), id, *req.Published); err != nil {
		s.adminStoreError(w, err, "release")
		return
	}
	detail, _ := json.Marshal(map[string]any{"published": *req.Published})
	s.Store.Audit(r.Context(), "admin", "ota.release.update", id, detail)
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "id": id, "published": *req.Published})
}

// adminDeleteOTARelease removes the release row. The content-addressed blob is
// kept: another release may reference the same bytes.
func (s *Server) adminDeleteOTARelease(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Store.DeleteOTARelease(r.Context(), id); err != nil {
		s.adminStoreError(w, err, "release")
		return
	}
	s.Store.Audit(r.Context(), "admin", "ota.release.delete", id, nil)
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "id": id})
}

func (s *Server) adminListOTAChannels(w http.ResponseWriter, r *http.Request) {
	chs, err := s.Store.ListChannels(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to list channels", "ServerError", 500)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": chs})
}

func (s *Server) adminPutOTAChannel(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(r.PathValue("name"))
	if !channelNameRe.MatchString(name) {
		writeAPIError(w, http.StatusBadRequest, "invalid channel name", "BadRequest", 400)
		return
	}
	var req struct {
		Description string `json:"description"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSONBody(r, &req, 1<<20); err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
			return
		}
	}
	if err := s.Store.EnsureChannel(r.Context(), name, req.Description); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to store channel", "ServerError", 500)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "name": name})
}

func (s *Server) adminSetDeviceOTAChannel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Channel string `json:"channel"`
	}
	if err := decodeJSONBody(r, &req, 1<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	channel := strings.ToLower(strings.TrimSpace(req.Channel))
	chs, err := s.Store.ListChannels(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to list channels", "ServerError", 500)
		return
	}
	known := false
	for _, c := range chs {
		known = known || c.Name == channel
	}
	if !known {
		writeAPIError(w, http.StatusBadRequest, "unknown channel", "BadRequest", 400)
		return
	}
	id := r.PathValue("id")
	if err := s.Store.SetDeviceOTAChannel(r.Context(), id, channel); err != nil {
		s.adminStoreError(w, err, "device")
		return
	}
	detail, _ := json.Marshal(map[string]any{"channel": channel})
	s.Store.Audit(r.Context(), "admin", "device.ota_channel.set", id, detail)
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "id": id, "channel": channel})
}

func (s *Server) adminStoreError(w http.ResponseWriter, err error, what string) {
	if errors.Is(err, store.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, what+" not found", "NotFound", 404)
		return
	}
	writeAPIError(w, http.StatusInternalServerError, "failed to update "+what, "ServerError", 500)
}
