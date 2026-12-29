package graphapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/quest-private/meta-backend/internal/auth"
	"github.com/quest-private/meta-backend/internal/database"
	"github.com/quest-private/meta-backend/internal/store"
)

// Every catalogued operation must be reachable by each of its doc ids and,
// unless no response field could be recovered for it, have a resolver.
func TestCatalogCoverage(t *testing.T) {
	s := NewService(nil, nil, nil, nil, slog.New(slog.DiscardHandler), "https://api.example.test")
	for name, op := range s.catalog {
		for _, id := range op.IDs {
			if s.byDocID[id[0]] != name {
				t.Errorf("doc id %s maps to %q, want %q", id[0], s.byDocID[id[0]], name)
			}
		}
	}
	n := map[string]int{}
	for _, st := range s.CatalogStatus() {
		n[st.Served]++
		if st.Served == "none" && len(s.catalog[st.Name].Shape) > 0 {
			t.Errorf("%s: no resolver for %v", st.Name, st.Missing)
		}
		if st.Served != "resolver" && st.Served != "handler" {
			t.Logf("%-8s %s unreferenced=%v missing=%v", st.Served, st.Name, s.catalog[st.Name].Unreferenced, st.Missing)
		}
	}
	t.Logf("%d operations: %v", len(s.catalog), n)
}

// testDB creates a throwaway database next to the one in
// META_TEST_DATABASE_URL and drops it again; the named one is not touched.
func testDB(t *testing.T) *pgxpool.Pool {
	base := os.Getenv("META_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("META_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("meta_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	pool, err := database.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")
		admin.Close()
	})
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return pool
}

type world struct {
	t          *testing.T
	s          *Service
	st         *store.Store
	a, b, c    store.User
	ta, tb, tc string
	app        store.App
	dev        store.Device
}

func newWorld(t *testing.T) *world {
	st := &store.Store{Pool: testDB(t)}
	ah := &auth.Service{Store: st, UserTTL: time.Hour}
	w := &world{t: t, st: st, s: NewService(st, ah, nil, nil, slog.New(slog.DiscardHandler), "https://api.example.test")}
	ctx := context.Background()
	reg := func(n string) (store.User, string) {
		u, tok, err := ah.Register(ctx, n+"@example.test", n, strings.ToUpper(n), "correct horse battery")
		if err != nil {
			t.Fatal(err)
		}
		return u, tok
	}
	w.a, w.ta = reg("alice")
	w.b, w.tb = reg("bobby")
	w.c, w.tc = reg("carol")
	var err error
	w.app, err = st.CreateApp(ctx, store.App{PackageName: "com.example.game", DisplayName: "Example Game", DeveloperName: "Me", Category: "GAMES", Published: true})
	if err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateBinary(ctx, store.Binary{AppID: w.app.ID, PackageName: w.app.PackageName, Version: "1.2", VersionCode: 12, Size: 1000, SHA256: strings.Repeat("ab", 32), BlobPath: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetAppBinary(ctx, w.app.ID, "1.2", 12, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantEntitlement(ctx, w.a.ID, w.app.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if w.dev, err = st.CreateDevice(ctx, "Quest 3", "SERIAL1", "SOC1", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if err := st.BindDeviceUser(ctx, w.dev.ID, w.a.ID); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *world) raw(token, op string, vars any) map[string]any {
	w.t.Helper()
	v, _ := json.Marshal(vars)
	form := url.Values{"client_doc_id": {w.s.catalog[op].IDs[0][0]}, "variables": {string(v)}, "access_token": {token}}
	r := httptest.NewRequest("POST", "/graphql", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	w.s.ServeHTTP(rec, r)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		w.t.Fatalf("%s: bad JSON: %v", op, err)
	}
	return out
}

func (w *world) call(token, op string, vars any) map[string]any {
	w.t.Helper()
	out := w.raw(token, op, vars)
	if out["errors"] != nil {
		w.t.Fatalf("%s: %v", op, out["errors"])
	}
	d, _ := out["data"].(map[string]any)
	return d
}

// at walks a path such as "viewer.user.follower_requests_received.edges.0.node".
func at(v any, path string) any {
	for _, k := range strings.Split(path, ".") {
		switch t := v.(type) {
		case map[string]any:
			v = t[k]
		case []any:
			var i int
			if _, err := fmt.Sscan(k, &i); err != nil || i >= len(t) {
				return nil
			}
			v = t[i]
		default:
			return nil
		}
	}
	return v
}

// checkShape reports values whose JSON kind differs from what callers read.
func checkShape(path string, got, want any, bad *[]string) {
	if got == nil {
		return
	}
	switch w := want.(type) {
	case map[string]any:
		if len(w) == 0 {
			return // reached, but no field of it could be recovered
		}
		m, ok := got.(map[string]any)
		if !ok {
			*bad = append(*bad, fmt.Sprintf("%s: %T, want object", path, got))
			return
		}
		for k, sub := range w {
			checkShape(path+"."+k, m[k], sub, bad)
		}
	case shape:
		checkShape(path, got, map[string]any(w), bad)
	case []any:
		l, ok := got.([]any)
		if !ok {
			*bad = append(*bad, fmt.Sprintf("%s: %T, want list", path, got))
			return
		}
		if len(w) > 0 {
			for _, e := range l {
				checkShape(path+"[]", e, w[0], bad)
			}
		}
	case string:
		// "x" marks a read whose type is unknown, often a list of strings.
		_, isObj := got.(map[string]any)
		_, isList := got.([]any)
		if w != "x" && w != "b" && (isObj || isList) {
			*bad = append(*bad, fmt.Sprintf("%s: %T, want scalar %q", path, got, w))
		}
	}
}

// Runs every operation as a populated user, with no arguments and with
// generic ones, and compares the answer with the fields the callers read.
func TestEveryOperation(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	for _, e := range [][2]string{{w.a.ID, w.b.ID}, {w.b.ID, w.a.ID}, {w.c.ID, w.a.ID}} {
		if err := w.st.AddEdge(ctx, e[0], e[1], store.EdgeFollow); err != nil {
			t.Fatal(err)
		}
	}
	g, err := w.st.CreateGroup(ctx, store.Group{Name: "G", Creator: w.a.ID, IsPublic: true}, []string{w.b.ID})
	if err != nil {
		t.Fatal(err)
	}
	p, err := w.st.EnsureParty(ctx, g.ID, w.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []store.User{w.a, w.b} {
		if _, err := w.st.SetPresence(ctx, store.Presence{UserID: u.ID, AppID: w.app.ID, Destination: "lobby", Lobby: "L1", Joinable: true}); err != nil {
			t.Fatal(err)
		}
	}
	generic := map[string]any{"user_id": w.b.OculusID, "userId": w.b.OculusID, "user_ids": []string{w.b.OculusID}, "group_id": g.ID, "party_id": p.ID, "app_id": w.app.ID, "appID": w.app.ID,
		"package_name": w.app.PackageName, "package_names": []string{w.app.PackageName}, "entitlement_ids": []string{w.app.ID}, "query": "a", "device_serial": "SERIAL1", "serial": "SERIAL1", "first": 10}
	for name, op := range w.s.catalog {
		destructive := strings.Contains(name, "Delete") || strings.Contains(name, "Leave") || strings.Contains(name, "Remove") || strings.Contains(name, "Block") || strings.Contains(name, "Unfollow")
		for _, vars := range []any{map[string]any{}, generic} {
			if destructive && len(vars.(map[string]any)) > 0 {
				continue
			}
			out := w.raw(w.ta, name, vars)
			if out["errors"] != nil {
				t.Errorf("%s: %v", name, out["errors"])
				continue
			}
			if _, handled := w.s.handlers[name]; handled {
				continue
			}
			var bad []string
			checkShape(name, out["data"], op.Shape, &bad)
			for _, b := range bad {
				t.Error(b)
			}
		}
	}
	// Nothing may answer an anonymous caller with user data.
	for name := range w.s.catalog {
		out := w.raw("", name, generic)
		if b, _ := json.Marshal(out); strings.Contains(string(b), w.b.OculusID) || strings.Contains(string(b), "example.test\",\"") && strings.Contains(string(b), "@example.test") {
			t.Errorf("%s leaks user data to anonymous callers: %.200s", name, b)
		}
	}
}
