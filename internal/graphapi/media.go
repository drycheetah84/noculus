package graphapi

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/store"
)

// The media library: photos and videos captured on the headset, files put on
// the private drive, and pictures used as profile photos. Each file is a
// record of kind "media"; its bytes are in the blob store.

const maxMediaList = 10000

func (x *exec) mediaObj(m store.Record) Obj {
	path := "/media/" + url.PathEscape(m.ID)
	num := func(k string) int64 {
		n, _ := strconv.ParseInt(scalar(m.Data[k]), 10, 64)
		return n
	}
	folder := m.Status == "FOLDER"
	mime, typ := scalar(m.Data["mime"]), ""
	typ = mediaType(mime, folder)
	taken := num("capture_timestamp")
	if taken == 0 {
		taken = unix(m.CreatedAt)
	}
	width, height := num("width"), num("height")
	aspect := 1.0
	if height > 0 && width > 0 {
		aspect = float64(width) / float64(height)
	}
	kind := scalar(m.Data["media_type"])
	if kind == "" && !folder {
		kind = "OTHER_VR_PHOTO"
		if typ == "VIDEO" {
			kind = "OTHER_VR_VIDEO"
		}
	}
	pkg := scalar(m.Data["source_package_name"])
	str := func(k string) any {
		if s := scalar(m.Data[k]); s != "" {
			return s
		}
		return nil
	}
	o := Obj{"__typename": "PHMediaItem", "id": m.ID, "external_file_id": m.ID, "date_created": unix(m.CreatedAt), "is_folder": folder, "mime_type": mime, "mime_type_description": mime, "name": scalar(m.Data["name"]),
		"size_in_bytes": num("size"), "server_file_size": num("size"), "type": typ, "media_type": typ, "media_typename": typ, "oculus_media_type": kind, "capture_source": "HEADSET",
		"duration_ms": num("duration_ms"), "duration_in_ms": num("duration_ms"), "height": height, "width": width, "aspect_ratio": aspect,
		"horizontal_field_of_view": nil, "stereoscopic_mode": str("stereoscopic_mode"), "is_uploaded": true, "source_item_key": scalar(m.Data["source_item_key"]), "datetime_taken": taken,
		"is_favorited": m.Data["favorited"] == true, "favorited_action_time": num("favorited_at"), "ttl_expiration_time": nil, "is_for_sharing": m.Data["is_for_sharing"] == true,
		"source_app_id": str("source_app_id"), "package_name": pkg, "source_device_id": str("device_id"), "horizon_media_id": nil, "horizon_world_id_string": nil, "horizon_world_name": nil, "spatialized_media_url": nil,
		"thumbnail_url": nil, "url": nil, "download_url": nil, "web_view_url": nil, "screen_size_media_url": nil}
	o["oculus_app_display_name"] = nil
	if pkg != "" {
		o["oculus_app_display_name"] = func() any {
			a, err := x.s.Store.AppByPackage(x.ctx, pkg)
			if !x.ok(err) || !x.visible(a) {
				return nil
			}
			return a.DisplayName
		}
	}
	if !folder {
		link := x.signed(path)
		o["url"], o["download_url"], o["web_view_url"], o["screen_size_media_url"] = link, link, link, link
		if scalar(m.Data["thumb_path"]) != "" {
			o["thumbnail_url"] = x.signed(path + "/thumbnail")
		} else if typ == "IMAGE" {
			o["thumbnail_url"] = link
		}
	}
	return o
}

func mediaType(mime string, folder bool) string {
	switch {
	case folder:
		return "FOLDER"
	case strings.HasPrefix(mime, "image/"):
		return "IMAGE"
	case strings.HasPrefix(mime, "video/"):
		return "VIDEO"
	}
	return "FILE"
}

const mediaLinkLife = 30 * 24 * time.Hour

// shareMedia makes a page at /media/link/{id} that shows the chosen files to
// anybody who has the address, for 30 days or until the owner removes it.
func (x *exec) shareMedia(u *store.User) any {
	ids := []string{}
	for _, id := range x.strs("media_ids") {
		if m, err := x.s.Store.RecordByID(x.ctx, "media", id); x.ok(err) && m.UserID == u.ID && m.Status != "FOLDER" && len(ids) < maxPage {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	r, err := x.s.Store.PutRecord(x.ctx, store.Record{ID: randomHex(16), Kind: "media_link", UserID: u.ID, Status: "ACTIVE", Data: map[string]any{"media_ids": ids}}, mediaLinkLife)
	if !x.ok(err) {
		return nil
	}
	return Obj{"link_sharing_id": r.ID, "link_sharing_url": x.s.link("/media/link/"+r.ID, nil)}
}

func (x *exec) media(u *store.User) []store.Record {
	rs, err := x.s.Store.Records(x.ctx, "media", u.ID, "", maxMediaList)
	x.fail(err)
	return rs
}

func (x *exec) ownMedia(keys ...string) (store.Record, bool) {
	m, err := x.s.Store.RecordByID(x.ctx, "media", x.str(keys...))
	return m, x.ok(err) && x.viewer != nil && m.UserID == x.viewer.ID
}

// mediaItems lists files newest first. Only the page asked for is built,
// since every item needs signed links.
func (x *exec) mediaItems(u *store.User) Obj {
	keys := x.strs("source_item_keys", "sourceItemKeys", "source_item_key")
	since := int64(x.integer(0, "server_updated_after"))
	rs := []store.Record{}
	for _, m := range x.media(u) {
		if m.Status == "FOLDER" || (len(keys) > 0 && !contains(keys, scalar(m.Data["source_item_key"]))) || (since > 0 && m.UpdatedAt.Unix() <= since) {
			continue
		}
		rs = append(rs, m)
	}
	stubs := make([]Obj, len(rs))
	for i := range rs {
		stubs[i] = Obj{"#": i}
	}
	c := x.page(stubs)
	nodes := c["nodes"].([]Obj)
	for i, n := range nodes {
		nodes[i] = x.mediaObj(rs[n["#"].(int)])
	}
	for i, e := range c["edges"].([]Obj) {
		e["node"], e["edges_node"] = nodes[i], nodes[i]
	}
	return c
}

func (x *exec) photosHub(u *store.User) Obj {
	items := func() any { return x.mediaItems(u) }
	return Obj{"id": cursorID("photos_hub", u.OculusID), "media_items": items, "filtered_media_items": items, "search_media_items": items,
		"pending_media_deletions": func() any {
			rs, err := x.s.Store.Records(x.ctx, "media_deletion", u.ID, "", maxPage)
			x.fail(err)
			devices, nulls, since := x.strs("source_device_ids"), x.boolean(true, "include_null_device_ids"), int64(x.integer(0, "created_after"))
			nodes := []Obj{}
			for _, r := range rs {
				d := scalar(r.Data["device_id"])
				if (d == "" && !nulls) || (d != "" && len(devices) > 0 && !contains(devices, d)) || r.CreatedAt.Unix() <= since {
					continue
				}
				nodes = append(nodes, Obj{"id": r.Subject, "creation_time": unix(r.CreatedAt), "source_item_key": scalar(r.Data["source_item_key"]), "source_device_id": d})
			}
			return x.page(nodes)
		}}
}

// DeleteMedia removes one of the user's files or an empty folder. The bytes
// are reclaimed later, once nothing else refers to them.
func (s *Service) DeleteMedia(ctx context.Context, user, id string) error {
	m, err := s.Store.RecordByID(ctx, "media", id)
	if err != nil {
		return err
	}
	if m.UserID != user {
		return store.ErrNotFound
	}
	if m.Status == "FOLDER" {
		in, err := s.Store.Records(ctx, "media", user, m.ID, 1)
		if err != nil {
			return err
		}
		if len(in) > 0 {
			return store.ErrConflict
		}
	}
	if ok, err := s.Store.DeleteRecord(ctx, "media", user, id); err != nil || !ok {
		if err == nil {
			err = store.ErrNotFound
		}
		return err
	}
	for _, k := range []string{"", "thumb_"} {
		if err := s.ReleaseBlob(ctx, scalar(m.Data[k+"sha256"]), scalar(m.Data[k+"path"])); err != nil {
			return err
		}
	}
	if key := scalar(m.Data["source_item_key"]); key != "" {
		_, err = s.Store.PutRecord(ctx, store.Record{ID: "del:" + m.ID, Kind: "media_deletion", UserID: user, Subject: m.ID, Data: map[string]any{"source_item_key": key, "device_id": scalar(m.Data["device_id"])}}, 90*24*time.Hour)
	}
	return err
}

// ReleaseBlob queues bytes for removal by the janitor.
func (s *Service) ReleaseBlob(ctx context.Context, sha, rel string) error {
	if sha == "" || rel == "" {
		return nil
	}
	_, err := s.Store.PutRecord(ctx, store.Record{ID: "release:" + sha, Kind: "blob_release", Subject: sha, Data: map[string]any{"path": rel}}, 0)
	return err
}

// CollectBlobs deletes released files that nothing refers to any more.
func (s *Service) CollectBlobs(ctx context.Context) (removed int, err error) {
	if s.Blob == nil {
		return 0, nil
	}
	rs, err := s.Store.Records(ctx, "blob_release", "", "", 1000)
	if err != nil {
		return 0, err
	}
	for _, r := range rs {
		used, err := s.Store.BlobInUse(ctx, r.Subject)
		if err != nil {
			return removed, err
		}
		if !used {
			// Files stored within the last hour may be about to get a new owner.
			ok, err := s.Blob.RemoveIdle(scalar(r.Data["path"]), time.Hour)
			if err != nil {
				return removed, err
			}
			if !ok {
				continue
			}
			removed++
		}
		if _, err := s.Store.TakeRecord(ctx, "blob_release", r.ID); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

// publish makes one of the viewer's pictures readable by everybody.
func (x *exec) publish(id string) string {
	m, err := x.s.Store.RecordByID(x.ctx, "media", id)
	if !x.ok(err) || x.viewer == nil || m.UserID != x.viewer.ID || !strings.HasPrefix(scalar(m.Data["mime"]), "image/") {
		return ""
	}
	if m.Data["public"] != true {
		m.Data["public"] = true
		if _, err := x.s.Store.PutRecord(x.ctx, m, 0); !x.ok(err) {
			return ""
		}
	}
	return x.s.PublicBaseURL + "/media/" + url.PathEscape(m.ID)
}

func (x *exec) mediaAsset(u *store.User, video bool) any {
	key := x.str("source_item_key")
	if key == "" {
		return x.unresolved("source_item_key")
	}
	meta := map[string]any{"video": video}
	for _, k := range []string{"source_item_key", "usecase", "capture_timestamp", "source_app_id", "source_package_name", "device_id"} {
		if v := x.str(k); v != "" {
			meta[k] = clip(v, 500)
		}
	}
	r, err := x.s.Store.PutRecord(x.ctx, store.Record{ID: "asset:" + u.ID + ":" + hashText(key), Kind: "media_asset", UserID: u.ID, Subject: clip(key, 500), Data: meta}, 7*24*time.Hour)
	if !x.ok(err) {
		return nil
	}
	done := false
	for _, m := range x.media(u) {
		done = done || scalar(m.Data["source_item_key"]) == key
	}
	id := hashNumber(r.ID)
	return Obj{"photo_asset_id": id, "video_asset_id": id, "xpv_asset_id": id, "uploaded": done, "is_final": done}
}

func (x *exec) favoriteMedia(u *store.User) any {
	keys, on := x.strs("source_item_keys", "source_item_key"), x.boolean(true, "is_favorited")
	out := []Obj{}
	for _, m := range x.media(u) {
		if !contains(keys, scalar(m.Data["source_item_key"])) {
			continue
		}
		m.Data["favorited"], m.Data["favorited_at"] = on, time.Now().Unix()
		m, err := x.s.Store.PutRecord(x.ctx, m, 0)
		if !x.ok(err) {
			return nil
		}
		out = append(out, x.mediaObj(m))
	}
	return Obj{"media_items": out, "success": len(out) > 0}
}

var mediaRoots = map[string]rootFunc{
	"photos_hub_enable_quest_media_link_sharing": authed(func(x *exec, u *store.User) any { return x.shareMedia(u) }),
	"photos_hub_remove_quest_media_link_sharing": authed(func(x *exec, u *store.User) any {
		id := x.str("link_sharing_id")
		_, err := x.s.Store.DeleteRecord(x.ctx, "media_link", u.ID, id)
		x.fail(err)
		return Obj{"id": id}
	}),
	"xfb_ph_oculus_gallery_sync_subscribe": noService, // the gallery also reloads on its own
	"photos_hub_delete_media": authed(func(x *exec, u *store.User) any {
		out := []Obj{}
		for _, id := range x.strs("media_ids", "media_id") {
			if x.ok(x.s.DeleteMedia(x.ctx, u.ID, id)) {
				out = append(out, Obj{"id": id})
			}
		}
		return out
	}),
	"photos_hub_create_photo_asset_ents": authed(func(x *exec, u *store.User) any { return x.mediaAsset(u, false) }),
	"photos_hub_create_video_asset_ents": authed(func(x *exec, u *store.User) any { return x.mediaAsset(u, true) }),
	"photos_hub_favorite_media":          authed(func(x *exec, u *store.User) any { return x.favoriteMedia(u) }),
	// Turning photos into 3D is a Meta cloud service.
	"multifetch__PHOculusUserPhoto": authed(func(x *exec, u *store.User) any {
		out := []Obj{}
		for _, id := range x.strs("media_item_ids") {
			out = append(out, Obj{"node": Obj{"id": id, "spatialized_media_url": nil}})
		}
		return out
	}),
}
