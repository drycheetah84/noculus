package graphapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	pixels "image"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/quest-private/meta-backend/internal/store"
)

// Voice messages, pictures and other files in a chat. The headset uploads them
// first (records of kind "upload") and then sends a message with their IDs. A
// message keeps them in the place of its sticker, as "file:ID,ID".

const filesPrefix = "file:"

// ChatFile is a file in a message.
type ChatFile struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"` // audio, image, video or file
	URL    string `json:"url"`
	Mime   string `json:"mime"`
	Name   string `json:"name,omitempty"`
	size   int64
	millis int64
	w, h   int64
}

// keepFiles makes the sender's uploads last and returns what to store in the
// message, or "" if one of them isn't theirs.
func (x *exec) keepFiles(ids []string) string {
	if len(ids) == 0 || len(ids) > 20 {
		return ""
	}
	for _, id := range ids {
		r, err := x.s.Store.RecordByID(x.ctx, "upload", id)
		if !x.ok(err) || r.UserID != x.viewer.ID || !strings.HasPrefix(scalar(r.Data["namespace"]), "messenger_") {
			return ""
		}
		if scalar(r.Data["key"]) == "" { // whoever knows the address may see it
			b := make([]byte, 16)
			_, _ = rand.Read(b)
			r.Data["key"] = hex.EncodeToString(b)
			x.measure(r)
		}
		if _, err := x.s.Store.PutRecord(x.ctx, r, 0); err != nil {
			x.fail(err)
			return ""
		}
	}
	return filesPrefix + strings.Join(ids, ",")
}

// measure notes the size of a picture and the length of a recording.
func (x *exec) measure(r store.Record) {
	if x.s.Blob == nil {
		return
	}
	f, _, err := x.s.Blob.Open(scalar(r.Data["path"]))
	if err != nil {
		return
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 32<<20))
	if c, _, err := pixels.DecodeConfig(bytes.NewReader(b)); err == nil {
		r.Data["width"], r.Data["height"] = c.Width, c.Height
	}
	// MP4: the movie header has ticks per second and ticks.
	if i := bytes.LastIndex(b, []byte("mvhd")); i > 0 && len(b) >= i+36 {
		scale, ticks := uint64(binary.BigEndian.Uint32(b[i+16:])), uint64(binary.BigEndian.Uint32(b[i+20:]))
		if b[i+4] == 1 {
			scale, ticks = uint64(binary.BigEndian.Uint32(b[i+24:])), binary.BigEndian.Uint64(b[i+28:])
		}
		if scale > 0 && ticks < 1<<40 {
			r.Data["duration_ms"] = ticks * 1000 / scale
		}
	}
}

// ChatFiles lists the files of a message.
func (s *Service) ChatFiles(ctx context.Context, sticker string) []ChatFile {
	list, ok := strings.CutPrefix(sticker, filesPrefix)
	if !ok {
		return nil
	}
	var out []ChatFile
	for _, id := range strings.Split(list, ",") {
		r, err := s.Store.RecordByID(ctx, "upload", id)
		if err != nil {
			continue
		}
		num := func(k string) int64 { n, _ := strconv.ParseInt(scalar(r.Data[k]), 10, 64); return n }
		f := ChatFile{ID: id, Mime: scalar(r.Data["mime"]), Name: scalar(r.Data["name"]), size: num("size"), millis: num("duration_ms"), w: num("width"), h: num("height"),
			URL: s.PublicBaseURL + "/media/chat/" + url.PathEscape(id) + "/" + scalar(r.Data["key"])}
		switch scalar(r.Data["namespace"]) {
		case "messenger_audio":
			f.Kind = "audio"
		case "messenger_image", "messenger_gif":
			f.Kind = "image"
		case "messenger_video":
			f.Kind = "video"
		default:
			f.Kind = "file"
		}
		out = append(out, f)
	}
	return out
}

// OpenChatFile finds a file by its address.
func (s *Service) OpenChatFile(ctx context.Context, id, key string) (store.Record, error) {
	r, err := s.Store.RecordByID(ctx, "upload", id)
	if err == nil && (len(key) != 32 || subtle.ConstantTimeCompare([]byte(key), []byte(scalar(r.Data["key"]))) != 1) {
		err = store.ErrNotFound
	}
	return r, err
}

// inPlaceOfText says what a message without text is.
func (s *Service) inPlaceOfText(ctx context.Context, sticker string) string {
	fs := s.ChatFiles(ctx, sticker)
	if len(fs) == 0 {
		return "Sticker"
	}
	return map[string]string{"audio": "Voice message", "image": "Picture", "video": "Video", "file": "File"}[fs[0].Kind]
}
