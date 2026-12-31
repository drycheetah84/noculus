package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/quest-private/meta-backend/internal/graphapi"
	"github.com/quest-private/meta-backend/internal/store"
)

// Uploads from the website arrive in pieces, because proxies in front of the
// server (Cloudflare: 100 MB) refuse larger requests. A finished one is handed
// to the call that needs the file as ?upload={id}.

const (
	webChunkMax   = 32 << 20
	webUploadLife = 24 * time.Hour
	maxWebUploads = 16 // unfinished ones per account
)

var webUploadID = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

func (s *Server) webUploadPath(id string) string {
	return filepath.Join(s.Blob.Root, "partial", "web-"+id)
}

func (s *Server) webStartUpload(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	var req struct{ Size int64 }
	if err := readWeb(r, &req); err != nil {
		return nil, err
	}
	if req.Size <= 0 || req.Size > s.Cfg.MaxUploadBytes {
		return nil, graphapi.UserError("This file is too large for the server.")
	}
	open, err := s.Store.Records(r.Context(), "web_upload", u.ID, "", maxWebUploads)
	if err != nil {
		return nil, err
	}
	if len(open) >= maxWebUploads {
		return nil, graphapi.UserError("Too many uploads were left unfinished. Try again tomorrow.")
	}
	if err := s.checkQuota(r.Context(), u.ID, req.Size); err != nil {
		return nil, err
	}
	rec, err := s.Store.PutRecord(r.Context(), store.Record{Kind: "web_upload", UserID: u.ID, Data: map[string]any{"size": strconv.FormatInt(req.Size, 10)}}, webUploadLife)
	return map[string]any{"id": rec.ID, "chunk": webChunkMax}, err
}

func (s *Server) webUploadOf(ctx context.Context, u store.User, id string) (int64, error) {
	rec, err := s.Store.RecordByID(ctx, "web_upload", id)
	if err == nil && (rec.UserID != u.ID || !webUploadID.MatchString(id)) {
		err = store.ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(asStringAny(rec.Data["size"]), 10, 64)
}

// webUploadChunk writes one piece at ?offset=. Sending a piece again is fine.
func (s *Server) webUploadChunk(w http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	id := r.PathValue("id")
	size, err := s.webUploadOf(r.Context(), u, id)
	if err != nil {
		return nil, err
	}
	if !s.uploads.try(id) {
		return nil, store.ErrConflict
	}
	defer s.uploads.release(id)
	if err := os.MkdirAll(filepath.Join(s.Blob.Root, "partial"), 0o750); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(s.webUploadPath(id), os.O_CREATE|os.O_WRONLY, 0o640)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	at, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || at < 0 || at > st.Size() {
		return nil, graphapi.UserError("The upload got out of step. Start it again.")
	}
	if _, err := f.Seek(at, io.SeekStart); err != nil {
		return nil, err
	}
	n, err := io.Copy(f, io.LimitReader(http.MaxBytesReader(w, r.Body, webChunkMax), size-at))
	return map[string]any{"offset": at + n}, err
}

// webFile returns the file sent with a request: a finished upload or the body.
// done must be called once the file was used.
func (s *Server) webFile(w http.ResponseWriter, r *http.Request, u store.User) (body io.Reader, done func(), err error) {
	id := r.URL.Query().Get("upload")
	if id == "" {
		return http.MaxBytesReader(w, r.Body, s.Cfg.MaxUploadBytes), func() {}, nil
	}
	size, err := s.webUploadOf(r.Context(), u, id)
	if err != nil {
		return nil, nil, err
	}
	f, err := os.Open(s.webUploadPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, graphapi.UserError("The upload isn't complete.")
	}
	if err != nil {
		return nil, nil, err
	}
	if st, err := f.Stat(); err != nil || st.Size() != size {
		f.Close()
		return nil, nil, errors.Join(graphapi.UserError("The upload isn't complete."), err)
	}
	ctx := context.WithoutCancel(r.Context())
	return f, func() {
		f.Close()
		_ = os.Remove(s.webUploadPath(id))
		_, _ = s.Store.DeleteRecord(ctx, "web_upload", u.ID, id)
	}, nil
}

// webAddPhoto puts a picture or video into the user's library.
func (s *Server) webAddPhoto(w http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	if err := s.checkQuota(r.Context(), u.ID, r.ContentLength); err != nil {
		return nil, err
	}
	body, done, err := s.webFile(w, r, u)
	if err != nil {
		return nil, err
	}
	defer done()
	q := r.URL.Query()
	m, err := s.saveMedia(r.Context(), u.ID, "", body, map[string]any{"name": clip(q.Get("name"), 200), "mime": clip(q.Get("type"), 100)})
	if err != nil {
		return nil, err
	}
	return s.mediaJSON(r.Context(), m), nil
}
