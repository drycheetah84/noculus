package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/quest-private/meta-backend/internal/database"
)

// Live is the release channel of everybody who isn't testing.
const Live = "LIVE"

// ---------- team ----------

type Teammate struct {
	User User
	Role string // owner | admin | developer
}

// TeamRole returns "" for people outside the team.
func (s *Store) TeamRole(ctx context.Context, app, user string) (string, error) {
	var r string
	err := s.Pool.QueryRow(ctx, `SELECT role FROM app_team WHERE app_id=?1 AND user_id=?2`, app, user).Scan(&r)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return r, err
}

func (s *Store) Team(ctx context.Context, app string) ([]Teammate, error) {
	us, err := s.usersWhere(ctx, `JOIN app_team t ON t.user_id=u.id WHERE t.app_id=?1 ORDER BY t.created_at`, app)
	out := []Teammate{}
	for _, u := range us {
		r, err := s.TeamRole(ctx, app, u.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, Teammate{u, r})
	}
	return out, err
}

// SetTeamRole adds somebody to the team, or changes their role. The team gets
// the app itself too.
func (s *Store) SetTeamRole(ctx context.Context, app, user, role string) error {
	return database.InTx(ctx, s.Pool, func(tx *database.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO app_team(app_id,user_id,role) VALUES(?1,?2,?3) ON CONFLICT (app_id,user_id) DO UPDATE SET role=EXCLUDED.role`, app, user, role); err != nil {
			return err
		}
		return grantTx(ctx, tx, app, user, "team")
	})
}

func (s *Store) LeaveTeam(ctx context.Context, app, user string) error {
	return database.InTx(ctx, s.Pool, func(tx *database.Tx) error {
		t, err := tx.Exec(ctx, `DELETE FROM app_team WHERE app_id=?1 AND user_id=?2 AND role<>'owner'`, app, user)
		if err != nil {
			return err
		}
		if t.RowsAffected() == 0 {
			return ErrNotFound
		}
		return releaseTx(ctx, tx, app, user)
	})
}

// grantTx gives the app to somebody who doesn't have it yet.
func grantTx(ctx context.Context, tx *database.Tx, app, user, source string) error {
	_, err := tx.Exec(ctx, `INSERT INTO entitlements(user_id,app_id,source,active) VALUES(?1,?2,?3,TRUE)
		ON CONFLICT (user_id,app_id) DO UPDATE SET active=TRUE, source=EXCLUDED.source, channel='LIVE', granted_at=now() WHERE NOT active`, user, app, source)
	return err
}

// releaseTx puts somebody who left the team or a channel back on LIVE when
// they may not use their channel any more, and takes back an app they only had
// for that reason.
func releaseTx(ctx context.Context, tx *database.Tx, app, user string) error {
	if _, err := tx.Exec(ctx, `UPDATE entitlements AS e SET channel='LIVE' WHERE e.app_id=?1 AND e.user_id=?2 AND NOT `+mayUse, app, user); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE entitlements SET active=FALSE WHERE app_id=?1 AND user_id=?2 AND source IN ('team','test')
		AND NOT EXISTS (SELECT 1 FROM app_team t WHERE t.app_id=?1 AND t.user_id=?2)
		AND NOT EXISTS (SELECT 1 FROM channel_testers t WHERE t.app_id=?1 AND t.user_id=?2 AND t.state='joined')`, app, user)
	return err
}

// mayUse is whether the owner of entitlement e may use the channel it names.
const mayUse = `EXISTS (SELECT 1 FROM release_channels c WHERE c.app_id=e.app_id AND c.name=e.channel AND (c.is_public
	OR EXISTS (SELECT 1 FROM app_team t WHERE t.app_id=e.app_id AND t.user_id=e.user_id)
	OR EXISTS (SELECT 1 FROM channel_testers t WHERE t.app_id=e.app_id AND t.channel=c.name AND t.user_id=e.user_id AND t.state='joined')))`

func (s *Store) appsWhere(ctx context.Context, tail string, args ...any) ([]App, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+appCols+` FROM apps `+tail, args...)
	return collect(rows, err, scanApp)
}

func (s *Store) AppsOfTeam(ctx context.Context, user string) ([]App, error) {
	return s.appsWhere(ctx, `WHERE id IN (SELECT app_id FROM app_team WHERE user_id=?1) ORDER BY display_name COLLATE NOCASE`, user)
}

func (s *Store) AppsInReview(ctx context.Context) ([]App, error) {
	return s.appsWhere(ctx, `WHERE review='pending' ORDER BY updated_at`)
}

// SetReview records where the review of an app stands. Approving publishes it.
func (s *Store) SetReview(ctx context.Context, app, review, note string) error {
	return s.execOne(ctx, `UPDATE apps SET review=?2, review_note=?3, published=(?2='approved'), updated_at=now() WHERE id=?1`, app, review, note)
}

// DeleteApp removes an app and everything about it. The files of its builds
// are left to the blob collector.
func (s *Store) DeleteApp(ctx context.Context, app string) error {
	return database.InTx(ctx, s.Pool, func(tx *database.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO records(id,kind,subject,status,data) SELECT DISTINCT 'release:'||sha256,'blob_release',sha256,'',json_object('path',blob_path)
			FROM (SELECT sha256,blob_path FROM binaries WHERE app_id=?1 UNION SELECT sha256,blob_path FROM app_assets WHERE app_id=?1) WHERE TRUE ON CONFLICT DO NOTHING`, app); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM records WHERE subject=?1 AND kind IN ('app_review','app_request')`, app); err != nil {
			return err
		}
		t, err := tx.Exec(ctx, `DELETE FROM apps WHERE id=?1`, app)
		if err == nil && t.RowsAffected() == 0 {
			err = ErrNotFound
		}
		return err
	})
}

// ---------- builds ----------

// Builds lists every build of an app, the newest first.
func (s *Store) Builds(ctx context.Context, app string) ([]Binary, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+binaryCols+` FROM binaries WHERE app_id=?1 ORDER BY version_code DESC, created_at DESC`, app)
	return collect(rows, err, scanBinary)
}

// BuildBytes is the space that one developer's builds take.
func (s *Store) BuildBytes(ctx context.Context, user string) (int64, error) {
	var n int64
	err := s.Pool.QueryRow(ctx, `SELECT COALESCE(sum(size),0) FROM binaries WHERE uploaded_by=?1`, user).Scan(&n)
	return n, err
}

// DeleteBuild removes a build that no channel offers.
func (s *Store) DeleteBuild(ctx context.Context, app, id string) error {
	return database.InTx(ctx, s.Pool, func(tx *database.Tx) error {
		b, err := scanBinary(tx.QueryRow(ctx, `SELECT `+binaryCols+` FROM binaries WHERE id=?1 AND app_id=?2`, id, app))
		if err != nil {
			return err
		}
		var used bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM apps WHERE id=?1 AND latest_binary_id=?2) OR EXISTS(SELECT 1 FROM release_channels WHERE app_id=?1 AND binary_id=?2)`, app, id).Scan(&used); err != nil {
			return err
		}
		if used {
			return ErrConflict
		}
		if _, err := tx.Exec(ctx, `INSERT INTO records(id,kind,subject,status,data) VALUES('release:'||?1,'blob_release',?1,'',json_object('path',?2)) ON CONFLICT DO NOTHING`, b.SHA256, b.BlobPath); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM binaries WHERE id=?1`, id)
		return err
	})
}

// ---------- release channels ----------

type ReleaseChannel struct {
	Name     string
	BinaryID string
	Public   bool
	Testers  int // people who joined
}

func scanChannel(row database.Row) (ReleaseChannel, error) {
	var c ReleaseChannel
	err := row.Scan(&c.Name, &c.BinaryID, &c.Public, &c.Testers)
	return c, notFound(err)
}

const channelCols = `c.name, c.binary_id, c.is_public, (SELECT count(*) FROM channel_testers t WHERE t.app_id=c.app_id AND t.channel=c.name AND t.state='joined')`

// ReleaseChannels lists the channels of an app without LIVE: the usual ones in the
// order in which builds move through them, then the app's own.
func (s *Store) ReleaseChannels(ctx context.Context, app string) ([]ReleaseChannel, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+channelCols+` FROM release_channels c WHERE c.app_id=?1 ORDER BY instr('RC   BETA ALPHA',c.name)=0, instr('RC   BETA ALPHA',c.name), c.name`, app)
	return collect(rows, err, scanChannel)
}

func (s *Store) ReleaseChannel(ctx context.Context, app, name string) (ReleaseChannel, error) {
	return scanChannel(s.Pool.QueryRow(ctx, `SELECT `+channelCols+` FROM release_channels c WHERE c.app_id=?1 AND c.name=?2`, app, name))
}

func (s *Store) AddReleaseChannel(ctx context.Context, app, name string) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO release_channels(app_id,name) VALUES(?1,?2)`, app, name)
	if IsDuplicate(err) {
		return ErrConflict
	}
	return err
}

func (s *Store) SetChannelBuild(ctx context.Context, app, name, binary string) error {
	return s.execOne(ctx, `UPDATE release_channels SET binary_id=?3 WHERE app_id=?1 AND name=?2`, app, name, binary)
}

// SetChannelPublic opens a channel to everybody, or closes it again. People
// who picked it while it was open and weren't invited go back to LIVE.
func (s *Store) SetChannelPublic(ctx context.Context, app, name string, public bool) error {
	return s.leaveChannel(ctx, app, name, func(tx *database.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE release_channels SET is_public=?3 WHERE app_id=?1 AND name=?2`, app, name, public)
		return err
	})
}

func (s *Store) DeleteReleaseChannel(ctx context.Context, app, name string) error {
	return s.leaveChannel(ctx, app, name, func(tx *database.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM release_channels WHERE app_id=?1 AND name=?2`, app, name)
		return err
	})
}

// leaveChannel makes a change to a channel and then releases everybody on it
// who may not use it any more.
func (s *Store) leaveChannel(ctx context.Context, app, name string, change func(*database.Tx) error) error {
	return database.InTx(ctx, s.Pool, func(tx *database.Tx) error {
		rows, err := tx.Query(ctx, `SELECT user_id FROM entitlements WHERE app_id=?1 AND channel=?2 UNION SELECT user_id FROM channel_testers WHERE app_id=?1 AND channel=?2`, app, name)
		people, err := collect(rows, err, func(r database.Row) (id string, err error) { return id, r.Scan(&id) })
		if err != nil {
			return err
		}
		if err := change(tx); err != nil {
			return err
		}
		for _, u := range people {
			if err := releaseTx(ctx, tx, app, u); err != nil {
				return err
			}
		}
		return nil
	})
}

type Tester struct {
	User  User
	State string // invited | joined
}

func (s *Store) Testers(ctx context.Context, app, channel string) ([]Tester, error) {
	out := []Tester{}
	for _, state := range []string{"joined", "invited"} {
		us, err := s.usersWhere(ctx, `JOIN channel_testers t ON t.user_id=u.id WHERE t.app_id=?1 AND t.channel=?2 AND t.state=?3 AND NOT u.disabled ORDER BY t.created_at`, app, channel, state)
		if err != nil {
			return nil, err
		}
		for _, u := range us {
			out = append(out, Tester{u, state})
		}
	}
	return out, nil
}

// InviteTester reports whether the invitation is new.
func (s *Store) InviteTester(ctx context.Context, app, channel, user string) (bool, error) {
	t, err := s.Pool.Exec(ctx, `INSERT INTO channel_testers(app_id,channel,user_id,state) VALUES(?1,?2,?3,'invited') ON CONFLICT DO NOTHING`, app, channel, user)
	return t.RowsAffected() > 0, err
}

func (s *Store) RemoveTester(ctx context.Context, app, channel, user string) error {
	return database.InTx(ctx, s.Pool, func(tx *database.Tx) error {
		t, err := tx.Exec(ctx, `DELETE FROM channel_testers WHERE app_id=?1 AND channel=?2 AND user_id=?3`, app, channel, user)
		if err != nil {
			return err
		}
		if t.RowsAffected() == 0 {
			return ErrNotFound
		}
		return releaseTx(ctx, tx, app, user)
	})
}

type TestInvite struct {
	App     App
	Channel string
	At      time.Time
}

// TestInvites lists the invitations somebody hasn't answered.
func (s *Store) TestInvites(ctx context.Context, user string) ([]TestInvite, error) {
	rows, err := s.Pool.Query(ctx, `SELECT app_id, channel, created_at FROM channel_testers WHERE user_id=?1 AND state='invited' ORDER BY created_at DESC`, user)
	out, err := collect(rows, err, func(r database.Row) (t TestInvite, err error) { return t, r.Scan(&t.App.ID, &t.Channel, &t.At) })
	for i := range out {
		if out[i].App, err = s.AppByID(ctx, out[i].App.ID); err != nil {
			return nil, err
		}
	}
	return out, err
}

// UseChannel switches somebody to a channel they were invited to, that is
// public or whose app they work on, or back to LIVE. Whoever doesn't have the
// app yet gets it with the channel. It returns ErrNotFound for other channels.
func (s *Store) UseChannel(ctx context.Context, app, user, channel string) error {
	return database.InTx(ctx, s.Pool, func(tx *database.Tx) error {
		if channel == Live {
			t, err := tx.Exec(ctx, `UPDATE entitlements SET channel='LIVE' WHERE app_id=?1 AND user_id=?2 AND active`, app, user)
			if err == nil && t.RowsAffected() == 0 {
				err = ErrNotFound
			}
			return err
		}
		// A public channel makes a tester of whoever picks it.
		if _, err := tx.Exec(ctx, `INSERT INTO channel_testers(app_id,channel,user_id,state) SELECT app_id,name,?3,'joined' FROM release_channels c WHERE app_id=?1 AND name=?2
			AND (is_public OR EXISTS (SELECT 1 FROM channel_testers t WHERE t.app_id=?1 AND t.channel=?2 AND t.user_id=?3))
			ON CONFLICT (app_id,channel,user_id) DO UPDATE SET state='joined'`, app, channel, user); err != nil {
			return err
		}
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM channel_testers WHERE app_id=?1 AND channel=?2 AND user_id=?3 AND state='joined')
			OR (EXISTS(SELECT 1 FROM app_team WHERE app_id=?1 AND user_id=?3) AND EXISTS(SELECT 1 FROM release_channels WHERE app_id=?1 AND name=?2))`, app, channel, user).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		if err := grantTx(ctx, tx, app, user, "test"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE entitlements SET channel=?3 WHERE app_id=?1 AND user_id=?2`, app, user, channel)
		return err
	})
}

// UsableChannels names the channels somebody may switch to, without LIVE.
func (s *Store) UsableChannels(ctx context.Context, app, user string) ([]ReleaseChannel, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+channelCols+` FROM release_channels c WHERE c.app_id=?1 AND (c.is_public
		OR EXISTS (SELECT 1 FROM app_team t WHERE t.app_id=?1 AND t.user_id=?2)
		OR EXISTS (SELECT 1 FROM channel_testers t WHERE t.app_id=?1 AND t.channel=c.name AND t.user_id=?2 AND t.state='joined')) ORDER BY c.name`, app, user)
	return collect(rows, err, scanChannel)
}

// ChannelOf returns the channel somebody gets an app from.
func (s *Store) ChannelOf(ctx context.Context, app, user string) (string, error) {
	var name string
	err := s.Pool.QueryRow(ctx, `SELECT e.channel FROM entitlements e WHERE e.app_id=?1 AND e.user_id=?2 AND e.active AND `+mayUse, app, user).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return Live, nil
	}
	return name, err
}

// AppFor returns the app with the build of the user's channel in place of the
// one on LIVE. A channel without a build gives the one on LIVE.
func (s *Store) AppFor(ctx context.Context, a App, user string) (App, error) {
	if user == "" {
		return a, nil
	}
	name, err := s.ChannelOf(ctx, a.ID, user)
	if err != nil || name == Live {
		return a, err
	}
	return s.AppOnChannel(ctx, a, name)
}

// AppOnChannel is AppFor for a given channel.
func (s *Store) AppOnChannel(ctx context.Context, a App, name string) (App, error) {
	if name == Live {
		return a, nil
	}
	b, err := scanBinary(s.Pool.QueryRow(ctx, `SELECT `+binaryCols+` FROM binaries WHERE id=(SELECT binary_id FROM release_channels WHERE app_id=?1 AND name=?2)`, a.ID, name))
	if errors.Is(err, ErrNotFound) {
		return a, nil
	}
	if err == nil {
		a.LatestBinaryID, a.Version, a.VersionCode = b.ID, b.Version, b.VersionCode
	}
	return a, err
}

// ---------- statistics ----------

type DayCount struct {
	Day   string `json:"day"` // 2026-12-31
	Count int    `json:"count"`
}

// AppStats are numbers about an app. Launches are known for 30 days.
type AppStats struct {
	Owners   int        `json:"owners"`
	Players  int        `json:"players"` // different people in 30 days
	Launches int        `json:"launches"`
	Daily    []DayCount `json:"daily_players"`
	Gained   []DayCount `json:"new_owners"`
}

func (s *Store) AppStats(ctx context.Context, app string) (AppStats, error) {
	var a AppStats
	err := s.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM entitlements WHERE app_id=?1 AND active),
		(SELECT count(DISTINCT user_id) FROM records WHERE kind='presence_history' AND subject=?1 AND created_at>ago(2592000)),
		(SELECT count(*) FROM records WHERE kind='presence_history' AND subject=?1 AND created_at>ago(2592000))`, app).Scan(&a.Owners, &a.Players, &a.Launches)
	if err != nil {
		return a, err
	}
	for _, q := range []struct {
		to  *[]DayCount
		sql string
	}{
		{&a.Daily, `SELECT substr(created_at,1,10) d, count(DISTINCT user_id) FROM records WHERE kind='presence_history' AND subject=?1 AND created_at>ago(2592000) GROUP BY d`},
		{&a.Gained, `SELECT substr(granted_at,1,10) d, count(*) FROM entitlements WHERE app_id=?1 AND active AND granted_at>ago(2592000) GROUP BY d`},
	} {
		rows, err := s.Pool.Query(ctx, q.sql, app)
		got, err := collect(rows, err, func(r database.Row) (d DayCount, err error) { return d, r.Scan(&d.Day, &d.Count) })
		if err != nil {
			return a, err
		}
		by := map[string]int{}
		for _, d := range got {
			by[d.Day] = d.Count
		}
		for i := 29; i >= 0; i-- { // days without anybody count too
			day := time.Now().UTC().AddDate(0, 0, -i).Format(time.DateOnly)
			*q.to = append(*q.to, DayCount{day, by[day]})
		}
	}
	return a, nil
}

// ---------- accounts ----------

type SignIn struct {
	ID, Kind, DeviceID string // ID is made for showing, it opens nothing
	Created            time.Time
	LastUsed           *time.Time
}

// SignIns lists where somebody is signed in with their account.
func (s *Store) SignIns(ctx context.Context, user string) ([]SignIn, error) {
	rows, err := s.Pool.Query(ctx, `SELECT lower(hex(substr(token_hash,1,8))), kind, COALESCE(device_id,''), created_at, last_used_at FROM sessions
		WHERE user_id=?1 AND revoked_at IS NULL AND expires_at>now() ORDER BY COALESCE(last_used_at,created_at) DESC LIMIT 200`, user)
	return collect(rows, err, func(r database.Row) (x SignIn, err error) {
		return x, r.Scan(&x.ID, &x.Kind, &x.DeviceID, &x.Created, &x.LastUsed)
	})
}

func (s *Store) EndSignIn(ctx context.Context, user, id string) error {
	return s.execOne(ctx, `UPDATE sessions SET revoked_at=now() WHERE user_id=?1 AND lower(hex(substr(token_hash,1,8)))=?2 AND revoked_at IS NULL`, user, id)
}
