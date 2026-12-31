package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quest-private/meta-backend/internal/store"
)

// Uploads made by system services:
//
//   - resumable uploads (rupload.facebook.com): GET /{namespace}/{key} asks how
//     much has arrived, POST sends the rest from the Offset header on;
//   - cloud backups: POST /{user}/user_cloud_backup;
//   - bug reports: POST /report_bug, whose large files were sent before as
//     resumable uploads and are referred to by handle.

// uploadNamespaces maps the namespace to whether the file belongs in the
// user's media library. Other files are only kept under their handle.
var uploadNamespaces = map[string]bool{
	"photoshub_upload_media": true, "frl_photoshub_video_upload": true, "photoshub_upload_media_frl": true, "frl_photoshub_video_upload_frl": true, "frl_photoshub_video_upload_ar": true,
	"oculus_cloud_storage": false, "oculus_ariane_recording_upload": false, "oc_bug_reports": false, "xr_map_upload": false,
	"messenger_audio": false, "messenger_image": false, "messenger_video": false, "messenger_gif": false, "messenger_file": false,
	"horizon_hyperscape_captures": false, "transport": false,
}

const (
	handlePrefix  = "hz:"
	handleTTL     = 7 * 24 * time.Hour
	partialMaxAge = 48 * time.Hour
	maxPartials   = 32 // unfinished uploads per account
)

type keyLock struct {
	mu   sync.Mutex
	busy map[string]bool
}

func (l *keyLock) try(k string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.busy == nil {
		l.busy = map[string]bool{}
	}
	if l.busy[k] {
		return false
	}
	l.busy[k] = true
	return true
}

func (l *keyLock) release(k string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.busy, k)
}

func header(r *http.Request, names ...string) string {
	q := r.URL.Query()
	for _, n := range names {
		for _, v := range []string{r.Header.Get(n), r.Header.Get(strings.ReplaceAll(n, "_", "-")), q.Get(n)} {
			if v != "" {
				return v
			}
		}
	}
	return ""
}

func (s *Server) handleResumable(w http.ResponseWriter, r *http.Request) {
	ns, key := strings.Split(strings.Trim(r.URL.Path, "/"), "/")[0], r.PathValue("key")
	if strings.HasPrefix(ns, "messenger_") && s.bridges.near(clientIP(r)) {
		s.chatNotes.add(r, s.requestToken(r), nil)
	}
	p, err := s.principalFromRequest(r)
	if err != nil || (p.User == nil && p.DeviceID == "") {
		writeAPIError(w, http.StatusUnauthorized, "access token required", "OAuthException", 190)
		return
	}
	library := uploadNamespaces[ns]
	if strings.HasPrefix(p.Kind, "app") || (library && p.User == nil) {
		writeAPIError(w, http.StatusForbidden, "this token may not upload here", "OAuthException", 200)
		return
	}
	owner, user := p.DeviceID, ""
	if p.User != nil {
		owner, user = p.User.ID, p.User.ID
	}
	ctx := r.Context()
	h := sha256.Sum256([]byte(owner + "\x00" + ns + "\x00" + key))
	id := hex.EncodeToString(h[:])
	who := sha256.Sum256([]byte(owner))
	prefix := hex.EncodeToString(who[:8]) + "-"
	partial := filepath.Join(s.Blob.Root, "partial", prefix+id)

	// A finished upload answers with the same handle again.
	if done, err := s.Store.RecordByID(ctx, "upload_done", id); err == nil {
		size, _ := strconv.ParseInt(fmt.Sprint(done.Data["size"]), 10, 64)
		if r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, map[string]any{"offset": size, "duplicate": true})
			return
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
		writeJSON(w, http.StatusOK, done.Data["reply"])
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	var have int64
	if st, err := os.Stat(partial); err == nil {
		have = st.Size()
	}
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, map[string]any{"offset": have, "duplicate": false})
		return
	}

	total, err := strconv.ParseInt(header(r, "X-Entity-Length"), 10, 64)
	if err != nil || total <= 0 {
		writeAPIError(w, http.StatusBadRequest, "X-Entity-Length is required", "GraphMethodException", 100)
		return
	}
	if total > s.Cfg.MaxUploadBytes {
		writeAPIError(w, http.StatusRequestEntityTooLarge, "upload is too large", "GraphMethodException", 100)
		return
	}
	if !s.uploads.try(id) {
		writeAPIError(w, http.StatusConflict, "this upload is already in progress", "GraphMethodException", 100)
		return
	}
	defer s.uploads.release(id)
	if user != "" {
		if err := s.checkQuota(ctx, user, total); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if have == 0 {
		others, _ := filepath.Glob(filepath.Join(s.Blob.Root, "partial", prefix+"*"))
		if len(others) >= maxPartials {
			writeAPIError(w, http.StatusTooManyRequests, "too many unfinished uploads", "GraphMethodException", 4)
			return
		}
	}
	if err := os.MkdirAll(filepath.Dir(partial), 0o750); err != nil {
		s.fail(w, r, err)
		return
	}
	f, err := os.OpenFile(partial, os.O_CREATE|os.O_RDWR, 0o640)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil {
		have = st.Size() // the size read above may be older than the lock
	}
	offset, _ := strconv.ParseInt(header(r, "Offset"), 10, 64)
	if offset < 0 || offset > have {
		writeJSON(w, http.StatusRequestedRangeNotSatisfiable, map[string]any{"offset": have, "duplicate": false, "error": map[string]any{"message": "offset is past the received data", "type": "GraphMethodException", "code": 100}})
		return
	}
	if err := f.Truncate(offset); err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		s.fail(w, r, err)
		return
	}
	n, err := io.Copy(f, io.LimitReader(r.Body, total-offset+1))
	if offset+n > total {
		_ = f.Truncate(offset)
		writeAPIError(w, http.StatusBadRequest, "more data than announced", "GraphMethodException", 100)
		return
	}
	if err != nil || offset+n < total {
		// Keep what arrived; the client asks for the offset and continues.
		writeJSON(w, http.StatusOK, map[string]any{"offset": offset + n, "duplicate": false})
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		s.fail(w, r, err)
		return
	}
	// The bytes are here: finish even if the client hangs up now.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	defer cancel()
	meta := map[string]any{"namespace": ns, "name": clip(header(r, "X-Entity-Name"), 200), "mime": header(r, "X-Entity-Type")}
	for _, k := range []string{"source_item_key", "source_app_id", "source_package_name", "capture_timestamp", "device_id", "media_type", "stereoscopic_mode", "duration_ms"} {
		if v := header(r, k); v != "" {
			meta[k] = clip(v, 500)
		}
	}
	meta["is_for_sharing"] = parseBoolLoose(header(r, "is_for_sharing"))
	var rec store.Record
	if library {
		rec, err = s.saveMedia(ctx, user, "", f, s.assetMeta(ctx, user, meta))
	} else {
		rec, err = s.saveHandle(ctx, user, p.DeviceID, f, meta)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	mediaID := any(rec.ID)
	if n, err := strconv.ParseInt(rec.ID, 10, 64); err == nil && strings.HasPrefix(ns, "messenger_") {
		mediaID = n // the chat engine only takes a number
	}
	reply := map[string]any{"h": handlePrefix + rec.ID, "handle": handlePrefix + rec.ID, "media_id": mediaID, "upload_id": rec.ID}
	if strings.Contains(ns, "video") {
		reply["video_id"] = rec.ID
	}
	if _, err := s.Store.PutRecord(ctx, store.Record{ID: id, Kind: "upload_done", UserID: user, Subject: rec.ID, Data: map[string]any{"size": total, "reply": reply}}, handleTTL); err != nil {
		s.fail(w, r, err)
		return
	}
	_ = os.Remove(partial)
	writeJSON(w, http.StatusOK, reply)
}

// assetMeta fills gaps from the asset announced through GraphQL beforehand.
func (s *Server) assetMeta(ctx context.Context, user string, meta map[string]any) map[string]any {
	key := asStringAny(meta["source_item_key"])
	if key == "" {
		return meta
	}
	as, err := s.Store.Records(ctx, "media_asset", user, key, 1)
	if err != nil || len(as) == 0 {
		return meta
	}
	for _, k := range []string{"source_app_id", "source_package_name", "capture_timestamp", "device_id"} {
		if v, ok := as[0].Data[k]; ok && meta[k] == nil {
			meta[k] = v
		}
	}
	return meta
}

func (s *Server) saveHandle(ctx context.Context, user, device string, body io.Reader, meta map[string]any) (store.Record, error) {
	sha, size, rel, err := s.Blob.Save(body)
	if err != nil {
		return store.Record{}, err
	}
	meta["sha256"], meta["path"], meta["size"] = sha, rel, size
	rec, err := s.Store.PutRecord(ctx, store.Record{Kind: "upload", UserID: user, Subject: device, Status: "ACTIVE", Data: meta}, handleTTL)
	if err != nil {
		_ = s.Graph.ReleaseBlob(ctx, sha, rel)
	}
	return rec, err
}

// handleShareToApp: POST /oc_vr_to_app_share offers a captured file to the
// user's other devices. They read it from the media library.
func (s *Server) handleShareToApp(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	_ = r.ParseForm()
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	m, err := s.Store.RecordByID(r.Context(), "media", strings.TrimPrefix(header(r, "media_id"), handlePrefix))
	if err != nil || m.UserID != p.User.ID {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	m.Data["is_for_sharing"] = true
	if _, err := s.Store.PutRecord(r.Context(), m, 0); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "id": m.ID})
}

// ---------- cloud backups ----------

const backupsKept = 3 // per user, app, headset and type

var backupTypes = map[string]bool{"full": true, "key_value": true}

func (s *Server) handleBackupUpload(w http.ResponseWriter, r *http.Request, pathUser string) {
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	if pathUser != p.User.OculusID && pathUser != "me" {
		writeAPIError(w, http.StatusForbidden, "backups can only be written for the signed-in user", "OAuthException", 200)
		return
	}
	ctx, q := r.Context(), r.URL.Query()
	app, err := s.Store.AppByPackage(ctx, q.Get("package"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "this app is not in the catalog", "GraphMethodException", 100)
		return
	}
	typ := q.Get("backup_type")
	if !backupTypes[typ] {
		writeAPIError(w, http.StatusBadRequest, "backup_type must be full or key_value", "GraphMethodException", 100)
		return
	}
	if err := s.checkQuota(ctx, p.User.ID, r.ContentLength); err != nil {
		s.fail(w, r, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.Cfg.MaxUploadBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "multipart body required", "GraphMethodException", 100)
		return
	}
	var sha, rel string
	var size int64
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			writeAPIError(w, http.StatusBadRequest, "part 'file' is missing", "GraphMethodException", 100)
			return
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if part.FormName() != "file" {
			continue
		}
		if sha, size, rel, err = s.Blob.Save(part); err != nil {
			s.fail(w, r, err)
			return
		}
		break
	}
	meta := map[string]any{"backup_type": typ}
	for _, k := range []string{"file_name", "apk_version_code", "device_serial", "device_model", "checksum_b64", "signatures_b64"} {
		if v := q.Get(k); v != "" {
			meta[k] = clip(v, 16<<10)
		}
	}
	b, _ := json.Marshal(meta)
	err = s.checkQuota(ctx, p.User.ID, size)
	var bk store.CloudBackup
	if err == nil {
		bk, err = s.Store.CreateBackup(ctx, store.CloudBackup{UserID: p.User.ID, AppID: app.ID, Size: size, SHA256: sha, BlobPath: rel, Metadata: b})
	}
	if err != nil {
		_ = s.Graph.ReleaseBlob(ctx, sha, rel)
		s.fail(w, r, err)
		return
	}
	if err := s.trimBackups(ctx, bk, meta); err != nil {
		s.Log.Error("old backups not removed", "err", err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "id": bk.ID})
}

func (s *Server) trimBackups(ctx context.Context, latest store.CloudBackup, meta map[string]any) error {
	all, err := s.Store.ListBackups(ctx, latest.UserID)
	if err != nil {
		return err
	}
	n := 0
	for _, b := range all {
		m := parseMeta(b.Metadata)
		if b.AppID != latest.AppID || m["device_serial"] != meta["device_serial"] || m["backup_type"] != meta["backup_type"] {
			continue
		}
		if n++; n <= backupsKept {
			continue
		}
		if err := s.Store.DeleteBackup(ctx, b.UserID, b.ID); err != nil {
			return err
		}
		if err := s.Graph.ReleaseBlob(ctx, b.SHA256, b.BlobPath); err != nil {
			return err
		}
	}
	return nil
}

// ---------- bug reports ----------

const (
	bugFieldMax = 256 << 10
	bugMaxParts = 200
)

var handleRE = regexp.MustCompile(`^hz:[0-9A-Za-z_-]{1,64}$`)

func (s *Server) handleReportBug(w http.ResponseWriter, r *http.Request) {
	p, err := s.principalFromRequest(r)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "access token required", "OAuthException", 190)
		return
	}
	user := ""
	if p.User != nil {
		user = p.User.ID
	}
	ctx := r.Context()
	r.Body = http.MaxBytesReader(w, r.Body, min(s.Cfg.MaxUploadBytes, 1<<30))
	mr, err := r.MultipartReader()
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "multipart body required", "GraphMethodException", 100)
		return
	}
	rep, err := s.Store.PutRecord(ctx, store.Record{Kind: "bug_report", UserID: user, Subject: p.DeviceID, Status: "RECEIVING"}, 0)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	bad := func(err error) {
		s.fail(w, r, err)
		rep.Status = "INCOMPLETE"
		if _, err := s.Store.PutRecord(context.WithoutCancel(ctx), rep, handleTTL); err != nil {
			s.Log.Error("incomplete bug report not marked", "err", err)
		}
	}
	fields := map[string]any{}
	for i := 0; ; i++ {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || i >= bugMaxParts {
			bad(errors.Join(err, io.ErrUnexpectedEOF))
			return
		}
		name := clip(part.FormName(), 200)
		head, err := io.ReadAll(io.LimitReader(part, bugFieldMax))
		if err != nil {
			bad(err)
			return
		}
		small := len(head) < bugFieldMax
		meta := map[string]any{"field": name, "name": clip(part.FileName(), 200), "mime": part.Header.Get("Content-Type")}
		switch {
		case small && handleRE.Match(head):
			up, err := s.Store.RecordByID(ctx, "upload", strings.TrimPrefix(string(head), handlePrefix))
			if err != nil || up.UserID != user || up.Subject != p.DeviceID {
				fields[name] = "missing upload"
				continue
			}
			for _, k := range []string{"sha256", "path", "size", "mime"} {
				meta[k] = up.Data[k]
			}
		case small && part.FileName() == "":
			fields[name] = strings.ToValidUTF8(strings.ReplaceAll(string(head), "\x00", ""), "?")
			continue
		default:
			sha, size, rel, err := s.Blob.Save(io.MultiReader(strings.NewReader(string(head)), part))
			if err != nil {
				bad(err)
				return
			}
			meta["sha256"], meta["path"], meta["size"] = sha, rel, size
		}
		if _, err := s.Store.PutRecord(ctx, store.Record{Kind: "bug_file", UserID: user, Subject: rep.ID, Data: meta}, 0); err != nil {
			bad(err)
			return
		}
	}
	rep.Status, rep.Data = "RECEIVED", fields
	if _, err := s.Store.PutRecord(ctx, rep, 0); err != nil {
		bad(err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "is_retryable": false, "id": rep.ID})
}

func (s *Server) adminListBugReports(w http.ResponseWriter, r *http.Request) {
	rs, err := s.Store.Records(r.Context(), "bug_report", "", "", 200)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := []map[string]any{}
	for _, b := range rs {
		fs, err := s.Store.Records(r.Context(), "bug_file", "", b.ID, bugMaxParts)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		files := []map[string]any{}
		for _, f := range fs {
			files = append(files, map[string]any{"id": f.ID, "field": f.Data["field"], "name": f.Data["name"], "size": f.Data["size"], "url": s.PublicURL("/admin/v1/bug-files/" + f.ID)})
		}
		out = append(out, map[string]any{"id": b.ID, "user_id": b.UserID, "device_id": b.Subject, "status": b.Status, "created_at": b.CreatedAt, "fields": b.Data, "files": files})
	}
	writeJSON(w, http.StatusOK, map[string]any{"bug_reports": out})
}

func (s *Server) adminBugFile(w http.ResponseWriter, r *http.Request) {
	f, err := s.Store.RecordByID(r.Context(), "bug_file", r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name := asStringAny(f.Data["name"])
	if name == "" {
		name = asStringAny(f.Data["field"])
	}
	s.serveBlob(w, r, asStringAny(f.Data["path"]), name, "application/octet-stream", f.CreatedAt)
}

// ---------- housekeeping ----------

// RunJanitor removes expired data until ctx ends.
func (s *Server) RunJanitor(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		s.clean(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Server) clean(ctx context.Context) {
	records, err := s.Store.PurgeExpiredRecords(ctx)
	if err != nil {
		s.Log.Error("expired records not removed", "err", err)
	}
	sessions, err := s.Store.PurgeSessions(ctx)
	if err != nil {
		s.Log.Error("expired sessions not removed", "err", err)
	}
	files, err := s.Graph.CollectBlobs(ctx)
	if err != nil {
		s.Log.Error("unused files not removed", "err", err)
	}
	parts, _ := filepath.Glob(filepath.Join(s.Blob.Root, "partial", "*"))
	for _, p := range parts {
		if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) > partialMaxAge {
			_ = os.Remove(p)
		}
	}
	if records+sessions+int64(files) > 0 {
		s.Log.Info("housekeeping", "records", records, "sessions", sessions, "files", files)
	}
}
