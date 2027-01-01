package graphapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/msys"
	"github.com/quest-private/meta-backend/internal/store"
)

// The headset's own chat screen shows a database on the headset. Its engine
// sends "tasks" (open this chat, send this message, this was read) and expects
// a program that brings the database up to date and removes the tasks.
//
// Meta tells the engine about new messages over MQTT. Here each answer leaves
// one more task behind, in a queue of its own, which the server answers when
// something happened.

// ChatTask is one request of the engine.
type ChatTask struct {
	ID      string `json:"task_id"`
	Label   string `json:"label"`
	Payload string `json:"payload"`
	Queue   string `json:"queue_name"`
}

const (
	taskMarkRead  = "21"
	taskSend      = "46"
	taskThread    = "209"
	taskMessages  = "228"
	taskThreads   = "145"
	chatWaitQueue = "noculus_wait"
	chatWaitTime  = 10 * time.Second // the headset gives up before 25
	chatShown     = 200              // messages of an open chat
)

// Values of the engine's own tables.
const (
	fromServer     = 80 // authority_level; 20 and 40 are guesses of the client
	statusReceived = 2
	statusFailed   = 4
)

// ChatProblem is a request that can't be understood.
var ChatProblem = errors.New("not a request of the chat engine")

type chatSync struct {
	*exec
	p     msys.Program
	known map[string]bool // people already in the program
}

type taskPayload struct {
	ThreadID  json.Number   `json:"thread_id"`
	ThreadKey json.Number   `json:"thread_key"`
	ThreadFB  json.Number   `json:"thread_fbid"`
	OTID      json.Number   `json:"otid"`
	Text      string        `json:"text"`
	SendType  int           `json:"send_type"`
	Sticker   json.Number   `json:"sticker_id"`
	Files     []json.Number `json:"attachment_fbids"`
	ReadUntil json.Number   `json:"last_read_watermark_ts"`
	Wait      *struct {
		Last int64  `json:"last"`
		Rest string `json:"rest"`
	} `json:"noculus_wait"`
}

// SyncChats does the tasks and returns the program for the engine.
func (s *Service) SyncChats(ctx context.Context, u store.User, tasks []ChatTask) ([]byte, error) {
	if len(tasks) == 0 || len(tasks) > 200 {
		return nil, ChatProblem
	}
	x := &chatSync{exec: s.webExec(ctx, u), known: map[string]bool{}}
	var since int64
	open := map[string]string{} // chat to its key on the headset
	for _, t := range tasks {
		id, err := strconv.ParseInt(t.ID, 10, 64)
		if err != nil {
			return nil, ChatProblem
		}
		var in taskPayload
		if t.Payload != "" {
			if err := json.Unmarshal([]byte(t.Payload), &in); err != nil {
				return nil, fmt.Errorf("%w: %v", ChatProblem, err)
			}
		}
		key := firstNonEmpty(in.ThreadID.String(), in.ThreadKey.String(), in.ThreadFB.String())
		switch {
		case in.Wait != nil:
			since = in.Wait.Last
			if err := s.waitForChats(ctx, u, in.Wait.Last, in.Wait.Rest); err != nil {
				return nil, err
			}
		case t.Label == taskSend:
			g, err := x.say(key, in)
			if err != nil {
				return nil, err
			}
			if g == "" {
				x.p.Exec(`UPDATE messages SET send_status=?, send_status_v2=? WHERE offline_threading_id=? AND authority_level<?`, []any{statusFailed, statusFailed, in.OTID.String(), fromServer})
			} else {
				open[g] = key
			}
		case t.Label == taskMarkRead:
			g, err := x.thread(key)
			if errors.Is(err, store.ErrNotFound) {
				break
			}
			if err != nil {
				return nil, err
			}
			until := time.Now()
			if ms, err := in.ReadUntil.Int64(); err == nil && ms > 0 {
				until = time.UnixMilli(ms + 1)
			}
			if err := s.Store.ReadUntil(ctx, g.ID, u.ID, until); err != nil {
				return nil, err
			}
		case t.Label == taskThread || t.Label == taskMessages:
			g, err := x.thread(key)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
			if err == nil {
				open[g.ID] = key
			}
		case t.Label == taskThreads:
		default:
			s.Log.Info("the chat engine wants something unknown", "label", clip(t.Label, 40))
		}
		// Whatever it was, asking again would not help.
		x.p.Exec(`DELETE FROM messages_optimistic_context WHERE task_id=?`, []any{id})
		x.p.Exec(`DELETE FROM pending_tasks WHERE task_id=? AND context=?`, []any{id, t.Label})
	}

	last, rest, err := s.Store.ChatState(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	cs, err := s.Store.Chats(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	for i, c := range cs[:min(len(cs), 60)] {
		key, wanted := open[c.Group.ID]
		n := 0
		switch {
		case wanted, c.Last.ID > since && i < 6:
			n = chatShown
		case c.Last.ID > since:
			n = 20
		}
		x.chat(c, key, n)
	}
	x.lists()
	wait, _ := json.Marshal(map[string]any{"noculus_wait": map[string]any{"last": last, "rest": rest}})
	// The engine tries MQTT, which it can't reach, until a task failed five
	// times. Only then it asks this server.
	x.p.Exec(`INSERT INTO pending_tasks(queue_name, task_value, context, failure_count, enqueue_timestamp_ms) SELECT ?, ?, ?, 5, ? WHERE NOT EXISTS (SELECT 1 FROM pending_tasks WHERE queue_name=?)`,
		[]any{chatWaitQueue, string(wait), taskThread, time.Now().UnixMilli(), chatWaitQueue})
	if x.err != nil {
		return nil, x.err
	}
	return x.p.Bytes()
}

// waitForChats returns when the user's chats changed, or after a while.
func (s *Service) waitForChats(ctx context.Context, u store.User, last int64, rest string) error {
	end := time.NewTimer(chatWaitTime)
	defer end.Stop()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		l, r, err := s.Store.ChatState(ctx, u.ID)
		if err != nil || l != last || r != rest {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-end.C:
			return nil
		case <-tick.C:
		}
	}
}

// thread finds a chat by its key: the other person's ID in a 1:1 chat, or the
// ID of the group.
func (x *chatSync) thread(key string) (store.Group, error) {
	if g, err := x.myChat(key); err == nil || !errors.Is(err, store.ErrNotFound) {
		return g, err
	}
	g, err := x.byThread(key)
	if err != nil {
		return g, err
	}
	return x.myChat(g.ID)
}

// say sends a message and returns its chat, or "" if it can't be sent.
func (x *chatSync) say(key string, in taskPayload) (string, error) {
	sticker := in.Sticker.String()
	if len(in.Files) > 0 {
		ids := make([]string, len(in.Files))
		for i, id := range in.Files {
			ids[i] = id.String()
		}
		if sticker = x.keepFiles(ids); sticker == "" {
			return "", x.err
		}
	}
	if strings.TrimSpace(in.Text) == "" && sticker == "" || in.OTID == "" || len(in.OTID) > 40 {
		return "", nil
	}
	g, err := x.thread(key)
	if errors.Is(err, store.ErrNotFound) {
		var id string
		id, err = x.s.StartChat(x.ctx, *x.viewer, []string{key}, "")
		var u UserError
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, ErrRefused) || errors.As(err, &u) {
			return "", nil
		}
		if err == nil {
			g, err = x.myChat(id)
		}
	}
	if err != nil {
		return "", err
	}
	if x.closed(g) || x.err != nil {
		return "", x.err
	}
	_, err = x.s.sendOnce(x.ctx, g, x.viewer.ID, clip(in.Text, 5000), sticker, in.OTID.String())
	var tooFast UserError
	if errors.As(err, &tooFast) {
		return "", nil
	}
	return g.ID, err
}

func number(id string) int64 {
	n, _ := strconv.ParseInt(id, 10, 64)
	return n
}

// neverExpires is in the year 2100. The app replaces an expired address by the
// same path at web.facebook.com, and adds the user's token to it. It reads the
// time as seconds, so a much larger number would overflow and be in the past.
const neverExpires = 4102444800000

func (x *chatSync) contact(t store.User) {
	if x.known[t.OculusID] {
		return
	}
	x.known[t.OculusID] = true
	name, photo := firstNonEmpty(t.DisplayName, t.Username), x.photo(t)
	first, _, _ := strings.Cut(name, " ")
	x.p.Exec(`INSERT INTO contacts(id, profile_picture_url, profile_picture_fallback_url, profile_picture_url_expiration_timestamp_ms, name, first_name, username, is_messenger_user, authority_level, contact_type, contact_type_exact, contact_viewer_relationship, can_viewer_message)
		VALUES(?,?,NULL,?,?,?,?,1,?,1,1,2,1)
		ON CONFLICT(id) DO UPDATE SET profile_picture_url=excluded.profile_picture_url, profile_picture_fallback_url=excluded.profile_picture_fallback_url, profile_picture_url_expiration_timestamp_ms=excluded.profile_picture_url_expiration_timestamp_ms, name=excluded.name, first_name=excluded.first_name, username=excluded.username, authority_level=excluded.authority_level`,
		[]any{number(t.OculusID), photo, neverExpires, name, first, t.Username, fromServer})
	x.p.Exec(`INSERT OR REPLACE INTO horizon_contact_info(contact_id, oc_id, tau_id) VALUES(?1,?1,?1)`, []any{number(t.OculusID)})
}

// chat writes a conversation with its last n messages.
func (x *chatSync) chat(c store.Chat, key string, n int) {
	us, err := x.s.Store.GroupUsers(x.ctx, c.Group.ID, "admin", "member")
	x.fail(err)
	read, err := x.s.Store.ReadTimes(x.ctx, c.Group.ID)
	x.fail(err)
	if x.err != nil {
		return
	}
	kind, own := 2, number(c.Group.ID)
	if c.Group.IsDirect {
		kind, own = 1, number(x.viewer.OculusID)
		for _, t := range us {
			if t.ID != x.viewer.ID {
				own = number(t.OculusID)
			}
		}
	}
	x.thisChat(c, us, read, own, kind, n)
	// A 1:1 chat opened as a group has the other key.
	if k := number(key); k != 0 && k != own {
		x.thisChat(c, us, read, k, kind, n)
	}
}

func (x *chatSync) thisChat(c store.Chat, us []store.User, read map[string]time.Time, key int64, kind, n int) {
	if key == 0 {
		return
	}
	var name, picture any
	if c.Group.Name != "" {
		name = c.Group.Name
	}
	if c.Group.ImageURL != "" {
		picture = c.Group.ImageURL
	}
	at, snippet := c.Last.CreatedAt.UnixMilli(), c.Last.Body
	if snippet == "" && c.Last.StickerID != "" {
		snippet = x.s.inPlaceOfText(x.ctx, c.Last.StickerID)
	}
	if snippet != "" && c.Last.Sender == x.viewer.OculusID {
		snippet = "You: " + snippet
	}
	seen := read[x.viewer.OculusID]
	if !c.Unread {
		seen = c.Last.CreatedAt
	}
	seenMS := int64(0)
	if !seen.IsZero() {
		seenMS = seen.UnixMilli()
	}
	x.p.Exec(`INSERT INTO threads(thread_key, thread_type, thread_name, folder_name, thread_picture_url, thread_picture_url_fallback, last_activity_timestamp_ms, last_read_watermark_timestamp_ms, remove_watermark_timestamp_ms, snippet, snippet_sender_contact_id, authority_level, parent_thread_key, capabilities, capabilities_2, capabilities_4, unsend_limit_ms, sync_group, member_count)
		VALUES(?1,?2,?3,'inbox',?4,NULL,?5,?6,-1,?7,?8,?9,0,1083495711,1024,134217728,-1,1,?10)
		ON CONFLICT(thread_key) DO UPDATE SET thread_type=excluded.thread_type, thread_name=excluded.thread_name, folder_name=excluded.folder_name, thread_picture_url=excluded.thread_picture_url, thread_picture_url_fallback=excluded.thread_picture_url_fallback, last_activity_timestamp_ms=excluded.last_activity_timestamp_ms, last_read_watermark_timestamp_ms=excluded.last_read_watermark_timestamp_ms, snippet=excluded.snippet, snippet_sender_contact_id=excluded.snippet_sender_contact_id, authority_level=excluded.authority_level, member_count=excluded.member_count`,
		[]any{key, kind, name, picture, at, seenMS, clip(snippet, 200), number(c.Last.Sender), fromServer, len(us)})
	// The thread's group, which calls and the list of its members need.
	party := int64(0)
	if p, err := x.s.Store.PartyByGroup(x.ctx, c.Group.ID); x.ok(err) {
		party = number(p.ID)
	}
	x.p.Exec(`DELETE FROM horizon_groups_key_mapping WHERE thread_key=?`, []any{key})
	x.p.Exec(`INSERT INTO horizon_groups_key_mapping(thread_key, group_key, party_key, party_door_key, is_public_group) VALUES(?,?,?,0,?)`, []any{key, number(c.Group.ID), party, c.Group.IsPublic})
	ids := make([]string, 0, len(us))
	for _, t := range us {
		x.contact(t)
		id := number(t.OculusID)
		ids = append(ids, strconv.FormatInt(id, 10))
		until := int64(0)
		if r := read[t.OculusID]; !r.IsZero() {
			until = r.UnixMilli()
		}
		x.p.Exec(`INSERT INTO participants(thread_key, contact_id, read_watermark_timestamp_ms, read_action_timestamp_ms, delivered_watermark_timestamp_ms, is_admin, authority_level) VALUES(?1,?2,?3,?3,?3,?4,?5)
			ON CONFLICT(thread_key, contact_id) DO UPDATE SET read_watermark_timestamp_ms=excluded.read_watermark_timestamp_ms, read_action_timestamp_ms=excluded.read_action_timestamp_ms, delivered_watermark_timestamp_ms=excluded.delivered_watermark_timestamp_ms, is_admin=excluded.is_admin, authority_level=excluded.authority_level`,
			[]any{key, id, until, t.ID == c.Group.Creator && !c.Group.IsDirect, fromServer})
	}
	x.p.Exec(`DELETE FROM participants WHERE thread_key=? AND contact_id NOT IN (`+strings.Join(ids, ",")+`)`, []any{key})
	if n > 0 {
		x.messages(c, key, n)
	}
}

func (x *chatSync) messages(c store.Chat, key int64, n int) {
	ms, err := x.s.Store.SyncMessages(x.ctx, c.Group.ID, n+1)
	x.fail(err)
	if err != nil {
		return
	}
	more := len(ms) > n
	if more {
		ms = ms[1:]
	}
	var guesses, rows, files [][]any
	from, to := c.Group.CreatedAt.UnixMilli(), c.Group.CreatedAt.UnixMilli()
	first, last := "", ""
	for i, m := range ms {
		if !x.known[m.Sender] { // somebody who left
			if t, err := x.s.Store.UserByOculusID(x.ctx, m.Sender); x.ok(err) {
				x.contact(t)
			}
		}
		at, id := m.CreatedAt.UnixMilli(), "mid.noculus."+strconv.FormatInt(m.ID, 10)
		if i == 0 && (more || at < from) {
			from, first = at, id
		}
		to, last = max(to, at), id
		client := m.Client
		if client == "" {
			client = strconv.FormatInt(m.ID, 10)
		} else {
			guesses = append(guesses, []any{key, client, id})
		}
		var text any = m.Body
		shows := 1 // what the bubble has: text 1, picture or video 2, recording 4
		if strings.TrimSpace(m.Body) == "" {
			text = "Sticker" // Noculus has no sticker pictures
		}
		for k, f := range x.s.ChatFiles(x.ctx, m.StickerID) {
			kind, preview := 6, any(nil)
			switch f.Kind {
			case "image":
				kind, shows, preview = 2, 2, f.URL
			case "video":
				kind, shows, preview = 4, 2, f.URL
			case "audio":
				kind, shows = 5, 4
			}
			if m.Body == "" {
				text = nil
			}
			files = append(files, []any{key, at, id, f.ID, kind, f.Name, f.size, k, f.URL, f.Mime, f.millis, preview, f.w, f.h, fromServer})
		}
		rows = append(rows, []any{key, at, id, client, text, number(m.Sender), fromServer, statusReceived, m.ID, shows})
	}
	// The message that the headset showed while it was being sent.
	x.p.Exec(`DELETE FROM messages WHERE thread_key=? AND offline_threading_id=? AND message_id<>?`, guesses...)
	x.p.Exec(`INSERT OR REPLACE INTO messages(thread_key, timestamp_ms, message_id, offline_threading_id, text, sender_id, authority_level, send_status, send_status_v2, send_status_v3, displayed_content_types, primary_sort_key, secondary_sort_key) VALUES(?1,?2,?3,?4,?5,?6,?7,?8,?8,?8,?10,?2,?9)`, rows...)
	x.p.Exec(`INSERT OR REPLACE INTO attachments(thread_key, timestamp_ms, message_id, attachment_fbid, attachment_type, filename, filesize, attachment_index, has_media, playable_url, playable_url_mime_type, playable_duration_ms, preview_url, preview_url_mime_type, preview_width, preview_height, authority_level) VALUES(?1,?2,?3,?4,?5,?6,?7,?8,1,?9,?10,?11,?12,?10,?13,?14,?15)`, files...)
	x.p.Exec(`DELETE FROM messages_ranges_v2__generated WHERE thread_key=?`, []any{key})
	x.p.Exec(`INSERT INTO messages_ranges_v2__generated(thread_key, _min_timestamp_ms, _min_message_id, _has_more_before, _max_timestamp_ms, _max_message_id) VALUES(?,?,?,?,?,?)`, []any{key, from, first, more, to, last})
}

// lists says that the list of chats is complete.
func (x *chatSync) lists() {
	x.p.Exec(`DELETE FROM threads_ranges_v2__generated WHERE parent_thread_key IN (0,-1)`, []any{})
	x.p.Exec(`INSERT INTO threads_ranges_v2__generated(parent_thread_key, _min_last_activity_timestamp_ms) VALUES(?,1)`, []any{0}, []any{-1})
	x.p.Exec(`INSERT OR REPLACE INTO inbox_threads_ranges(sync_group) VALUES(?)`, []any{1})
	x.p.Exec(`INSERT OR REPLACE INTO sync_group_threads_ranges(sync_group, parent_thread_key) VALUES(1,?)`, []any{0}, []any{-1})
}
