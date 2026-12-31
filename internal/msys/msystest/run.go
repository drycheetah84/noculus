// Package msystest runs programs of package msys for tests, on a database with
// the tables that they use.
package msystest

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

// The engine's tables have many more columns. These are the ones that programs
// write, with the engine's constraints.
const tables = `
CREATE TABLE pending_tasks(task_id INTEGER PRIMARY KEY AUTOINCREMENT, queue_name TEXT NOT NULL, task_value TEXT NOT NULL, context TEXT, failure_count INTEGER NOT NULL DEFAULT 0, enqueue_timestamp_ms INTEGER NOT NULL DEFAULT 0);
CREATE TABLE messages_optimistic_context(task_id INTEGER NOT NULL PRIMARY KEY, thread_key INTEGER, offline_threading_id TEXT);
CREATE TABLE contacts(id INTEGER NOT NULL PRIMARY KEY, profile_picture_url TEXT NOT NULL, profile_picture_fallback_url TEXT, profile_picture_url_expiration_timestamp_ms INTEGER, name TEXT NOT NULL, first_name TEXT, username TEXT, is_messenger_user INTEGER NOT NULL DEFAULT 0, authority_level INTEGER NOT NULL DEFAULT 0, contact_type INTEGER NOT NULL DEFAULT 0, contact_type_exact INTEGER NOT NULL DEFAULT 0, contact_viewer_relationship INTEGER NOT NULL DEFAULT 0, can_viewer_message INTEGER);
CREATE TABLE horizon_contact_info(contact_id INTEGER NOT NULL PRIMARY KEY, oc_id INTEGER NOT NULL, tau_id INTEGER NOT NULL);
CREATE TABLE threads(thread_key INTEGER NOT NULL PRIMARY KEY, thread_type INTEGER NOT NULL, thread_name TEXT, folder_name TEXT NOT NULL, thread_picture_url TEXT, thread_picture_url_fallback TEXT, last_activity_timestamp_ms INTEGER NOT NULL DEFAULT 0, last_read_watermark_timestamp_ms INTEGER NOT NULL DEFAULT 0, remove_watermark_timestamp_ms INTEGER NOT NULL DEFAULT 0, snippet TEXT, snippet_sender_contact_id INTEGER, authority_level INTEGER NOT NULL DEFAULT 0, parent_thread_key INTEGER NOT NULL, capabilities INTEGER NOT NULL DEFAULT 0, capabilities_2 INTEGER NOT NULL DEFAULT 0, capabilities_4 INTEGER NOT NULL DEFAULT 0, unsend_limit_ms INTEGER NOT NULL DEFAULT 0, sync_group INTEGER, member_count INTEGER);
CREATE TABLE participants(thread_key INTEGER NOT NULL REFERENCES threads ON DELETE CASCADE, contact_id INTEGER NOT NULL, read_watermark_timestamp_ms INTEGER NOT NULL DEFAULT 0, read_action_timestamp_ms INTEGER NOT NULL DEFAULT 0, delivered_watermark_timestamp_ms INTEGER NOT NULL DEFAULT 0, is_admin INTEGER, authority_level INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(thread_key, contact_id));
CREATE TABLE messages(thread_key INTEGER NOT NULL REFERENCES threads ON DELETE CASCADE, timestamp_ms INTEGER NOT NULL DEFAULT 0, message_id TEXT NOT NULL UNIQUE, offline_threading_id TEXT NOT NULL, text TEXT, sender_id INTEGER NOT NULL, authority_level INTEGER NOT NULL DEFAULT 0, send_status INTEGER NOT NULL DEFAULT 0, send_status_v2 INTEGER NOT NULL DEFAULT 0, send_status_v3 INTEGER NOT NULL DEFAULT 0, displayed_content_types INTEGER NOT NULL DEFAULT 1, primary_sort_key INTEGER NOT NULL DEFAULT 0, secondary_sort_key INTEGER, PRIMARY KEY(thread_key, timestamp_ms, message_id));
CREATE TABLE attachments(thread_key INTEGER NOT NULL REFERENCES threads ON DELETE CASCADE, timestamp_ms INTEGER NOT NULL DEFAULT 0, message_id TEXT NOT NULL, attachment_fbid TEXT NOT NULL, attachment_type INTEGER NOT NULL DEFAULT 0, filename TEXT, filesize INTEGER, attachment_index INTEGER NOT NULL DEFAULT 0, has_media INTEGER NOT NULL DEFAULT 0, playable_url TEXT, playable_url_mime_type TEXT, playable_duration_ms INTEGER, preview_url TEXT, preview_url_mime_type TEXT, preview_width INTEGER, preview_height INTEGER, authority_level INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(thread_key, message_id, attachment_fbid));
CREATE TABLE messages_ranges_v2__generated(thread_key INTEGER NOT NULL REFERENCES threads ON DELETE CASCADE, _min_timestamp_ms INTEGER NOT NULL, _min_message_id TEXT NOT NULL, _has_more_before INTEGER NOT NULL DEFAULT 0, _max_timestamp_ms INTEGER NOT NULL, _max_message_id TEXT NOT NULL, _has_more_after INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(thread_key, _min_timestamp_ms, _min_message_id));
CREATE TABLE horizon_groups_key_mapping(thread_key INTEGER NOT NULL, group_key INTEGER NOT NULL, party_key INTEGER NOT NULL, party_door_key INTEGER NOT NULL, is_public_group INTEGER NOT NULL DEFAULT 0, is_deleted INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(thread_key, group_key));
CREATE TABLE threads_ranges_v2__generated(parent_thread_key INTEGER NOT NULL PRIMARY KEY, _min_last_activity_timestamp_ms INTEGER NOT NULL DEFAULT 0, _has_more_before INTEGER NOT NULL DEFAULT 0);
CREATE TABLE inbox_threads_ranges(sync_group INTEGER NOT NULL PRIMARY KEY, _has_more_before INTEGER NOT NULL DEFAULT 0);
CREATE TABLE sync_group_threads_ranges(sync_group INTEGER NOT NULL, parent_thread_key INTEGER NOT NULL, _has_more_before INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(parent_thread_key, sync_group));
`

// Open makes an empty database.
func Open(t testing.TB) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "msys.db")+"?_pragma=foreign_keys(1)")
	if err == nil {
		_, err = db.Exec(tables)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

type reader struct {
	b   []byte
	err error
}

func (r *reader) byte() byte {
	if len(r.b) == 0 {
		r.err = errors.New("the program ends too soon")
		return 0
	}
	c := r.b[0]
	r.b = r.b[1:]
	return c
}

func (r *reader) expect(want ...byte) {
	for _, w := range want {
		if c := r.byte(); c != w && r.err == nil {
			r.err = fmt.Errorf("%#x in place of %#x, %d bytes before the end", c, w, len(r.b))
		}
	}
}

func (r *reader) uvarint() uint64 {
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		r.err = errors.New("bad number")
		return 0
	}
	r.b = r.b[n:]
	return v
}

func (r *reader) varint() int64 {
	u := r.uvarint()
	return int64(u>>1) ^ -int64(u&1)
}

func (r *reader) size() int {
	c := r.byte()
	if c&15 != 12 {
		r.err = errors.New("not a list of structures")
	}
	if c>>4 == 15 {
		return int(r.uvarint())
	}
	return int(c >> 4)
}

func (r *reader) value() any {
	var v any
	switch c := r.byte(); c {
	case 0:
		return nil
	case 0x15, 0x26:
		v = r.varint()
	case 0x53:
		v = int64(r.byte())
	case 0x38:
		n := r.uvarint()
		if n > uint64(len(r.b)) {
			r.err = errors.New("the program ends too soon")
			return nil
		}
		v, r.b = string(r.b[:n]), r.b[n:]
	default:
		r.err = fmt.Errorf("unknown value %#x", c)
	}
	r.expect(0)
	return v
}

// Run runs a program in a transaction, like the engine.
func Run(db *sql.DB, program []byte) error {
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	r := &reader{b: program}
	r.expect(0x18, 2)
	r.byte()
	r.byte()
	r.expect(0x19, 0x1c, 0x19)
	var query string
	var args []any
	stack := 0
	for n := r.size(); n > 0 && r.err == nil; n-- {
		r.expect(0x13)
		op := r.byte()
		var vs []any
		if c := r.byte(); c == 0x19 {
			for k := r.size(); k > 0 && r.err == nil; k-- {
				vs = append(vs, r.value())
			}
			r.expect(0)
		} else if c != 0 {
			return fmt.Errorf("bad step %#x", c)
		}
		if r.err != nil {
			return r.err
		}
		switch op {
		case 11:
			query, args = vs[1].(string), nil
		case 35:
			if vs[1].(int64) != int64(len(args)+1) {
				return errors.New("values out of order")
			}
			args = append(args, vs[2])
		case 116:
			stack++
			if _, err := tx.Exec(query, args...); err != nil {
				return fmt.Errorf("%w in %s", err, query)
			}
		case 36:
			args = nil
		case 39:
			stack--
		case 18:
			query = ""
		default:
			return fmt.Errorf("unknown operation %d", op)
		}
	}
	r.expect(0, 0)
	if r.err != nil {
		return r.err
	}
	if len(r.b) != 0 || stack != 0 || query != "" {
		return errors.New("the program leaves something behind")
	}
	return tx.Commit()
}
