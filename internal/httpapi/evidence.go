package httpapi

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/store"
)

// Video evidence for abuse reports (com.oculus.integrity) arrives in chunks;
// pictures attached to feedback come through /upload_image.

const (
	videoChunkMax    = 4 << 20
	videoSessionLife = 24 * time.Hour
	evidenceKept     = 50 // videos per reporter
	crashLogMax      = 256 << 10
	crashLogLife     = 30 * 24 * time.Hour
)

// multipartUser reads the form before the token: this client sends the token as a field.
func (s *Server) multipartUser(w http.ResponseWriter, r *http.Request, limit int64) *store.User {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := r.ParseMultipartForm(8 << 20); err != nil && err != http.ErrNotMultipart {
		s.fail(w, r, err)
		return nil
	}
	if r.Header.Get("Authorization") == "" && formOrJSON(r, "access_token") != "" {
		r.Header.Set("Authorization", "Bearer "+formOrJSON(r, "access_token"))
	}
	p := s.authed(w, r, true)
	if p == nil {
		return nil
	}
	return p.User
}

func (s *Server) evidencePath(id string) string {
	return filepath.Join(s.Blob.Root, "partial", "evidence-"+hexHash(id))
}

func (s *Server) handleVideoStart(w http.ResponseWriter, r *http.Request) {
	u := s.multipartUser(w, r, 1<<16)
	if u == nil {
		return
	}
	size, err := strconv.ParseInt(formOrJSON(r, "file_size"), 10, 64)
	if err != nil || size <= 0 || size > s.Cfg.MaxUploadBytes {
		writeAPIError(w, http.StatusBadRequest, "file_size is missing or too large", "GraphMethodException", 100)
		return
	}
	open, err := s.Store.Records(r.Context(), "video_upload", u.ID, "", maxPartials)
	if err == nil && len(open) >= maxPartials {
		writeAPIError(w, http.StatusTooManyRequests, "too many unfinished uploads", "GraphMethodException", 4)
		return
	}
	if err == nil {
		err = s.checkQuota(r.Context(), u.ID, size)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	chunk, _ := strconv.Atoi(formOrJSON(r, "chunk_size"))
	if chunk <= 0 || chunk > videoChunkMax {
		chunk = 2000000
	}
	rec, err := s.Store.PutRecord(r.Context(), store.Record{Kind: "video_upload", UserID: u.ID, Status: "OPEN",
		Data: map[string]any{"size": strconv.FormatInt(size, 10), "name": clip(formOrJSON(r, "file_name"), 200), "mime": clip(formOrJSON(r, "mime_type"), 100)}}, videoSessionLife)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"upload_session_id": rec.ID, "chunk_size": chunk})
}

// videoSession finds an unfinished upload of this user and its announced size.
func (s *Server) videoSession(w http.ResponseWriter, r *http.Request, u *store.User) (store.Record, int64, bool) {
	rec, err := s.Store.RecordByID(r.Context(), "video_upload", formOrJSON(r, "upload_session_id"))
	if err == nil && rec.UserID != u.ID {
		err = store.ErrNotFound
	}
	if err != nil {
		s.fail(w, r, err)
		return rec, 0, false
	}
	size, _ := strconv.ParseInt(asStringAny(rec.Data["size"]), 10, 64)
	return rec, size, true
}

func (s *Server) handleVideoTransfer(w http.ResponseWriter, r *http.Request) {
	u := s.multipartUser(w, r, videoChunkMax+1<<20)
	if u == nil {
		return
	}
	rec, size, ok := s.videoSession(w, r, u)
	if !ok {
		return
	}
	offset, err := strconv.ParseInt(formOrJSON(r, "start_offset"), 10, 64)
	part, _, perr := r.FormFile("chunk")
	if err != nil || perr != nil || offset < 0 {
		writeAPIError(w, http.StatusBadRequest, "start_offset and chunk are required", "GraphMethodException", 100)
		return
	}
	defer part.Close()
	if !s.uploads.try(rec.ID) {
		writeAPIError(w, http.StatusConflict, "this upload is already in progress", "GraphMethodException", 100)
		return
	}
	defer s.uploads.release(rec.ID)
	path := s.evidencePath(rec.ID)
	if err = os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		s.fail(w, r, err)
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o640)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	n, err := part.Seek(0, io.SeekEnd)
	if err == nil {
		_, err = part.Seek(0, io.SeekStart)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if offset > st.Size() || offset+n > size {
		writeAPIError(w, http.StatusBadRequest, "chunk is outside the announced file", "GraphMethodException", 100)
		return
	}
	if _, err = io.Copy(io.NewOffsetWriter(f, offset), part); err != nil { // a retry overwrites the same range
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) handleVideoSubmit(w http.ResponseWriter, r *http.Request) {
	u := s.multipartUser(w, r, 1<<16)
	if u == nil {
		return
	}
	rec, size, ok := s.videoSession(w, r, u)
	if !ok {
		return
	}
	if !s.uploads.try(rec.ID) {
		writeAPIError(w, http.StatusConflict, "this upload is already in progress", "GraphMethodException", 100)
		return
	}
	defer s.uploads.release(rec.ID)
	path := s.evidencePath(rec.ID)
	f, err := os.Open(path)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "no data received", "GraphMethodException", 100)
		return
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || st.Size() != size {
		writeAPIError(w, http.StatusBadRequest, "the upload is incomplete", "GraphMethodException", 100)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Minute)
	defer cancel()
	if old, err := s.Store.Records(ctx, "report_video", u.ID, "", evidenceKept); err != nil || len(old) >= evidenceKept {
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeAPIError(w, http.StatusTooManyRequests, "too many report videos", "GraphMethodException", 4)
		return
	}
	sha, n, rel, err := s.Blob.Save(f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Evidence is for moderators only; "encrypted" videos are kept as they came.
	out, err := s.Store.PutRecord(ctx, store.Record{Kind: "report_video", UserID: u.ID, Subject: clip(formOrJSON(r, "target_object_id"), 200), Status: "RECEIVED",
		Data: map[string]any{"sha256": sha, "path": rel, "size": n, "mime": rec.Data["mime"], "name": rec.Data["name"], "video_type": clip(formOrJSON(r, "video_type"), 60)}}, 0)
	if err != nil {
		_ = s.Graph.ReleaseBlob(ctx, sha, rel)
		s.fail(w, r, err)
		return
	}
	if _, err := s.Store.DeleteRecord(ctx, "video_upload", u.ID, rec.ID); err != nil {
		s.Log.Error("finished upload not removed", "err", err)
	}
	_ = os.Remove(path)
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "job_id": out.ID})
}

// handleUploadImage stores a picture and returns its id (Store feedback).
func (s *Server) handleUploadImage(w http.ResponseWriter, r *http.Request) {
	u := s.multipartUser(w, r, 32<<20)
	if u == nil {
		return
	}
	f, head, err := r.FormFile("file")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "file is required", "GraphMethodException", 100)
		return
	}
	defer f.Close()
	if err = s.checkQuota(r.Context(), u.ID, head.Size); err != nil {
		s.fail(w, r, err)
		return
	}
	rec, err := s.saveHandle(r.Context(), u.ID, "", f, map[string]any{"name": clip(head.Filename, 200), "mime": clip(head.Header.Get("Content-Type"), 100), "asset_type": clip(formOrJSON(r, "asset_type"), 100)})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": rec.ID, "success": true})
}

// handleCrashLog keeps what crash reporters send without an account.
func (s *Server) handleCrashLog(w http.ResponseWriter, r *http.Request) {
	key := "crash|" + clientIP(r)
	if !s.codes.Allow(key) { // the client drops the report either way
		writeJSON(w, http.StatusOK, map[string]any{"success": true})
		return
	}
	s.codes.Fail(key)
	b, err := io.ReadAll(io.LimitReader(r.Body, crashLogMax))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	text := strings.ToValidUTF8(strings.ReplaceAll(string(b), "\x00", ""), "?")
	if _, err := s.Store.PutRecord(r.Context(), store.Record{Kind: "crash_log", Subject: clip(r.PathValue("app"), 100), Data: map[string]any{"content_type": clip(r.Header.Get("Content-Type"), 200), "body": text}}, crashLogLife); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}
