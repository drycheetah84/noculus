package httpapi

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quest-private/meta-backend/internal/database"
	"github.com/quest-private/meta-backend/internal/store"
)

func TestDeleteAccount(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	web := []string{"X-Noculus", "1"}
	g, err := w.s.Store.CreateGroup(ctx, store.Group{Creator: w.a.ID, IsDirect: true}, []string{w.b.ID})
	must(t, err)
	_, err = w.s.Graph.Say(ctx, w.b, g.ID, "hello")
	must(t, err)
	_, err = w.s.Store.PutRecord(ctx, store.Record{Kind: "media", UserID: w.a.ID, Data: map[string]any{"path": "ab/cd", "sha256": "abcd"}}, 0)
	must(t, err)
	del := func(pw string) reply {
		return w.call("POST", "/web/settings/delete", w.ta, map[string]any{"password": pw}, web...)
	}
	if r := del("wrong"); r.code != 403 {
		t.Fatal(r.code)
	}
	_, err = w.s.Store.Pool.Exec(ctx, `INSERT INTO app_team(app_id,user_id,role) VALUES(?1,?2,'owner')`, w.app.ID, w.a.ID)
	must(t, err)
	if r := del("correct horse battery"); r.code != 400 || !strings.Contains(string(r.raw), "Example Game") {
		t.Fatal(r.code, string(r.raw))
	}
	_, err = w.s.Store.Pool.Exec(ctx, `INSERT INTO app_team(app_id,user_id,role) VALUES(?1,?2,'owner')`, w.app.ID, w.b.ID)
	must(t, err)
	w.want(200, del("correct horse battery"))
	if r := w.call("GET", "/web/settings", w.ta, nil, web...); r.code != 401 {
		t.Fatal(r.code)
	}
	if _, err := w.s.Store.UserByID(ctx, w.a.ID); err == nil {
		t.Fatal("still there")
	}
	if l, _ := w.s.Store.Records(ctx, "blob_release", "", "", 10); len(l) != 1 || l[0].Subject != "abcd" {
		t.Fatal("the photo's file stays", l)
	}
	if l, err := w.s.Graph.Chats(ctx, w.b); err != nil || len(l) != 0 {
		t.Fatal(l, err)
	}
	if d, err := w.s.Store.DeviceByID(ctx, w.dev.ID); err != nil || d.UserID != "" {
		t.Fatal(d, err)
	}
}

func TestResetLink(t *testing.T) {
	w := newWorld(t)
	web := []string{"X-Noculus", "1"}
	must(t, w.s.Store.SetUserAdmin(t.Context(), w.a.ID, true))
	if r := w.call("POST", "/web/admin/users/"+w.a.ID+"/reset", w.tb, nil, web...); r.code != 403 && r.code != 401 {
		t.Fatal(r.code)
	}
	admin := w.want(200, w.call("POST", "/web/session", "", map[string]any{"login": "alice", "password": "correct horse battery"}, web...))
	cookie := append(web, "Cookie", strings.Split(admin.h.Get("Set-Cookie"), ";")[0])
	r := w.want(200, w.call("POST", "/web/admin/users/"+w.b.ID+"/reset", "", map[string]any{}, cookie...))
	_, code, _ := strings.Cut(r.str("url"), "#")
	if len(code) != 40 {
		t.Fatal(r.str("url"))
	}
	reset := func(code, pw string) int {
		return w.call("POST", "/web/reset", "", map[string]any{"code": code, "password": pw}, web...).code
	}
	if c := reset(code, "short"); c != 400 {
		t.Fatal(c)
	}
	if c := reset(code, "a whole new one"); c != 200 {
		t.Fatal(c)
	}
	if c := reset(code, "and another one"); c != 400 {
		t.Fatal("worked twice", c)
	}
	if r := w.call("GET", "/web/settings", w.tb, nil, web...); r.code != 401 {
		t.Fatal("still signed in", r.code)
	}
	w.want(200, w.call("POST", "/web/session", "", map[string]any{"login": "bobby", "password": "a whole new one"}, web...))
	for range 12 {
		reset("guess", "a whole new one")
	}
	if c := reset("guess", "a whole new one"); c != 429 {
		t.Fatal("guesses go on", c)
	}
}

func TestBackup(t *testing.T) {
	w := newWorld(t)
	dir := filepath.Join(t.TempDir(), "backups")
	for i := range copiesKept + 2 {
		must(t, w.s.backUp(t.Context(), dir, fmt.Sprintf("noculus-2027-01-%02d.db", i+1)))
	}
	l, err := os.ReadDir(dir)
	if err != nil || len(l) != copiesKept || l[0].Name() != "noculus-2027-01-03.db" {
		t.Fatal(l, err)
	}
	if i, _ := l[0].Info(); i.Mode().Perm() != 0o600 {
		t.Fatal(i.Mode())
	}
	db, err := database.Open(t.Context(), filepath.Join(dir, l[0].Name()))
	must(t, err)
	defer db.Close()
	if u, err := (&store.Store{Pool: db}).UserByID(t.Context(), w.a.ID); err != nil || u.Username != "alice" {
		t.Fatal(u, err)
	}
}

func TestLastLog(t *testing.T) {
	h := NewLastLog(slog.NewJSONHandler(io.Discard, nil))
	l := slog.New(h).With("part", "x")
	l.Info("http_request", "status", 200)
	l.Info("http_request", "status", 502)
	for i := range linesKept {
		l.Warn("odd", "n", i)
	}
	if got := h.lines(); len(got) != linesKept || got[0].Data["n"] != fmt.Sprint(linesKept-1) || got[0].Data["part"] != "x" || got[0].Level != "WARN" {
		t.Fatal(len(got), got[0])
	}
}
