package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quest-private/meta-backend/internal/graphapi"
	"github.com/quest-private/meta-backend/internal/msys/msystest"
)

type headsetChat struct {
	*world
	token string
	db    *sql.DB
}

func (h *headsetChat) add(label, payload string) {
	h.t.Helper()
	_, err := h.db.Exec(`INSERT INTO pending_tasks(queue_name, task_value, context) VALUES('q',?,?)`, payload, label)
	must(h.t, err)
}

func (h *headsetChat) post(kind string, payload any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(payload)
	// Exactly the form of the headset, whose end is not quite right.
	form := "\r\n--B0\r\nContent-Disposition: form-data; name=\"request_type\"\r\n\r\n" + kind +
		"\r\n--B0\r\nContent-Disposition: form-data; name=\"request_payload\"\r\n\r\n" + string(b) + "\r\n--B0\r\n"
	r := httptest.NewRequest("POST", "/messaging/lightspeed/request", strings.NewReader(form))
	r.Header.Set("Content-Type", "multipart/form-data; boundary=B0")
	if h.token != "" {
		r.Header.Set("Authorization", "OAuth "+h.token)
	}
	w := httptest.NewRecorder()
	h.h.ServeHTTP(w, r)
	return w
}

// sync sends the tasks of one queue and runs the answer.
func (h *headsetChat) sync(queue string) {
	h.t.Helper()
	rows, err := h.db.Query(`SELECT task_id, context, task_value, queue_name FROM pending_tasks WHERE queue_name=? ORDER BY 1`, queue)
	must(h.t, err)
	var ts []graphapi.ChatTask
	for rows.Next() {
		var t graphapi.ChatTask
		must(h.t, rows.Scan(&t.ID, &t.Label, &t.Payload, &t.Queue))
		ts = append(ts, t)
	}
	must(h.t, rows.Close())
	w := h.post("3", map[string]any{"tasks": ts, "epoch_id": 1, "version_id": "1"})
	if w.Code != http.StatusOK {
		h.t.Fatal(w.Code, w.Body)
	}
	if f := os.Getenv("MSYS_PROGRAM"); f != "" { // to try it in Meta's engine
		must(h.t, os.WriteFile(f, w.Body.Bytes(), 0o600))
	}
	must(h.t, msystest.Run(h.db, w.Body.Bytes()))
}

func (h *headsetChat) rows(q string, args ...any) string {
	h.t.Helper()
	rows, err := h.db.Query(q, args...)
	must(h.t, err)
	defer rows.Close()
	cols, _ := rows.Columns()
	var out []string
	for rows.Next() {
		v, p := make([]any, len(cols)), make([]any, len(cols))
		for i := range v {
			p[i] = &v[i]
		}
		must(h.t, rows.Scan(p...))
		out = append(out, strings.TrimSpace(fmt.Sprintln(v...)))
	}
	return strings.Join(out, "\n")
}

func (h *headsetChat) expect(want, q string, args ...any) {
	h.t.Helper()
	if got := h.rows(q, args...); got != want {
		h.t.Fatalf("%s:\n%s\nwant:\n%s", q, got, want)
	}
}

func TestHeadsetChat(t *testing.T) {
	w := newWorld(t)
	a, b := &headsetChat{w, w.ta, msystest.Open(t)}, &headsetChat{w, w.tb, msystest.Open(t)}
	aID, bID := w.a.OculusID, w.b.OculusID

	// Alice opens a new chat with Bobby and writes. The headset shows guesses
	// until the server confirms them.
	guess := func(otid, text string) {
		_, err := a.db.Exec(`INSERT OR IGNORE INTO threads(thread_key, thread_type, folder_name, parent_thread_key, authority_level) VALUES(?,1,'inbox',0,40)`, bID)
		must(t, err)
		_, err = a.db.Exec(`INSERT INTO messages(thread_key, timestamp_ms, message_id, offline_threading_id, text, sender_id, authority_level, send_status) VALUES(?,1,?,?,?,?,20,1)`, bID, otid, otid, text, aID)
		must(t, err)
		b, _ := json.Marshal(map[string]any{"mark_thread_read": 0, "otid": otid, "send_type": 1, "source": 0, "sync_group": 1, "text": text, "thread_id": json.Number(bID)})
		a.add("46", string(b))
	}
	a.add("209", `{"force_upsert":0,"sync_group":1,"thread_fbid":`+bID+`}`)
	guess("7544446252512538103", "👋")
	guess("7544457765619056199", "Hi Bobby")
	again, _ := json.Marshal(map[string]any{"otid": "7544446252512538103", "send_type": 1, "text": "👋", "thread_id": json.Number(bID)})
	a.sync("q")
	a.expect("👋 2 80\nHi Bobby 2 80", `SELECT text, send_status, authority_level FROM messages WHERE thread_key=? AND sender_id=? ORDER BY timestamp_ms, secondary_sort_key`, bID, aID)
	a.expect("1 80 You: Hi Bobby 2", `SELECT thread_type, authority_level, snippet, member_count FROM threads`)
	a.expect("Alice\nBobby", `SELECT name FROM contacts ORDER BY name`)
	a.expect("2", `SELECT count(*) FROM participants`)
	a.expect("noculus_wait 209", `SELECT queue_name, context FROM pending_tasks`)
	a.expect("1", `SELECT count(*) FROM messages_ranges_v2__generated`)

	a.expect(bID, `SELECT thread_key FROM horizon_groups_key_mapping WHERE group_key<>0`)
	a.expect("2", `SELECT count(*) FROM contacts WHERE profile_picture_fallback_url IS NULL AND profile_picture_url_expiration_timestamp_ms*1000>profile_picture_url_expiration_timestamp_ms`)

	// A repetition is not a second message.
	a.add("46", string(again))
	a.sync("q")
	a.expect("2", `SELECT count(*) FROM messages`)
	a.expect("1", `SELECT count(*) FROM pending_tasks`)

	// Bobby's headset gets everything with any request.
	b.add("145", `{}`)
	b.sync("q")
	b.expect(aID+" 1 1", `SELECT thread_key, thread_type, last_activity_timestamp_ms>last_read_watermark_timestamp_ms FROM threads`)
	b.expect("👋\nHi Bobby", `SELECT text FROM messages ORDER BY timestamp_ms, secondary_sort_key`)
	b.add("21", `{"thread_id":`+aID+`,"last_read_watermark_ts":`+fmt.Sprint(time.Now().UnixMilli())+`,"sync_group":1}`)
	b.sync("q")
	b.expect("0", `SELECT last_activity_timestamp_ms>last_read_watermark_timestamp_ms FROM threads`)

	// Alice's waiting request ends at once, because Bobby read it.
	start := time.Now()
	a.sync("noculus_wait")
	if time.Since(start) > 5*time.Second {
		t.Fatal("waited for nothing")
	}
	a.expect("1", `SELECT count(*) FROM participants WHERE contact_id=? AND read_watermark_timestamp_ms=(SELECT max(timestamp_ms) FROM messages)`, bID)

	// Now it waits until Bobby answers.
	go func() {
		time.Sleep(1200 * time.Millisecond)
		b.add("46", `{"otid":"99","send_type":1,"text":"yo","thread_id":`+aID+`}`)
		b.sync("q")
	}()
	a.sync("noculus_wait")
	a.expect("yo", `SELECT text FROM messages WHERE sender_id=?`, bID)
	a.expect("yo", `SELECT snippet FROM threads`)
	a.expect("1", `SELECT count(*) FROM pending_tasks`)

	// Groups have their own key.
	g := w.want(200, w.call("POST", "/web/chats", w.ta, map[string]any{"people": []string{w.b.Username}, "name": "Crew"})).str("id")
	w.want(200, w.call("POST", "/web/chats/"+g, w.ta, map[string]any{"text": "all here"}))
	b.add("209", `{"thread_fbid":`+g+`}`)
	b.sync("q")
	b.expect("2 Crew all here", `SELECT thread_type, thread_name, snippet FROM threads WHERE thread_key=?`, g)

	// A voice message: upload it, then send its ID.
	up := func(token, ns, mime string, data string) string {
		r := httptest.NewRequest("POST", "/"+ns+"/7AD206EA-"+mime[:5], strings.NewReader(data))
		r.ContentLength = -1 // it comes in chunks
		r.Header.Set("Authorization", "OAuth "+token)
		r.Header.Set("X-Entity-Length", fmt.Sprint(len(data)))
		r.Header.Set("X-Entity-Type", mime)
		r.Header.Set("Offset", "0")
		rec := httptest.NewRecorder()
		w.h.ServeHTTP(rec, r)
		var out struct {
			ID json.Number `json:"media_id"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || !strings.Contains(rec.Body.String(), `"media_id":`+out.ID.String()) {
			t.Fatal(rec.Code, rec.Body, err)
		}
		return out.ID.String()
	}
	voice := up(w.ta, "messenger_audio", "audio/mp4", "\x00\x00\x00\x6cmoov....mvhd\x00\x00\x00\x0011112222\x00\x00\x03\xe8\x00\x00\x07\xd0the rest of the recording")
	a.add("46", `{"otid":"77","send_type":3,"attachment_fbids":[`+voice+`],"thread_id":`+bID+`}`)
	a.sync("q")
	a.expect("5 audio/mp4 2000 4", `SELECT a.attachment_type, a.playable_url_mime_type, a.playable_duration_ms, m.displayed_content_types FROM attachments a JOIN messages m USING(message_id) WHERE m.offline_threading_id='77' AND m.text IS NULL`)
	a.expect("You: Voice message", `SELECT snippet FROM threads WHERE thread_key=?`, bID)
	b.sync("noculus_wait")
	link := b.rows(`SELECT playable_url FROM attachments`)
	if r := w.call("GET", strings.TrimPrefix(link, "https://api.example.test"), "", nil); r.code != 200 || !strings.Contains(string(r.raw), "mvhd") {
		t.Fatal(link, r.code)
	}
	w.want(404, w.call("GET", "/media/chat/"+voice+"/"+strings.Repeat("0", 32), "", nil))
	// Nobody sends what somebody else uploaded.
	b.add("46", `{"otid":"78","send_type":3,"attachment_fbids":[`+up(w.ta, "messenger_image", "image/png", "x")+`],"thread_id":`+aID+`}`)
	b.sync("q")
	b.expect("0", `SELECT count(*) FROM messages WHERE offline_threading_id='78' AND send_status=2`)

	// What can't be sent is marked, and doesn't block the queue.
	guess("5", "")
	a.add("46", `{"otid":"5","send_type":3,"attachment_fbids":[1],"thread_id":`+bID+`}`)
	a.add("12345", `{"what":"ever"}`)
	a.add("", ``)
	a.sync("q")
	a.expect("4", `SELECT send_status FROM messages WHERE offline_threading_id='5'`)
	a.expect("0", `SELECT count(*) FROM pending_tasks WHERE queue_name='q' AND context<>''`)

	// A chat ends when one side blocks the other.
	must(t, w.s.Store.AddEdge(context.Background(), w.b.ID, w.a.ID, "block"))
	guess("6", "still there?")
	a.sync("q")
	a.expect("4", `SELECT send_status FROM messages WHERE offline_threading_id='6'`)
}

func TestHeadsetChatRefusals(t *testing.T) {
	w := newWorld(t)
	h := &headsetChat{w, "", msystest.Open(t)}
	task := map[string]any{"tasks": []any{map[string]any{"task_id": "1", "label": "145", "payload": "{}"}}}
	if c := h.post("3", task).Code; c != 401 {
		t.Fatal(c)
	}
	h.token = w.ta
	for _, bad := range []any{map[string]any{}, map[string]any{"tasks": []any{map[string]any{"task_id": "x"}}}, map[string]any{"tasks": []any{map[string]any{"task_id": "1", "payload": "nope"}}}, "x"} {
		if c := h.post("3", bad).Code; c != 400 {
			t.Fatal(c, bad)
		}
	}
	if c := h.post("1", task).Code; c != 400 {
		t.Fatal(c)
	}
	// Somebody else's group stays closed.
	g := w.want(200, w.call("POST", "/web/chats", w.tb, map[string]any{"people": []string{w.a.Username}, "name": "Old"})).str("id")
	w.want(200, w.call("POST", "/web/chats/"+g, w.tb, map[string]any{"text": "secret"}))
	must(t, w.s.Store.RemoveGroupMember(context.Background(), g, w.a.ID))
	h.add("209", `{"thread_fbid":`+g+`}`)
	h.add("46", `{"otid":"1","text":"let me in","thread_id":`+g+`}`)
	h.sync("q")
	h.expect("0", `SELECT count(*) FROM threads`)
	h.expect("0", `SELECT count(*) FROM messages`)
}
