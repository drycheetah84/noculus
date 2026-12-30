package store

import (
	"context"
	"time"
)

// CreateAppSession is CreateSession for a token issued to one application.
func (s *Store) CreateAppSession(ctx context.Context, tokenHash []byte, userID, deviceID, kind, appID string, expires time.Time) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO sessions(token_hash,user_id,kind,device_id,app_id,expires_at) VALUES($1,NULLIF($2,'')::uuid,$3,NULLIF($4,''),$5,$6)`, tokenHash, userID, kind, deviceID, appID, expires)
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
	t, err := tx.Exec(ctx, `UPDATE users SET password_hash=$2 WHERE id=$1::uuid`, userID, hash)
	if err != nil {
		return err
	}
	if t.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at=now() WHERE user_id=$1::uuid AND revoked_at IS NULL AND token_hash IS DISTINCT FROM $2`, userID, keep); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// BlobInUse reports whether any row still refers to the content hash. Package
// parts are referenced by a telemetry event only.
func (s *Store) BlobInUse(ctx context.Context, sha string) (bool, error) {
	var used bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM binaries WHERE sha256=$1) OR EXISTS(SELECT 1 FROM app_assets WHERE sha256=$1) OR EXISTS(SELECT 1 FROM cloud_backups WHERE sha256=$1)
		OR EXISTS(SELECT 1 FROM ota_releases WHERE payload_sha256=$1 OR payload_path LIKE '%'||$1 OR properties_path LIKE '%'||$1)
		OR EXISTS(SELECT 1 FROM records WHERE data->>'sha256'=$1 OR data->>'thumb_sha256'=$1)
		OR EXISTS(SELECT 1 FROM telemetry_events WHERE source='appsafety_package_parts' AND event_name=$1)`, sha).Scan(&used)
	return used, err
}

// UsedBytes sums a user's uploaded media and backups.
func (s *Store) UsedBytes(ctx context.Context, user string) (int64, error) {
	var n int64
	err := s.Pool.QueryRow(ctx, `SELECT COALESCE((SELECT sum((data->>'size')::bigint) FROM records WHERE kind='media' AND user_id=$1::uuid AND data->>'size' ~ '^[0-9]+$'),0)::bigint
		+ COALESCE((SELECT sum(size) FROM cloud_backups WHERE user_id=$1::uuid),0)::bigint`, user).Scan(&n)
	return n, err
}

// AnyBackupByID ignores ownership; callers must have verified a signed link.
func (s *Store) AnyBackupByID(ctx context.Context, id string) (CloudBackup, error) {
	return scanBackup(s.Pool.QueryRow(ctx, `SELECT `+backupCols+` FROM cloud_backups WHERE id::text=$1 OR metadata->>'numeric_id'=$1`, id))
}

// TakeRecord atomically removes and returns a live record.
func (s *Store) TakeRecord(ctx context.Context, kind, id string) (Record, error) {
	return scanRecord(s.Pool.QueryRow(ctx, `DELETE FROM records WHERE kind=$1 AND id=$2 AND (expires_at IS NULL OR expires_at>now()) RETURNING `+recordCols, kind, id))
}

// PurgeSessions deletes sessions that expired or were revoked over a week ago.
func (s *Store) PurgeSessions(ctx context.Context) (int64, error) {
	t, err := s.Pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at < now()-interval '7 days' OR revoked_at < now()-interval '7 days'`)
	return t.RowsAffected(), err
}

// UserDevices lists the headsets a user owns.
func (s *Store) UserDevices(ctx context.Context, user string) ([]Device, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+deviceCols+` FROM devices WHERE user_id=$1::uuid ORDER BY registered_at DESC LIMIT 100`, user)
	return collect(rows, err, scanDevice)
}

// EndPresence takes the user offline at once.
func (s *Store) EndPresence(ctx context.Context, user string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE presence SET app_id='', destination='', lobby_session='', match_session='', deeplink='', joinable=FALSE, updated_at=now()-interval '1 day' WHERE user_id=$1::uuid`, user)
	return err
}

// MeetLobby records that everybody now in the presence's lobby met its user.
func (s *Store) MeetLobby(ctx context.Context, p Presence) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO social_edges(src,dst,kind)
		SELECT v.a, v.b, $4 FROM presence o, LATERAL (VALUES ($1::uuid, o.user_id), (o.user_id, $1::uuid)) v(a,b)
		WHERE o.app_id=$2 AND o.lobby_session=$3 AND o.user_id<>$1::uuid AND o.updated_at > now()-interval '5 minutes' ON CONFLICT DO NOTHING`, p.UserID, p.AppID, p.Lobby, EdgeMet)
	return err
}

func (s *Store) SetUserAdmin(ctx context.Context, user string, admin bool) error {
	return s.execOne(ctx, `UPDATE users SET is_admin=$2 WHERE id=$1::uuid`, user, admin)
}

// AppOwners is the set of users who have an app.
func (s *Store) AppOwners(ctx context.Context, app string) (map[string]bool, error) {
	rows, err := s.Pool.Query(ctx, `SELECT user_id::text FROM entitlements WHERE app_id=$1 AND active`, app)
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
