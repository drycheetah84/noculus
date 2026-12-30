package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/quest-private/meta-backend/internal/database"
)

var ctx = context.Background()

func open(t *testing.T, path string) *Store {
	t.Helper()
	db, err := database.Open(ctx, path)
	must(t, err)
	t.Cleanup(db.Close)
	return New(db)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func user(t *testing.T, s *Store, name string) User {
	t.Helper()
	u, err := s.CreateUser(ctx, name+"@example.test", name, "", "hash", false)
	must(t, err)
	return u
}

func TestFileIsPrivateAndKeepsItsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new folder?", "a b.db")
	db, err := database.Open(ctx, path)
	must(t, err)
	must(t, db.Ping(ctx))
	u := user(t, New(db), "alice")
	for _, p := range []string{path, path + "-wal"} {
		if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", p, st, err)
		}
	}
	db.Close()
	got, err := open(t, path).UserByID(ctx, u.ID)
	must(t, err)
	if got != u || time.Since(got.CreatedAt) > time.Minute || time.Since(got.CreatedAt) < 0 {
		t.Fatalf("%+v is not %+v", got, u)
	}
}

func TestUsers(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "x.db"))
	a, b := user(t, s, "alice"), user(t, s, "Élodie")
	if _, err := s.CreateUser(ctx, "ALICE@example.test", "other", "", "h", false); !errors.Is(err, ErrConflict) {
		t.Fatalf("second account with the same email: %v", err)
	}
	if err := s.UpdateUserNames(ctx, b.ID, "alice", ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("taken name: %v", err)
	}
	must(t, s.UpdateUserNames(ctx, a.ID, "", "Alice 100%"))
	if l, err := s.ListUsers(ctx, 0); err != nil || len(l) != 2 || l[0].ID != b.ID {
		t.Fatal(l, err)
	}
	if u, err := s.UserByUsername(ctx, "@éLODIE"); err != nil || u.ID != b.ID {
		t.Fatal(u, err)
	}
	for q, want := range map[string]int{"ALI": 1, "100%": 1, "0_%": 0, "éLO": 1, "": 1} {
		viewer := b.ID
		if q == "éLO" {
			viewer = a.ID
		}
		if l, err := s.SearchUsers(ctx, viewer, q, 10); err != nil || len(l) != want {
			t.Errorf("search %q: %v %v", q, l, err)
		}
	}
	if _, err := s.UserByID(ctx, "not an id"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	must(t, s.SetUserDisabled(ctx, a.ID, true))
	if u, _ := s.UserByID(ctx, a.ID); !u.Disabled || u.DisplayName != "Alice 100%" {
		t.Fatal(u)
	}
	// A row that points to nothing is refused.
	if err := s.AddEdge(ctx, a.ID, "nobody", EdgeFollow); err == nil || IsDuplicate(err) {
		t.Fatalf("edge to nobody: %v", err)
	}
}

func TestSessionsExpire(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "x.db"))
	a := user(t, s, "alice")
	for i, d := range []time.Duration{time.Hour, -time.Second, -8 * 24 * time.Hour} {
		must(t, s.CreateSession(ctx, []byte{byte(i), 0xff, 0}, a.ID, "", "user", time.Now().Add(d)))
		if _, err := s.SessionByHash(ctx, []byte{byte(i), 0xff, 0}); (err == nil) != (i == 0) {
			t.Errorf("%v: %v", d, err)
		}
	}
	if n, err := s.PurgeSessions(ctx); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	must(t, s.ChangePassword(ctx, a.ID, "new", nil))
	if _, err := s.SessionByHash(ctx, []byte{0, 0xff, 0}); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestDevices(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "x.db"))
	a, b := user(t, s, "alice"), user(t, s, "bob")
	d, err := s.CreateDevice(ctx, "", "S1", "", nil)
	must(t, err)
	must(t, s.UpdateDeviceSocSerial(ctx, d.ID, "soc"))
	if got, err := s.DeviceByEntID(ctx, d.DeviceEntID); err != nil || got.SocSerial != "soc" || string(got.Metadata) != "{}" {
		t.Fatal(got, err)
	}
	for u, want := range map[string]bool{a.ID: true, b.ID: false} {
		if u == b.ID {
			continue
		}
		if ok, err := s.ClaimDevice(ctx, d.ID, u); err != nil || ok != want {
			t.Fatal(ok, err)
		}
	}
	if ok, err := s.ClaimDevice(ctx, d.ID, b.ID); err != nil || ok {
		t.Fatal("claimed from its owner", err)
	}
	must(t, s.AddDeviceUser(ctx, d.ID, b.ID, "x"))
	if l, err := s.DeviceUsers(ctx, d.ID); err != nil || len(l) != 2 || !l[0].IsOwner || l[0].ID != a.ID || l[1].IsOwner {
		t.Fatal(l, err)
	}
	must(t, s.RemoveDeviceUser(ctx, d.ID, b.ID))
	if on, err := s.UserOnDevice(ctx, d.ID, b.ID); err != nil || on {
		t.Fatal(on, err)
	}
	cert := DeviceCertificate{DeviceID: d.ID, FingerprintSHA256: "f", SerialHex: "1", ExpiresAt: time.Now().Add(time.Hour)}
	must(t, s.AddDeviceCertificate(ctx, cert))
	if err := s.AddDeviceCertificate(ctx, cert); !IsDuplicate(err) {
		t.Fatal(err)
	}
	must(t, s.RevokeDeviceCertificate(ctx, "f"))
	if l, err := s.RevokedCertificates(ctx); err != nil || len(l) != 1 || l[0].RevokedAt == nil {
		t.Fatal(l, err)
	}
	if ch, err := s.DeviceOTAChannel(ctx, d.ID); err != nil || ch != "stable" {
		t.Fatal(ch, err)
	}
	must(t, s.SetDeviceOTAChannel(ctx, d.ID, "beta"))
	if err := s.SetDeviceOTAChannel(ctx, "none", "beta"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestOTAReleases(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "x.db"))
	must(t, s.EnsureChannel(ctx, "beta", "Try it"))
	must(t, s.EnsureChannel(ctx, "beta", ""))
	if l, err := s.ListChannels(ctx); err != nil || len(l) != 2 || l[0].Description != "Try it" {
		t.Fatal(l, err)
	}
	var ids []string
	for i, v := range []int64{53145330037100520, 9, 53145330037100521} {
		r, err := s.CreateOTARelease(ctx, OTARelease{Version: fmt.Sprint(v), TargetVersion: v, PayloadPath: "p", PayloadSHA256: "s", PayloadSize: 10, PayloadOffset: 4, PayloadHeaders: []string{"A=1"}, Published: i != 2})
		must(t, err)
		if r.TargetVersion != v || r.PayloadBytes != 6 || len(r.PayloadHeaders) != 1 {
			t.Fatalf("%+v", r)
		}
		ids = append(ids, r.ID)
	}
	if r, err := s.LatestOTARelease(ctx, ""); err != nil || r.ID != ids[0] {
		t.Fatal(r, err)
	}
	must(t, s.SetOTAReleasePublished(ctx, ids[2], true))
	if r, err := s.LatestOTARelease(ctx, "stable"); err != nil || r.ID != ids[2] {
		t.Fatal(r, err)
	}
	must(t, s.DeleteOTARelease(ctx, ids[2]))
	if _, err := s.OTAReleaseByID(ctx, ids[2]); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if l, err := s.ListOTAReleases(ctx, "", true); err != nil || len(l) != 2 || l[0].ID != ids[0] {
		t.Fatal(l, err)
	}
}

func TestAppsBackupsAndFlags(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "x.db"))
	a := user(t, s, "alice")
	app, err := s.CreateApp(ctx, App{PackageName: "com.a", DisplayName: "zebra"})
	must(t, err)
	_, err = s.CreateApp(ctx, App{PackageName: "com.b", DisplayName: "Yak"})
	must(t, err)
	if _, err := s.CreateApp(ctx, App{PackageName: "com.a"}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if l, err := s.ListApps(ctx, false); err != nil || len(l) != 2 || l[0].DisplayName != "Yak" {
		t.Fatal(l, err)
	}
	must(t, s.GrantEntitlement(ctx, a.ID, app.ID, ""))
	must(t, s.TouchEntitlement(ctx, a.ID, app.ID))
	if l, err := s.ListEntitlements(ctx, a.ID); err != nil || len(l) != 1 || l[0].LastUsedAt == nil {
		t.Fatal(l, err)
	}
	if o, err := s.AppOwners(ctx, app.ID); err != nil || !o[a.ID] {
		t.Fatal(o, err)
	}
	bin, err := s.CreateBinary(ctx, Binary{AppID: app.ID, SHA256: "b"})
	must(t, err)
	_, err = s.CreateAsset(ctx, AppAsset{AppID: app.ID, BinaryID: bin.ID, Filename: "x", SHA256: "asset"})
	must(t, err)
	for sha, want := range map[string]bool{"b": true, "asset": true, "none": false} {
		if used, err := s.BlobInUse(ctx, sha); err != nil || used != want {
			t.Errorf("%s: %v %v", sha, used, err)
		}
	}

	b, err := s.CreateBackup(ctx, CloudBackup{UserID: a.ID, AppID: app.ID, Size: 5})
	must(t, err)
	_, err = s.UpdateBackup(ctx, a.ID, b.ID, 7, "s", "p", []byte(`{"numeric_id":12345678901234567}`))
	must(t, err)
	if got, err := s.AnyBackupByID(ctx, "12345678901234567"); err != nil || got.ID != b.ID {
		t.Fatal(got, err)
	}
	for i, size := range []any{100, "20", "x", nil, 1.5} {
		_, err := s.PutRecord(ctx, Record{ID: fmt.Sprint("m", i), Kind: "media", UserID: a.ID, Data: map[string]any{"size": size}}, 0)
		must(t, err)
	}
	if n, err := s.UsedBytes(ctx, a.ID); err != nil || n != 127 {
		t.Fatal(n, err)
	}

	must(t, s.SetFeatureFlag(ctx, "f", []byte("1")))
	must(t, s.SetFeatureFlag(ctx, "f", []byte(`{"on":true}`)))
	if f, err := s.FeatureFlags(ctx); err != nil || string(f["f"]) != `{"on":true}` {
		t.Fatal(f, err)
	}
	must(t, s.InsertUnknownOperation(ctx, "1", "Op", "", []byte(`{"a":1}`)))
	if n, err := s.CountUnknownOperations(ctx); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if l, err := s.ListUnknownOperations(ctx, 0); err != nil || len(l) != 1 || string(l[0].Variables) != `{"a":1}` {
		t.Fatal(l, err)
	}
	s.Audit(ctx, "a", "b", "c", nil)
}

func TestExpiredRecordsReleaseTheirFiles(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "x.db"))
	file := map[string]any{"sha256": "abc", "path": "ab/abc"}
	for id, ttl := range map[string]time.Duration{"r1": time.Millisecond, "r2": time.Millisecond, "r3": time.Hour} {
		_, err := s.PutRecord(ctx, Record{ID: id, Kind: "upload", Data: file}, ttl)
		must(t, err)
	}
	time.Sleep(5 * time.Millisecond)
	if n, err := s.PurgeExpiredRecords(ctx); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	l, err := s.Records(ctx, "blob_release", "", "abc", 10)
	if err != nil || len(l) != 1 || l[0].Data["path"] != "ab/abc" {
		t.Fatal(l, err)
	}
	if l, err := s.Records(ctx, "upload", "", "", 10); err != nil || len(l) != 1 || l[0].ID != "r3" {
		t.Fatal(l, err)
	}
}

func TestGroupsAndParties(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "x.db"))
	a, b := user(t, s, "alice"), user(t, s, "bob")
	must(t, s.AddEdge(ctx, a.ID, b.ID, EdgeFollowRequest))
	if seen, err := s.EdgeSeen(ctx, a.ID, b.ID, EdgeFollowRequest); err != nil || seen {
		t.Fatal(seen, err)
	}
	g, err := s.CreateGroup(ctx, Group{Name: "G", Creator: a.ID}, []string{b.ID, a.ID})
	must(t, err)
	if l, err := s.GroupUsers(ctx, g.ID, "admin", "member"); err != nil || len(l) != 2 {
		t.Fatal(l, err)
	}
	p, err := s.EnsureParty(ctx, g.ID, a.ID)
	must(t, err)
	must(t, s.SetPartyJoinPolicy(ctx, p.ID, "ANYONE"))
	must(t, s.InviteToParty(ctx, p.ID, b.ID, a.ID))
	must(t, s.CancelPartyInvite(ctx, p.ID, b.ID))
	if l, err := s.InvitedParties(ctx, b.ID); err != nil || len(l) != 0 {
		t.Fatal(l, err)
	}
	must(t, s.DeleteGroup(ctx, g.ID))
	if _, err := s.PartyByID(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the party outlived its group: %v", err)
	}
}

// Many people at once: nobody gets "database is locked", a party never has more
// people than it holds, and no score gets lost.
func TestManyAtOnce(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "x.db"))
	const n = 40
	users := make([]User, n)
	for i := range users {
		users[i] = user(t, s, fmt.Sprintf("user%d", i))
	}
	app, err := s.CreateApp(ctx, App{PackageName: "com.a", DisplayName: "A"})
	must(t, err)
	g, err := s.CreateGroup(ctx, Group{Creator: users[0].ID}, nil)
	must(t, err)
	party, err := s.EnsureParty(ctx, g.ID, users[0].ID)
	must(t, err)
	var wg sync.WaitGroup
	var mu sync.Mutex
	joined := 0
	for i, u := range users {
		wg.Go(func() {
			switch err := s.JoinParty(ctx, party.ID, u.ID); {
			case err == nil:
				mu.Lock()
				joined++
				mu.Unlock()
			case !errors.Is(err, ErrConflict):
				t.Error("join:", err)
			}
			l, err := s.EnsureLeaderboard(ctx, app.ID, "same")
			if err != nil {
				t.Error("leaderboard:", err)
				return
			}
			if _, _, err := s.SubmitScore(ctx, l, u.ID, int64(i), nil, "", false); err != nil {
				t.Error("score:", err)
			}
			for range 5 {
				if _, err := s.AdvanceAchievement(ctx, app.ID, users[0].ID, "steps", false, 1, ""); err != nil {
					t.Error("achievement:", err)
				}
				if _, err := s.AddMessage(ctx, g.ID, u.ID, "hi", ""); err != nil {
					t.Error("message:", err)
				}
				if _, err := s.Records(ctx, "x", "", "", 5); err != nil {
					t.Error("read:", err)
				}
			}
		})
	}
	wg.Wait()
	if joined != party.MaxSize {
		t.Errorf("%d joined a party for %d", joined, party.MaxSize)
	}
	l, err := s.EnsureLeaderboard(ctx, app.ID, "same")
	must(t, err)
	top, total, err := s.Scores(ctx, ScoreQuery{Board: l.ID, Offset: 1, Limit: 2})
	if err != nil || total != n || len(top) != 2 || top[0].Score != n-2 || top[0].Rank != 2 {
		t.Error(top, total, err)
	}
	if _, total, err := s.Scores(ctx, ScoreQuery{Board: l.ID, Users: []string{}, Limit: 2}); err != nil || total != 0 {
		t.Error("scores of nobody:", total, err)
	}
	if p, err := s.AchievementProgress(ctx, app.ID, users[0].ID, nil); err != nil || len(p) != 1 || p[0].Count != 5*n {
		t.Error(p, err)
	}
	must(t, s.ClearScores(ctx, l.ID))
}
