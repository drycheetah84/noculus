package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"html/template"
	"image"
	"image/color"
	_ "image/gif" // registers the decoder
	"image/jpeg"
	"image/png"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"syscall"

	"github.com/quest-private/meta-backend/internal/auth"
	"github.com/quest-private/meta-backend/internal/store"
)

// Media files: see internal/graphapi/media.go for the library itself.

const (
	maxPixels = 64 << 20 // larger pictures are stored without a thumbnail
	thumbSize = 240
)

var (
	errQuota = errors.New("storage quota exceeded")
	errFull  = errors.New("The server is out of space.")
)

const keepFree = 5 << 30 // bytes of the disk that uploads leave free

// checkDisk refuses an upload that would fill the disk, which the server
// shares with its database.
func (s *Server) checkDisk(n int64) error {
	var fs syscall.Statfs_t
	if s.Cfg.DataDir == "" || syscall.Statfs(s.Cfg.DataDir, &fs) != nil {
		return nil
	}
	if int64(fs.Bavail)*int64(fs.Bsize)-max(n, 0) < keepFree {
		return errFull
	}
	return nil
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// authed resolves the caller and requires a user. personal additionally
// refuses tokens that were handed to an application or to a headset.
func (s *Server) authed(w http.ResponseWriter, r *http.Request, personal bool) *auth.Principal {
	p, err := s.principalFromRequest(r)
	if err != nil || p.User == nil || (personal && p.Delegated()) {
		writeAPIError(w, http.StatusUnauthorized, "user access token required", "OAuthException", 190)
		return nil
	}
	return p
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var tooBig *http.MaxBytesError
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeAPIError(w, http.StatusNotFound, "not found", "NotFound", 404)
	case errors.Is(err, store.ErrConflict):
		writeAPIError(w, http.StatusConflict, "conflict", "Conflict", 409)
	case errors.Is(err, errQuota), errors.Is(err, errFull):
		writeAPIError(w, http.StatusInsufficientStorage, err.Error(), "QuotaExceeded", 507)
	case errors.As(err, &tooBig):
		writeAPIError(w, http.StatusRequestEntityTooLarge, "upload is too large", "BadRequest", 413)
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, context.Canceled):
		writeAPIError(w, http.StatusBadRequest, "incomplete request", "BadRequest", 400)
	default:
		s.Log.Error("request failed", "path", r.URL.Path, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal server error", "ServerError", 2)
	}
}

// checkQuota refuses an upload of n bytes (0 if unknown) that would exceed
// what one account may store.
func (s *Server) checkQuota(ctx context.Context, user string, n int64) error {
	if err := s.checkDisk(n); err != nil {
		return err
	}
	if s.Cfg.UserQuotaBytes <= 0 {
		return nil
	}
	used, err := s.Store.UsedBytes(ctx, user)
	if err != nil {
		return err
	}
	if used+max(n, 0) > s.Cfg.UserQuotaBytes {
		return errQuota
	}
	return nil
}

// saveMedia stores a file and adds it to the user's library.
func (s *Server) saveMedia(ctx context.Context, user, folder string, body io.Reader, meta map[string]any) (store.Record, error) {
	br := bufio.NewReaderSize(body, 512)
	head, err := br.Peek(512)
	if err != nil && !errors.Is(err, io.EOF) {
		return store.Record{}, err
	}
	// Trust what the bytes look like over what the client claims, except for
	// video containers the sniffer does not know.
	typ, _, _ := mime.ParseMediaType(http.DetectContentType(head))
	claimed, _, _ := mime.ParseMediaType(asStringAny(meta["mime"]))
	if typ == "application/octet-stream" && (strings.HasPrefix(claimed, "video/") || strings.HasPrefix(claimed, "audio/")) {
		typ = claimed
	}
	sha, size, rel, err := s.Blob.Save(br)
	if err != nil {
		return store.Record{}, err
	}
	discard := func(err error) (store.Record, error) {
		if e := s.Graph.ReleaseBlob(ctx, sha, rel); e != nil {
			s.Log.Error("blob not released", "err", e)
		}
		return store.Record{}, err
	}
	if size == 0 {
		return discard(io.ErrUnexpectedEOF)
	}
	if err := s.checkQuota(ctx, user, size); err != nil {
		return discard(err)
	}
	meta["mime"], meta["size"], meta["sha256"], meta["path"] = typ, size, sha, rel
	if strings.HasPrefix(typ, "image/") {
		if err := s.describeImage(rel, meta); err != nil {
			s.Log.Debug("no thumbnail", "err", err)
		}
	}
	m, err := s.Store.PutRecord(ctx, store.Record{Kind: "media", UserID: user, Subject: folder, Status: "ACTIVE", Data: meta}, 0)
	if err != nil {
		return discard(err)
	}
	return m, nil
}

func (s *Server) describeImage(rel string, meta map[string]any) error {
	f, _, err := s.Blob.Open(rel)
	if err != nil {
		return err
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return err
	}
	meta["width"], meta["height"] = cfg.Width, cfg.Height
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return errors.New("unsupported picture size")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return err
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, shrink(img, thumbSize), &jpeg.Options{Quality: 80}); err != nil {
		return err
	}
	sha, _, path, err := s.Blob.SaveBytes(b.Bytes())
	if err != nil {
		return err
	}
	meta["thumb_sha256"], meta["thumb_path"] = sha, path
	return nil
}

// shrink scales so that the longer side is at most size, averaging a few
// samples per output pixel.
func shrink(src image.Image, size int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= size && h <= size {
		return src
	}
	nw, nh := size, max(1, h*size/w)
	if h > w {
		nw, nh = max(1, w*size/h), size
	}
	const n = 4
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		for x := 0; x < nw; x++ {
			var r, g, bl, a uint32
			for i := 0; i < n*n; i++ {
				sx := b.Min.X + (x*n+i%n)*w/(nw*n)
				sy := b.Min.Y + (y*n+i/n)*h/(nh*n)
				cr, cg, cb, ca := src.At(sx, sy).RGBA()
				r, g, bl, a = r+cr>>8, g+cg>>8, bl+cb>>8, a+ca>>8
			}
			dst.SetRGBA(x, y, color.RGBA{uint8(r / (n * n)), uint8(g / (n * n)), uint8(bl / (n * n)), uint8(a / (n * n))})
		}
	}
	return dst
}

func (s *Server) mediaJSON(ctx context.Context, m store.Record) map[string]any {
	out := map[string]any{"id": m.ID, "name": m.Data["name"], "mime_type": m.Data["mime"], "size": m.Data["size"], "folder": m.Subject, "is_folder": m.Status == "FOLDER",
		"width": m.Data["width"], "height": m.Data["height"], "source_item_key": m.Data["source_item_key"], "created_at": m.CreatedAt, "url": nil, "thumbnail_url": nil}
	if m.Status == "FOLDER" {
		return out
	}
	if u, err := s.Graph.SignedURL(ctx, "/media/"+m.ID); err == nil {
		out["url"] = u
	}
	if asStringAny(m.Data["thumb_path"]) != "" {
		if u, err := s.Graph.SignedURL(ctx, "/media/"+m.ID+"/thumbnail"); err == nil {
			out["thumbnail_url"] = u
		}
	}
	return out
}

// handleMediaUpload: POST /api/v1/me/media?name=&folder= with the file as body
// or as a multipart part.
func (s *Server) handleMediaUpload(w http.ResponseWriter, r *http.Request) {
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	ctx := r.Context()
	if err := s.checkQuota(ctx, p.User.ID, r.ContentLength); err != nil {
		s.fail(w, r, err)
		return
	}
	folder := r.URL.Query().Get("folder")
	if folder != "" {
		f, err := s.Store.RecordByID(ctx, "media", folder)
		if err != nil || f.UserID != p.User.ID || f.Status != "FOLDER" {
			writeAPIError(w, http.StatusBadRequest, "folder does not exist", "BadRequest", 400)
			return
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.Cfg.MaxUploadBytes)
	body, name, typ := io.Reader(r.Body), r.URL.Query().Get("name"), r.Header.Get("Content-Type")
	if strings.HasPrefix(typ, "multipart/form-data") {
		mr, err := r.MultipartReader()
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid multipart body", "BadRequest", 400)
			return
		}
		for {
			part, err := mr.NextPart()
			if err != nil {
				writeAPIError(w, http.StatusBadRequest, "multipart body has no file", "BadRequest", 400)
				return
			}
			if part.FileName() != "" {
				body, typ = part, part.Header.Get("Content-Type")
				if name == "" {
					name = part.FileName()
				}
				break
			}
		}
	}
	m, err := s.saveMedia(ctx, p.User.ID, folder, body, map[string]any{"name": clip(name, 200), "mime": typ, "source_item_key": clip(r.URL.Query().Get("source_item_key"), 500)})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, s.mediaJSON(ctx, m))
}

func (s *Server) handleMediaList(w http.ResponseWriter, r *http.Request) {
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	rs, err := s.Store.Records(r.Context(), "media", p.User.ID, r.URL.Query().Get("folder"), 1000)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := []map[string]any{}
	for _, m := range rs {
		out = append(out, s.mediaJSON(r.Context(), m))
	}
	used, err := s.Store.UsedBytes(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"media": out, "used_bytes": used, "quota_bytes": s.Cfg.UserQuotaBytes})
}

func (s *Server) handleMediaDelete(w http.ResponseWriter, r *http.Request) {
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	if err := s.Graph.DeleteMedia(r.Context(), p.User.ID, r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// handleMedia serves /media/{id}, /media/{id}/thumbnail, /media/shared/{id}
// and /media/avatar/{user}.
func (s *Server) handleMedia(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/media/"), "/")
	allowed := false
	switch {
	case id == "avatar":
		serveAvatar(w, rest)
		return
	case id == "link":
		s.handleMediaLink(w, r, rest)
		return
	case id == "shared":
		sh, err := s.Store.RecordByID(ctx, "media_share", rest)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		id, rest, allowed = sh.Subject, "", true
	}
	m, err := s.Store.RecordByID(ctx, "media", id)
	if err != nil || m.Status == "FOLDER" || (rest != "" && rest != "thumbnail") {
		writeAPIError(w, http.StatusNotFound, "not found", "NotFound", 404)
		return
	}
	public := m.Data["public"] == true
	allowed = allowed || public || s.Graph.VerifySigned(ctx, r.URL.Path, r.URL.Query())
	if !allowed {
		p, err := s.principalFromRequest(r)
		allowed = err == nil && p.User != nil && p.User.ID == m.UserID && !p.Delegated()
	}
	if !allowed {
		writeAPIError(w, http.StatusForbidden, "this link has expired or is not valid", "Forbidden", 403)
		return
	}
	path, typ := asStringAny(m.Data["path"]), asStringAny(m.Data["mime"])
	if rest == "thumbnail" {
		path, typ = asStringAny(m.Data["thumb_path"]), "image/jpeg"
	}
	name := asStringAny(m.Data["name"])
	if strings.HasPrefix(typ, "video/") || strings.HasPrefix(typ, "audio/") || (strings.HasPrefix(typ, "image/") && !strings.Contains(typ, "svg")) {
		name = "" // shown in place; everything else is only offered as a download
	} else if name == "" {
		name = m.ID
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	s.serveBlob(w, r, path, name, typ, m.CreatedAt)
}

var mediaLinkPage = template.Must(template.New("link").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Shared from a headset</title><style>body{margin:0;padding:16px;background:#111;color:#eee;font:16px system-ui,sans-serif}h1{font-size:20px}
main{display:grid;gap:16px;grid-template-columns:repeat(auto-fit,minmax(min(100%,320px),1fr))}img,video{width:100%;border-radius:8px}</style>
<h1>Shared from a headset</h1><main>{{range .}}{{if .Video}}<video controls preload="metadata" src="{{.URL}}"></video>{{else}}<a href="{{.URL}}"><img alt="Shared picture" loading="lazy" src="{{.URL}}"></a>{{end}}{{end}}</main></html>`))

// handleMediaLink shows the files of one link made in the headset's gallery.
func (s *Server) handleMediaLink(w http.ResponseWriter, r *http.Request, id string) {
	ctx := r.Context()
	link, err := s.Store.RecordByID(ctx, "media_link", id)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "this link has expired or was removed", "NotFound", 404)
		return
	}
	type item struct {
		URL   string
		Video bool
	}
	items := []item{}
	ids, _ := link.Data["media_ids"].([]any)
	for _, v := range ids {
		m, err := s.Store.RecordByID(ctx, "media", asStringAny(v))
		if err != nil || m.UserID != link.UserID {
			continue // deleted since
		}
		u, err := s.Graph.SignedURL(ctx, "/media/"+url.PathEscape(m.ID))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		items = append(items, item{u, strings.HasPrefix(asStringAny(m.Data["mime"]), "video/")})
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src http: https:; media-src http: https:")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "private, no-store")
	_ = mediaLinkPage.Execute(w, items)
}

// serveAvatar draws a plain head-and-shoulders picture whose colour depends
// on the user, for people without a profile photo.
func serveAvatar(w http.ResponseWriter, user string) {
	h := fnv.New32a()
	_, _ = h.Write([]byte(user))
	palette := []color.RGBA{{0x3b, 0x5b, 0xdb, 255}, {0x0b, 0x7a, 0x75, 255}, {0x9c, 0x36, 0xb5, 255}, {0xc9, 0x2a, 0x2a, 255}, {0xe6, 0x77, 0x00, 255}, {0x2b, 0x8a, 0x3e, 255}, {0x5f, 0x3d, 0xc4, 255}}
	const n = 256
	img := image.NewPaletted(image.Rect(0, 0, n, n), color.Palette{palette[h.Sum32()%uint32(len(palette))], color.RGBA{0xf1, 0xf3, 0xf5, 255}})
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			dx, head, body := x-n/2, y-100, y-250
			if dx*dx+head*head < 48*48 || dx*dx*100/85+body*body < 84*84 {
				img.SetColorIndex(x, y, 1)
			}
		}
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=604800")
	_ = png.Encode(w, img)
}

// handleAvatarMetadata: POST /user_update_avatar_metadata (multipart
// avatar_image, avatar_metadata) sets the rendered avatar as profile picture.
func (s *Server) handleAvatarMetadata(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid multipart body", "GraphMethodException", 100)
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	ctx := r.Context()
	if v := r.FormValue("avatar_metadata"); v != "" {
		if err := s.Store.SetUserState(ctx, p.User.ID, "avatar_metadata", clip(v, 64<<10)); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	f, h, err := r.FormFile("avatar_image")
	if err != nil {
		if r.FormValue("avatar_metadata") == "" {
			writeAPIError(w, http.StatusBadRequest, "avatar_image or avatar_metadata is required", "GraphMethodException", 100)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"success": true})
		return
	}
	defer f.Close()
	m, err := s.saveMedia(ctx, p.User.ID, "", f, map[string]any{"name": clip(h.Filename, 200), "public": true})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !strings.HasPrefix(asStringAny(m.Data["mime"]), "image/") {
		_ = s.Graph.DeleteMedia(ctx, p.User.ID, m.ID)
		writeAPIError(w, http.StatusBadRequest, "avatar_image is not a picture", "GraphMethodException", 100)
		return
	}
	uri := s.PublicURL("/media/" + m.ID)
	if err := s.Store.SetUserState(ctx, p.User.ID, "photo_uri", uri); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "id": m.ID, "uri": uri})
}

func parseMeta(raw json.RawMessage) map[string]any {
	m := map[string]any{}
	_ = json.Unmarshal(raw, &m)
	return m
}
