package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Data behind the Platform SDK (games' achievements, leaderboards, challenges,
// in-app products and destinations). Meta defines these per app in its
// developer dashboard. Here an admin can define them, and achievements and
// leaderboards that a game uses without a definition are created on first use,
// up to maxAutoDefined per app.

const maxAutoDefined = 500

// ErrLimit is returned when an app already has too many auto-created entries.
var ErrLimit = errors.New("limit reached")

type Achievement struct {
	AppID          string `json:"app_id"`
	APIName        string `json:"api_name"`
	Type           string `json:"type"`
	Target         int64  `json:"target"`
	BitfieldLength int    `json:"bitfield_length"`
	Title          string `json:"title"`
	Description    string `json:"description"`
	ImageURL       string `json:"image_url"`
}

type AchievementProgress struct {
	APIName    string
	Count      int64
	Bits       string
	UnlockedAt *time.Time
}

const achievementCols = `app_id, api_name, type, target, bitfield_length, title, description, image_url`

func scanAchievement(row pgx.Row) (Achievement, error) {
	var a Achievement
	err := row.Scan(&a.AppID, &a.APIName, &a.Type, &a.Target, &a.BitfieldLength, &a.Title, &a.Description, &a.ImageURL)
	return a, notFound(err)
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func collect[T any](rows pgx.Rows, err error, scan func(pgx.Row) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) PutAchievement(ctx context.Context, a Achievement) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO sdk_achievements(`+achievementCols+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (app_id,api_name) DO UPDATE SET type=EXCLUDED.type, target=EXCLUDED.target, bitfield_length=EXCLUDED.bitfield_length,
		title=EXCLUDED.title, description=EXCLUDED.description, image_url=EXCLUDED.image_url`,
		a.AppID, a.APIName, a.Type, a.Target, a.BitfieldLength, a.Title, a.Description, a.ImageURL)
	return err
}

func (s *Store) DeleteAchievement(ctx context.Context, app, name string) error {
	return s.execOne(ctx, `DELETE FROM sdk_achievements WHERE app_id=$1 AND api_name=$2`, app, name)
}

func (s *Store) execOne(ctx context.Context, q string, args ...any) error {
	t, err := s.Pool.Exec(ctx, q, args...)
	if err == nil && t.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// Achievements lists an app's definitions; names filters when not empty.
func (s *Store) Achievements(ctx context.Context, app string, names []string) ([]Achievement, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+achievementCols+` FROM sdk_achievements WHERE app_id=$1 AND (cardinality($2::text[])=0 OR api_name=ANY($2)) ORDER BY created_at, api_name`, app, nonNil(names))
	return collect(rows, err, scanAchievement)
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

func (s *Store) AchievementProgress(ctx context.Context, app, user string, names []string) ([]AchievementProgress, error) {
	rows, err := s.Pool.Query(ctx, `SELECT api_name, count, bits, unlocked_at FROM sdk_achievement_progress WHERE app_id=$1 AND user_id=$2::uuid AND (cardinality($3::text[])=0 OR api_name=ANY($3)) ORDER BY api_name`, app, user, nonNil(names))
	return collect(rows, err, func(r pgx.Row) (AchievementProgress, error) {
		var p AchievementProgress
		return p, r.Scan(&p.APIName, &p.Count, &p.Bits, &p.UnlockedAt)
	})
}

func (s *Store) ensureDefined(ctx context.Context, tx pgx.Tx, table, app, name, insert string, args ...any) error {
	// Serialises first use per app so that the limit holds under concurrency.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, table+":"+app); err != nil {
		return err
	}
	var n int
	var have bool
	if err := tx.QueryRow(ctx, `SELECT count(*), COALESCE(bool_or(api_name=$2), false) FROM `+table+` WHERE app_id=$1`, app, name).Scan(&n, &have); err != nil {
		return err
	}
	if have {
		return nil
	}
	if n >= maxAutoDefined {
		return ErrLimit
	}
	_, err := tx.Exec(ctx, insert, args...)
	return err
}

// AdvanceAchievement applies one update: unlock, add to a count, or set bits
// (a string of 0/1, OR-ed in). It reports whether this call unlocked it.
func (s *Store) AdvanceAchievement(ctx context.Context, app, user, name string, unlock bool, add int64, bits string) (just bool, err error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	kind := "SIMPLE"
	switch {
	case bits != "":
		kind = "BITFIELD"
	case add > 0:
		kind = "COUNT"
	}
	if err := s.ensureDefined(ctx, tx, "sdk_achievements", app, name, `INSERT INTO sdk_achievements(app_id,api_name,type,bitfield_length,title) VALUES($1,$2,$3,$4,$2)`, app, name, kind, len(bits)); err != nil {
		return false, err
	}
	def, err := scanAchievement(tx.QueryRow(ctx, `SELECT `+achievementCols+` FROM sdk_achievements WHERE app_id=$1 AND api_name=$2`, app, name))
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO sdk_achievement_progress(app_id,api_name,user_id) VALUES($1,$2,$3::uuid) ON CONFLICT DO NOTHING`, app, name, user); err != nil {
		return false, err
	}
	var p AchievementProgress
	if err := tx.QueryRow(ctx, `SELECT count, bits, unlocked_at FROM sdk_achievement_progress WHERE app_id=$1 AND api_name=$2 AND user_id=$3::uuid FOR UPDATE`, app, name, user).Scan(&p.Count, &p.Bits, &p.UnlockedAt); err != nil {
		return false, err
	}
	if p.UnlockedAt == nil {
		if add > 0 {
			if p.Count += add; p.Count < 0 { // overflow
				p.Count = 1<<63 - 1
			}
		}
		p.Bits = orBits(p.Bits, bits, def.BitfieldLength)
		done := unlock
		if def.Target > 0 {
			done = done || def.Type == "COUNT" && p.Count >= def.Target || def.Type == "BITFIELD" && int64(strings.Count(p.Bits, "1")) >= def.Target
		}
		if _, err := tx.Exec(ctx, `UPDATE sdk_achievement_progress SET count=$4, bits=$5, unlocked_at=CASE WHEN $6 THEN now() END WHERE app_id=$1 AND api_name=$2 AND user_id=$3::uuid`, app, name, user, p.Count, p.Bits, done); err != nil {
			return false, err
		}
		just = done
	}
	return just, tx.Commit(ctx)
}

func orBits(a, b string, n int) string {
	if n <= 0 || n < len(a) {
		n = max(len(a), len(b))
	}
	out := []byte(strings.Repeat("0", n))
	for i := range out {
		if i < len(a) && a[i] == '1' || i < len(b) && b[i] == '1' {
			out[i] = '1'
		}
	}
	return string(out)
}

// ---------- leaderboards and challenges ----------

type Leaderboard struct {
	ID            string `json:"id"`
	AppID         string `json:"app_id"`
	APIName       string `json:"api_name"`
	LowerIsBetter bool   `json:"lower_is_better"`
	Destination   string `json:"destination"`
}

const leaderboardCols = `id, app_id, api_name, lower_is_better, destination`

func scanLeaderboard(row pgx.Row) (Leaderboard, error) {
	var l Leaderboard
	return l, notFound(row.Scan(&l.ID, &l.AppID, &l.APIName, &l.LowerIsBetter, &l.Destination))
}

func (s *Store) PutLeaderboard(ctx context.Context, l Leaderboard) (Leaderboard, error) {
	id, err := NewObjectID()
	if err != nil {
		return l, err
	}
	return scanLeaderboard(s.Pool.QueryRow(ctx, `INSERT INTO sdk_leaderboards(`+leaderboardCols+`) VALUES($1,$2,$3,$4,$5)
		ON CONFLICT (app_id,api_name) DO UPDATE SET lower_is_better=EXCLUDED.lower_is_better, destination=EXCLUDED.destination RETURNING `+leaderboardCols, id, l.AppID, l.APIName, l.LowerIsBetter, l.Destination))
}

func (s *Store) DeleteLeaderboard(ctx context.Context, app, name string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	l, err := scanLeaderboard(tx.QueryRow(ctx, `SELECT `+leaderboardCols+` FROM sdk_leaderboards WHERE app_id=$1 AND api_name=$2`, app, name))
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sdk_scores WHERE board_id=$1 OR board_id IN (SELECT id FROM sdk_challenges WHERE leaderboard_id=$1)`, l.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sdk_leaderboards WHERE id=$1`, l.ID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Leaderboards lists an app's leaderboards; name filters when not empty.
func (s *Store) Leaderboards(ctx context.Context, app, name string) ([]Leaderboard, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+leaderboardCols+` FROM sdk_leaderboards WHERE app_id=$1 AND ($2='' OR api_name=$2) ORDER BY created_at, api_name`, app, name)
	return collect(rows, err, scanLeaderboard)
}

func (s *Store) LeaderboardByID(ctx context.Context, id string) (Leaderboard, error) {
	return scanLeaderboard(s.Pool.QueryRow(ctx, `SELECT `+leaderboardCols+` FROM sdk_leaderboards WHERE id=$1`, id))
}

// EnsureLeaderboard returns the named leaderboard, creating it on first use.
func (s *Store) EnsureLeaderboard(ctx context.Context, app, name string) (Leaderboard, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Leaderboard{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	id, err := NewObjectID()
	if err != nil {
		return Leaderboard{}, err
	}
	if err := s.ensureDefined(ctx, tx, "sdk_leaderboards", app, name, `INSERT INTO sdk_leaderboards(id,app_id,api_name) VALUES($1,$2,$3)`, id, app, name); err != nil {
		return Leaderboard{}, err
	}
	l, err := scanLeaderboard(tx.QueryRow(ctx, `SELECT `+leaderboardCols+` FROM sdk_leaderboards WHERE app_id=$1 AND api_name=$2`, app, name))
	if err != nil {
		return l, err
	}
	return l, tx.Commit(ctx)
}

type Score struct {
	ID, UserID string
	Rank       int
	Score      int64
	Metric     *int64
	ExtraData  string
	UpdatedAt  time.Time
}

// SubmitScore writes a score to a leaderboard and to every running challenge
// on it that the user joined. Without force only an improvement is stored.
func (s *Store) SubmitScore(ctx context.Context, l Leaderboard, user string, score int64, metric *int64, extra string, force bool) (did bool, challenges []string, err error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return false, nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	better := `EXCLUDED.score > sdk_scores.score`
	if l.LowerIsBetter {
		better = `EXCLUDED.score < sdk_scores.score`
	}
	write := func(board string) (bool, error) {
		id, err := NewObjectID()
		if err != nil {
			return false, err
		}
		t, err := tx.Exec(ctx, `INSERT INTO sdk_scores(id,board_id,user_id,score,metric,extra_data) VALUES($1,$2,$3::uuid,$4,$5,$6)
			ON CONFLICT (board_id,user_id) DO UPDATE SET score=EXCLUDED.score, metric=EXCLUDED.metric, extra_data=EXCLUDED.extra_data, updated_at=now() WHERE $7 OR `+better, id, board, user, score, metric, extra, force)
		return t.RowsAffected() > 0, err
	}
	if did, err = write(l.ID); err != nil {
		return false, nil, err
	}
	rows, err := tx.Query(ctx, `SELECT c.id FROM sdk_challenges c JOIN sdk_challenge_members m ON m.challenge_id=c.id
		WHERE c.leaderboard_id=$1 AND m.user_id=$2::uuid AND m.state='joined' AND c.start_at<=now() AND (c.end_at IS NULL OR c.end_at>now())`, l.ID, user)
	ids, err := collect(rows, err, func(r pgx.Row) (string, error) { var id string; return id, r.Scan(&id) })
	if err != nil {
		return false, nil, err
	}
	for _, id := range ids {
		ok, err := write(id)
		if err != nil {
			return false, nil, err
		}
		if ok {
			challenges = append(challenges, id)
		}
	}
	return did, challenges, tx.Commit(ctx)
}

func (s *Store) ClearScores(ctx context.Context, board string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM sdk_scores WHERE board_id=$1`, board)
	return err
}

// ScoreQuery selects a page of a ranked board. Rank counts from 1 within the
// filtered set (nil Users = everyone).
type ScoreQuery struct {
	Board         string
	LowerIsBetter bool
	Users         []string
	Offset, Limit int
}

func (q ScoreQuery) ranked() string {
	dir := "DESC"
	if q.LowerIsBetter {
		dir = "ASC"
	}
	return `WITH r AS (SELECT s.*, row_number() OVER (ORDER BY s.score ` + dir + `, s.updated_at, s.id) AS rank FROM sdk_scores s JOIN users u ON u.id=s.user_id
		WHERE s.board_id=$1 AND NOT u.disabled AND ($2::uuid[] IS NULL OR s.user_id=ANY($2::uuid[]))) `
}

func (s *Store) Scores(ctx context.Context, q ScoreQuery) (out []Score, total int, err error) {
	if err := s.Pool.QueryRow(ctx, q.ranked()+`SELECT count(*) FROM r`, q.Board, q.Users).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.Pool.Query(ctx, q.ranked()+`SELECT id, user_id::text, rank, score, metric, extra_data, updated_at FROM r ORDER BY rank OFFSET $3 LIMIT $4`, q.Board, q.Users, q.Offset, q.Limit)
	out, err = collect(rows, err, func(r pgx.Row) (Score, error) {
		var e Score
		return e, r.Scan(&e.ID, &e.UserID, &e.Rank, &e.Score, &e.Metric, &e.ExtraData, &e.UpdatedAt)
	})
	return out, total, err
}

// RankOf is the user's position in the filtered board, 0 when absent.
func (s *Store) RankOf(ctx context.Context, q ScoreQuery, user string) (int, error) {
	var n int
	err := notFound(s.Pool.QueryRow(ctx, q.ranked()+`SELECT rank FROM r WHERE user_id=$3::uuid`, q.Board, q.Users, user).Scan(&n))
	if errors.Is(err, ErrNotFound) {
		return 0, nil
	}
	return n, err
}

type Challenge struct {
	ID, LeaderboardID, Creator, CreationType, Title, Description, Visibility string
	Start                                                                    time.Time
	End                                                                      *time.Time
	State                                                                    string // the asking user's membership
	Board                                                                    Leaderboard
}

const challengeSelect = `SELECT c.id, c.leaderboard_id, COALESCE(c.creator::text,''), c.creation_type, c.title, c.description, c.visibility, c.start_at, c.end_at, COALESCE(m.state,''),
	l.id, l.app_id, l.api_name, l.lower_is_better, l.destination
	FROM sdk_challenges c JOIN sdk_leaderboards l ON l.id=c.leaderboard_id LEFT JOIN sdk_challenge_members m ON m.challenge_id=c.id AND m.user_id=$1::uuid `

func scanChallenge(row pgx.Row) (Challenge, error) {
	var c Challenge
	return c, notFound(row.Scan(&c.ID, &c.LeaderboardID, &c.Creator, &c.CreationType, &c.Title, &c.Description, &c.Visibility, &c.Start, &c.End, &c.State,
		&c.Board.ID, &c.Board.AppID, &c.Board.APIName, &c.Board.LowerIsBetter, &c.Board.Destination))
}

// ChallengeByID returns a challenge the user may see: public ones, their own,
// and those they were invited to.
func (s *Store) ChallengeByID(ctx context.Context, id, user string) (Challenge, error) {
	return scanChallenge(s.Pool.QueryRow(ctx, challengeSelect+`WHERE c.id=$2 AND (c.visibility='PUBLIC' OR c.creator=$1::uuid OR m.state IS NOT NULL)`, user, id))
}

type ChallengeQuery struct {
	App, User, Leaderboard, Viewer string // Viewer: ALL_VISIBLE | PARTICIPATING | INVITED | PARTICIPATING_OR_INVITED
	Past, Active, Future           bool
}

func (s *Store) Challenges(ctx context.Context, q ChallengeQuery) ([]Challenge, error) {
	states := []string{}
	switch q.Viewer {
	case "PARTICIPATING":
		states = []string{"joined"}
	case "INVITED":
		states = []string{"invited"}
	case "PARTICIPATING_OR_INVITED":
		states = []string{"joined", "invited"}
	}
	rows, err := s.Pool.Query(ctx, challengeSelect+`WHERE l.app_id=$2 AND ($3='' OR l.api_name=$3)
		AND (c.visibility='PUBLIC' OR c.creator=$1::uuid OR m.state IS NOT NULL) AND (cardinality($4::text[])=0 OR m.state=ANY($4))
		AND ($5 AND c.end_at<=now() OR $6 AND c.start_at<=now() AND (c.end_at IS NULL OR c.end_at>now()) OR $7 AND c.start_at>now())
		ORDER BY c.start_at DESC, c.id LIMIT 1000`, q.User, q.App, q.Leaderboard, states, q.Past, q.Active, q.Future)
	return collect(rows, err, scanChallenge)
}

func (s *Store) AddChallenge(ctx context.Context, c Challenge) (Challenge, error) {
	id, err := NewObjectID()
	if err != nil {
		return c, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return c, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO sdk_challenges(id,leaderboard_id,creator,creation_type,title,description,visibility,start_at,end_at) VALUES($1,$2,$3::uuid,$4,$5,$6,$7,$8,$9)`,
		id, c.LeaderboardID, c.Creator, c.CreationType, c.Title, c.Description, c.Visibility, c.Start, c.End); err != nil {
		return c, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO sdk_challenge_members(challenge_id,user_id,state) VALUES($1,$2::uuid,'joined')`, id, c.Creator); err != nil {
		return c, err
	}
	if err := tx.Commit(ctx); err != nil {
		return c, err
	}
	return s.ChallengeByID(ctx, id, c.Creator)
}

func (s *Store) UpdateChallenge(ctx context.Context, c Challenge) error {
	return s.execOne(ctx, `UPDATE sdk_challenges SET visibility=$2, start_at=$3, end_at=$4 WHERE id=$1`, c.ID, c.Visibility, c.Start, c.End)
}

func (s *Store) DeleteChallenge(ctx context.Context, id string) error {
	if _, err := s.Pool.Exec(ctx, `DELETE FROM sdk_scores WHERE board_id=$1`, id); err != nil {
		return err
	}
	return s.execOne(ctx, `DELETE FROM sdk_challenges WHERE id=$1`, id)
}

// SetChallengeState records joined/invited/declined; "" removes the member.
// An invitation never overrides someone who already joined.
func (s *Store) SetChallengeState(ctx context.Context, id, user, state string) error {
	var err error
	if state == "" {
		_, err = s.Pool.Exec(ctx, `DELETE FROM sdk_challenge_members WHERE challenge_id=$1 AND user_id=$2::uuid`, id, user)
	} else {
		_, err = s.Pool.Exec(ctx, `INSERT INTO sdk_challenge_members(challenge_id,user_id,state) VALUES($1,$2::uuid,$3)
			ON CONFLICT (challenge_id,user_id) DO UPDATE SET state=EXCLUDED.state, updated_at=now() WHERE NOT (EXCLUDED.state='invited' AND sdk_challenge_members.state='joined')`, id, user, state)
	}
	return err
}

func (s *Store) ChallengeUsers(ctx context.Context, id, state string) ([]User, error) {
	return s.usersWhere(ctx, `JOIN sdk_challenge_members m ON m.user_id=u.id WHERE m.challenge_id=$1 AND m.state=$2 AND NOT u.disabled ORDER BY m.updated_at LIMIT 200`, id, state)
}

// ---------- in-app products ----------

type Product struct {
	AppID       string `json:"app_id"`
	SKU         string `json:"sku"`
	Type        string `json:"type"`
	Name        string `json:"name"`
	Description string `json:"description"`
	IconURL     string `json:"icon_url"`
}

type Purchase struct {
	ID        string     `json:"id"`
	SKU       string     `json:"sku"`
	Type      string     `json:"type"`
	GrantedAt time.Time  `json:"granted_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

func (s *Store) PutProduct(ctx context.Context, p Product) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO sdk_products(app_id,sku,type,name,description,icon_url) VALUES($1,$2,$3,$4,$5,$6)
		ON CONFLICT (app_id,sku) DO UPDATE SET type=EXCLUDED.type, name=EXCLUDED.name, description=EXCLUDED.description, icon_url=EXCLUDED.icon_url`, p.AppID, p.SKU, p.Type, p.Name, p.Description, p.IconURL)
	return err
}

func (s *Store) DeleteProduct(ctx context.Context, app, sku string) error {
	return s.execOne(ctx, `DELETE FROM sdk_products WHERE app_id=$1 AND sku=$2`, app, sku)
}

func (s *Store) Products(ctx context.Context, app string, skus []string) ([]Product, error) {
	rows, err := s.Pool.Query(ctx, `SELECT app_id,sku,type,name,description,icon_url FROM sdk_products WHERE app_id=$1 AND (cardinality($2::text[])=0 OR sku=ANY($2)) ORDER BY sku`, app, nonNil(skus))
	return collect(rows, err, func(r pgx.Row) (Product, error) {
		var p Product
		return p, r.Scan(&p.AppID, &p.SKU, &p.Type, &p.Name, &p.Description, &p.IconURL)
	})
}

func (s *Store) GrantPurchase(ctx context.Context, app, sku, user string, expires *time.Time) (string, error) {
	id, err := NewObjectID()
	if err != nil {
		return "", err
	}
	return id, s.execOne(ctx, `INSERT INTO sdk_purchases(id,app_id,sku,user_id,expires_at) SELECT $1,app_id,sku,$4::uuid,$5 FROM sdk_products WHERE app_id=$2 AND sku=$3`, id, app, sku, user, expires)
}

// Purchases lists what the user currently owns (not consumed, not expired).
func (s *Store) Purchases(ctx context.Context, app, user string) ([]Purchase, error) {
	rows, err := s.Pool.Query(ctx, `SELECT b.id,b.sku,p.type,b.granted_at,b.expires_at FROM sdk_purchases b JOIN sdk_products p USING (app_id,sku)
		WHERE b.app_id=$1 AND b.user_id=$2::uuid AND b.consumed_at IS NULL AND (b.expires_at IS NULL OR b.expires_at>now()) ORDER BY b.granted_at`, app, user)
	return collect(rows, err, func(r pgx.Row) (Purchase, error) {
		var p Purchase
		return p, r.Scan(&p.ID, &p.SKU, &p.Type, &p.GrantedAt, &p.ExpiresAt)
	})
}

// ConsumePurchase uses up the oldest unconsumed purchase of a consumable.
func (s *Store) ConsumePurchase(ctx context.Context, app, sku, user string) error {
	return s.execOne(ctx, `UPDATE sdk_purchases SET consumed_at=now() WHERE id=(SELECT b.id FROM sdk_purchases b JOIN sdk_products p USING (app_id,sku)
		WHERE b.app_id=$1 AND b.sku=$2 AND b.user_id=$3::uuid AND p.type='CONSUMABLE' AND b.consumed_at IS NULL ORDER BY b.granted_at LIMIT 1 FOR UPDATE OF b SKIP LOCKED)`, app, sku, user)
}

func (s *Store) RevokePurchase(ctx context.Context, id string) error {
	return s.execOne(ctx, `DELETE FROM sdk_purchases WHERE id=$1`, id)
}

// ---------- destinations ----------

type Destination struct {
	AppID           string `json:"app_id"`
	APIName         string `json:"api_name"`
	DisplayName     string `json:"display_name"`
	DeeplinkMessage string `json:"deeplink_message"`
}

func (s *Store) PutDestination(ctx context.Context, d Destination) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO sdk_destinations(app_id,api_name,display_name,deeplink_message) VALUES($1,$2,$3,$4)
		ON CONFLICT (app_id,api_name) DO UPDATE SET display_name=EXCLUDED.display_name, deeplink_message=EXCLUDED.deeplink_message`, d.AppID, d.APIName, d.DisplayName, d.DeeplinkMessage)
	return err
}

func (s *Store) DeleteDestination(ctx context.Context, app, name string) error {
	return s.execOne(ctx, `DELETE FROM sdk_destinations WHERE app_id=$1 AND api_name=$2`, app, name)
}

func (s *Store) Destinations(ctx context.Context, app, name string) ([]Destination, error) {
	rows, err := s.Pool.Query(ctx, `SELECT app_id,api_name,display_name,deeplink_message FROM sdk_destinations WHERE app_id=$1 AND ($2='' OR api_name=$2) ORDER BY api_name`, app, name)
	return collect(rows, err, func(r pgx.Row) (Destination, error) {
		var d Destination
		return d, r.Scan(&d.AppID, &d.APIName, &d.DisplayName, &d.DeeplinkMessage)
	})
}
