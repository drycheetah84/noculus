package store

import (
	"context"

	"github.com/quest-private/meta-backend/internal/database"
)

// SoleOwnerOf lists the names of apps that nobody else owns.
func (s *Store) SoleOwnerOf(ctx context.Context, user string) (names []string, err error) {
	rows, err := s.Pool.Query(ctx, `SELECT a.display_name FROM apps a JOIN app_team t ON t.app_id=a.id AND t.user_id=?1 AND t.role='owner'
		WHERE NOT EXISTS (SELECT 1 FROM app_team o WHERE o.app_id=a.id AND o.role='owner' AND o.user_id<>?1) ORDER BY 1`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		names = append(names, n)
	}
	return names, rows.Err()
}

// DeleteUser removes an account with everything that belongs to it. Files go
// once nobody else uses them.
func (s *Store) DeleteUser(ctx context.Context, user string) error {
	return database.InTx(ctx, s.Pool, func(tx *database.Tx) error {
		if err := leaveTx(ctx, tx, user); err != nil {
			return err
		}
		for _, q := range []string{
			`INSERT INTO records(id,kind,subject,status,data) SELECT DISTINCT 'release:'||(data->>'sha256'),'blob_release',data->>'sha256','',json_object('path',data->>'path')
				FROM records WHERE user_id=?1 AND data->>'sha256' IS NOT NULL AND data->>'path' IS NOT NULL ON CONFLICT DO NOTHING`,
			`INSERT INTO records(id,kind,subject,status,data) SELECT DISTINCT 'release:'||sha256,'blob_release',sha256,'',json_object('path',blob_path)
				FROM cloud_backups WHERE user_id=?1 AND sha256<>'' ON CONFLICT DO NOTHING`,
			// Headsets keep their keys, but not whose they were.
			`DELETE FROM sessions WHERE user_id=?1 OR device_id IN (SELECT id FROM devices WHERE user_id=?1)`,
			`DELETE FROM social_groups WHERE is_direct AND id IN (SELECT group_id FROM social_group_members WHERE user_id=?1)`,
			`DELETE FROM users WHERE id=?1`,
		} {
			if _, err := tx.Exec(ctx, q, user); err != nil {
				return err
			}
		}
		return nil
	})
}
