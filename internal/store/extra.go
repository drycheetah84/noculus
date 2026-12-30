package store

import (
	"context"
	"time"

	"github.com/quest-private/meta-backend/internal/database"
)

// CreateAppSession is CreateSession for a token issued to one application.
func (s *Store) CreateAppSession(ctx context.Context, tokenHash []byte, userID, deviceID, kind, appID string, expires time.Time) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO sessions(token_hash,user_id,kind,device_id,app_id,expires_at) VALUES(?1,NULLIF(?2,''),?3,NULLIF(?4,''),?5,?6)`, tokenHash, userID, kind, deviceID, appID, expires)
	return err
}

// ChangePassword replaces the hash and signs the user out everywhere except
// the session that made the change (keep may be nil).
func (s *Store) ChangePassword(ctx context.Context, userID, hash string, keep []byte) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	t, err := tx.Exec(ctx, `UPDATE users SET password_hash=?2 WHERE id=?1`, userID, hash)
	if err != nil {
		return err
	}
	if t.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at=now() WHERE user_id=?1 AND revoked_at IS NULL AND token_hash IS DISTINCT FROM ?2`, userID, keep); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// BlobInUse reports whether any row still refers to the content hash. Package
// parts are referenced by a telemetry event only.
func (s *Store) BlobInUse(ctx context.Context, sha string) (bool, error) {
	var used bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM binaries WHERE sha256=?1) OR EXISTS(SELECT 1 FROM app_assets WHERE sha256=?1) OR EXISTS(SELECT 1 FROM cloud_backups WHERE sha256=?1)
		OR EXISTS(SELECT 1 FROM ota_releases WHERE payload_sha256=?1 OR payload_path LIKE '%'||?1 OR properties_path LIKE '%'||?1)
		OR EXISTS(SELECT 1 FROM records WHERE data->>'sha256'=?1 OR data->>'thumb_sha256'=?1)
		OR EXISTS(SELECT 1 FROM telemetry_events WHERE source='appsafety_package_parts' AND event_name=?1)`, sha).Scan(&used)
	return used, err
}

// UsedBytes sums a user's uploaded media and backups.
func (s *Store) UsedBytes(ctx context.Context, user string) (int64, error) {
	var n int64
	err := s.Pool.QueryRow(ctx, `SELECT COALESCE((SELECT sum(CAST(data->>'size' AS INTEGER)) FROM records WHERE kind='media' AND user_id=?1 AND data->>'size' NOT GLOB '*[^0-9]*'),0)
		+ COALESCE((SELECT sum(size) FROM cloud_backups WHERE user_id=?1),0)`, user).Scan(&n)
	return n, err
}

// AnyBackupByID ignores ownership; callers must have verified a signed link.
func (s *Store) AnyBackupByID(ctx context.Context, id string) (CloudBackup, error) {
	return scanBackup(s.Pool.QueryRow(ctx, `SELECT `+backupCols+` FROM cloud_backups WHERE id=?1 OR CAST(metadata->>'numeric_id' AS TEXT)=?1`, id))
}

// TakeRecord atomically removes and returns a live record.
func (s *Store) TakeRecord(ctx context.Context, kind, id string) (Record, error) {
	return scanRecord(s.Pool.QueryRow(ctx, `DELETE FROM records WHERE kind=?1 AND id=?2 AND (expires_at IS NULL OR expires_at>now()) RETURNING `+recordCols, kind, id))
}

// PurgeSessions deletes sessions that expired or were revoked over a week ago.
func (s *Store) PurgeSessions(ctx context.Context) (int64, error) {
	t, err := s.Pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at < ago(604800) OR revoked_at < ago(604800)`)
	return t.RowsAffected(), err
}

// UserDevices lists the headsets a user owns.
func (s *Store) UserDevices(ctx context.Context, user string) ([]Device, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+deviceCols+` FROM devices WHERE user_id=?1 ORDER BY registered_at DESC LIMIT 100`, user)
	return collect(rows, err, scanDevice)
}

// EndPresence takes the user offline at once.
func (s *Store) EndPresence(ctx context.Context, user string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE presence SET app_id='', destination='', lobby_session='', match_session='', deeplink='', joinable=FALSE, updated_at=ago(86400) WHERE user_id=?1`, user)
	return err
}

// MeetLobby records that everybody now in the presence's lobby met its user.
func (s *Store) MeetLobby(ctx context.Context, p Presence) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO social_edges(src,dst,kind)
		SELECT ?1, o.user_id, ?4 FROM presence o WHERE o.app_id=?2 AND o.lobby_session=?3 AND o.user_id<>?1 AND o.updated_at > ago(300)
		UNION ALL SELECT o.user_id, ?1, ?4 FROM presence o WHERE o.app_id=?2 AND o.lobby_session=?3 AND o.user_id<>?1 AND o.updated_at > ago(300) ON CONFLICT DO NOTHING`, p.UserID, p.AppID, p.Lobby, EdgeMet)
	return err
}

func (s *Store) SetUserAdmin(ctx context.Context, user string, admin bool) error {
	return s.execOne(ctx, `UPDATE users SET is_admin=?2 WHERE id=?1`, user, admin)
}

// AppOwners is the set of users who have an app.
func (s *Store) AppOwners(ctx context.Context, app string) (map[string]bool, error) {
	rows, err := s.Pool.Query(ctx, `SELECT user_id FROM entitlements WHERE app_id=?1 AND active`, app)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// AppIDsOf is the set of apps somebody has.
func (s *Store) AppIDsOf(ctx context.Context, user string) (map[string]bool, error) {
	rows, err := s.Pool.Query(ctx, `SELECT app_id FROM entitlements WHERE user_id=?1 AND active`, user)
	l, err := collect(rows, err, func(r database.Row) (id string, err error) { return id, r.Scan(&id) })
	out := map[string]bool{}
	for _, id := range l {
		out[id] = true
	}
	return out, err
}

// SetRecordStatus changes the status of a record and nothing else.
func (s *Store) SetRecordStatus(ctx context.Context, kind, id, status string) error {
	return s.execOne(ctx, `UPDATE records SET status=?3, updated_at=now() WHERE kind=?1 AND id=?2`, kind, id, status)
}

// SetRecordReply stores the developer's answer to a review, "" removes it. The
// review keeps its date.
func (s *Store) SetRecordReply(ctx context.Context, id, reply string, at int64) error {
	if reply == "" {
		return s.execOne(ctx, `UPDATE records SET data=json_remove(data,'$.reply','$.replied_at') WHERE kind='app_review' AND id=?1`, id)
	}
	return s.execOne(ctx, `UPDATE records SET data=json_set(data,'$.reply',?2,'$.replied_at',?3) WHERE kind='app_review' AND id=?1`, id, reply, at)
}

func (s *Store) ForgetAppRequest(ctx context.Context, user, app string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM records WHERE kind='app_request' AND user_id=?1 AND subject=?2`, user, app)
	return err
}
