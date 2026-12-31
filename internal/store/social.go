package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/database"
)

// Social edge kinds.
const (
	EdgeFollow          = "follow"
	EdgeFollowRequest   = "follow_request"
	EdgeBlock           = "block"
	EdgeApprovedContact = "approved_contact"
	EdgeApprovedRequest = "approved_request"
	EdgeHideSuggestion  = "hide_suggestion"
	EdgeHideMet         = "hide_met"
	EdgeMet             = "met"
)

// NewObjectID returns a numeric id in the same style as Meta object ids;
// parts of the platform SDK parse ids as 64-bit integers.
func NewObjectID() (string, error) { return randomNumericID(16) }

func (s *Store) usersWhere(ctx context.Context, tail string, args ...any) ([]User, error) {
	rows, err := s.Pool.Query(ctx, `SELECT u.id, u.email, u.username, u.display_name, u.oculus_id, u.password_hash, u.is_admin, u.disabled, u.created_at FROM users u `+tail, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) UsersByOculusIDs(ctx context.Context, ids []string) ([]User, error) {
	return s.usersWhere(ctx, `WHERE u.oculus_id  IN (SELECT value FROM json_each(?1)) AND NOT u.disabled ORDER BY u.username`, ids)
}

func (s *Store) UserByUsername(ctx context.Context, name string) (User, error) {
	return scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE fold(username)=fold(?1) AND NOT disabled`, strings.TrimPrefix(name, "@")))
}

func likeEscape(q string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
}

// SearchUsers matches username/display name and hides users on either side of a block.
func (s *Store) SearchUsers(ctx context.Context, viewer, q string, limit int) ([]User, error) {
	return s.usersWhere(ctx, `WHERE NOT u.disabled AND u.id <> ?1
		AND (fold(u.username) LIKE fold(?2) ESCAPE '\' OR fold(u.display_name) LIKE fold(?2) ESCAPE '\')
		AND NOT EXISTS (SELECT 1 FROM social_edges b WHERE b.kind='block' AND ((b.src=?1 AND b.dst=u.id) OR (b.dst=?1 AND b.src=u.id)))
		ORDER BY u.username LIMIT ?3`, viewer, "%"+likeEscape(q)+"%", limit)
}

// EdgeTargets lists users the given user points at; EdgeSources the reverse.
func (s *Store) EdgeTargets(ctx context.Context, user, kind string) ([]User, error) {
	return s.usersWhere(ctx, `JOIN social_edges e ON e.dst=u.id WHERE e.src=?1 AND e.kind=?2 AND NOT u.disabled ORDER BY e.created_at DESC`, user, kind)
}

func (s *Store) EdgeSources(ctx context.Context, user, kind string) ([]User, error) {
	return s.usersWhere(ctx, `JOIN social_edges e ON e.src=u.id WHERE e.dst=?1 AND e.kind=?2 AND NOT u.disabled ORDER BY e.created_at DESC`, user, kind)
}

// Relations returns every edge between two users: out (a→b) and in (b→a).
func (s *Store) Relations(ctx context.Context, a, b string) (out, in map[string]bool, err error) {
	out, in = map[string]bool{}, map[string]bool{}
	rows, err := s.Pool.Query(ctx, `SELECT src=?1, kind FROM social_edges WHERE (src=?1 AND dst=?2) OR (src=?2 AND dst=?1)`, a, b)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var fwd bool
		var k string
		if err := rows.Scan(&fwd, &k); err != nil {
			return nil, nil, err
		}
		if fwd {
			out[k] = true
		} else {
			in[k] = true
		}
	}
	return out, in, rows.Err()
}

func (s *Store) AddEdge(ctx context.Context, src, dst, kind string) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO social_edges(src,dst,kind) VALUES(?1,?2,?3) ON CONFLICT DO NOTHING`, src, dst, kind)
	return err
}

func (s *Store) RemoveEdge(ctx context.Context, src, dst, kind string) (bool, error) {
	t, err := s.Pool.Exec(ctx, `DELETE FROM social_edges WHERE src=?1 AND dst=?2 AND kind=?3`, src, dst, kind)
	return t.RowsAffected() > 0, err
}

// PromoteEdge replaces a pending request edge with the accepted one. It
// returns ErrNotFound if no such request exists.
func (s *Store) PromoteEdge(ctx context.Context, src, dst, from, to string) error {
	return database.InTx(ctx, s.Pool, func(tx *database.Tx) error {
		t, err := tx.Exec(ctx, `DELETE FROM social_edges WHERE src=?1 AND dst=?2 AND kind=?3`, src, dst, from)
		if err != nil {
			return err
		}
		if t.RowsAffected() == 0 {
			return ErrNotFound
		}
		_, err = tx.Exec(ctx, `INSERT INTO social_edges(src,dst,kind) VALUES(?1,?2,?3) ON CONFLICT DO NOTHING`, src, dst, to)
		return err
	})
}

// Block records the block and drops every follow/contact relation both ways.
func (s *Store) Block(ctx context.Context, src, dst string) error {
	return database.InTx(ctx, s.Pool, func(tx *database.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM social_edges WHERE ((src=?1 AND dst=?2) OR (src=?2 AND dst=?1)) AND kind IN ('follow','follow_request','approved_contact','approved_request')`, src, dst); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO social_edges(src,dst,kind) VALUES(?1,?2,'block') ON CONFLICT DO NOTHING`, src, dst)
		return err
	})
}

func (s *Store) MarkRequestsSeen(ctx context.Context, user string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE social_edges SET seen=TRUE WHERE dst=?1 AND kind='follow_request' AND NOT seen`, user)
	return err
}

// EdgeSeen reports whether dst has seen src's request.
func (s *Store) EdgeSeen(ctx context.Context, src, dst, kind string) (bool, error) {
	var seen bool
	err := s.Pool.QueryRow(ctx, `SELECT seen FROM social_edges WHERE src=?1 AND dst=?2 AND kind=?3`, src, dst, kind).Scan(&seen)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return seen, err
}

// SuggestedUsers: friends-of-friends first, then other accounts on this server.
func (s *Store) SuggestedUsers(ctx context.Context, user string, limit int) ([]User, error) {
	return s.usersWhere(ctx, `WHERE NOT u.disabled AND u.id <> ?1
		AND NOT EXISTS (SELECT 1 FROM social_edges e WHERE e.src=?1 AND e.dst=u.id AND e.kind IN ('follow','follow_request','block','hide_suggestion'))
		AND NOT EXISTS (SELECT 1 FROM social_edges e WHERE e.dst=?1 AND e.src=u.id AND e.kind='block')
		ORDER BY (SELECT count(*) FROM social_edges a JOIN social_edges b ON b.src=a.dst AND b.kind='follow' WHERE a.src=?1 AND a.kind='follow' AND b.dst=u.id) DESC, u.username LIMIT ?2`, user, limit)
}

func (s *Store) MutualFollowCount(ctx context.Context, viewer, target string) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM social_edges a JOIN social_edges b ON b.src=a.dst AND b.dst=?2 AND b.kind='follow' WHERE a.src=?1 AND a.kind='follow'`, viewer, target).Scan(&n)
	return n, err
}

// ---------- per-user state ----------

func (s *Store) UserState(ctx context.Context, user string) (map[string]json.RawMessage, error) {
	rows, err := s.Pool.Query(ctx, `SELECT key, value FROM user_state WHERE user_id=?1`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]json.RawMessage{}
	for rows.Next() {
		var k string
		var v []byte
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (s *Store) SetUserState(ctx context.Context, user, key string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = s.Pool.Exec(ctx, `INSERT INTO user_state(user_id,key,value) VALUES(?1,?2,?3) ON CONFLICT (user_id,key) DO UPDATE SET value=EXCLUDED.value, updated_at=now()`, user, key, string(b))
	return err
}

// InitUserState stores value only if the key is unset and returns what is
// stored, so concurrent first readers agree.
func (s *Store) InitUserState(ctx context.Context, user, key, value string) (string, error) {
	b, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	var got []byte
	err = s.Pool.QueryRow(ctx, `INSERT INTO user_state(user_id,key,value) VALUES(?1,?2,?3) ON CONFLICT (user_id,key) DO UPDATE SET key=EXCLUDED.key RETURNING value`, user, key, string(b)).Scan(&got)
	if err != nil {
		return "", err
	}
	var out string
	err = json.Unmarshal(got, &out)
	return out, err
}

func (s *Store) UpdateUserNames(ctx context.Context, user, username, display string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET username=COALESCE(NULLIF(?2,''),username), display_name=COALESCE(NULLIF(?3,''),display_name) WHERE id=?1`, user, username, display)
	if err != nil && IsDuplicate(err) {
		return ErrConflict
	}
	return err
}

func (s *Store) SetUserDisabled(ctx context.Context, user string, disabled bool) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET disabled=?2 WHERE id=?1`, user, disabled)
	return err
}

// ---------- groups ----------

type Group struct {
	ID, Name, Description, ImageURL string
	IsPublic, RequiresApproval      bool
	IsDirect                        bool
	Creator, AppID, LinkHash        string
	CreatedAt                       time.Time
}

const groupCols = `g.id, g.name, g.description, g.image_url, g.is_public, g.requires_approval, g.is_direct, COALESCE(g.creator,''), g.app_id, g.link_hash, g.created_at`

func scanGroup(row database.Row) (Group, error) {
	var g Group
	err := row.Scan(&g.ID, &g.Name, &g.Description, &g.ImageURL, &g.IsPublic, &g.RequiresApproval, &g.IsDirect, &g.Creator, &g.AppID, &g.LinkHash, &g.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return g, ErrNotFound
	}
	return g, err
}

func (s *Store) groupsWhere(ctx context.Context, tail string, args ...any) ([]Group, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+groupCols+` FROM social_groups g `+tail, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// CreateGroup creates the group with its creator as admin and the rest as members.
func (s *Store) CreateGroup(ctx context.Context, g Group, members []string) (Group, error) {
	var err error
	if g.ID, err = NewObjectID(); err != nil {
		return g, err
	}
	if g.LinkHash, err = randomNumericID(24); err != nil {
		return g, err
	}
	err = database.InTx(ctx, s.Pool, func(tx *database.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO social_groups(id,name,description,image_url,is_public,requires_approval,is_direct,creator,app_id,link_hash) VALUES(?1,?2,?3,?4,?5,?6,?7,?8,?9,?10)`,
			g.ID, g.Name, g.Description, g.ImageURL, g.IsPublic, g.RequiresApproval, g.IsDirect, g.Creator, g.AppID, g.LinkHash); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO social_group_members(group_id,user_id,role) VALUES(?1,?2,'admin')`, g.ID, g.Creator); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO social_group_members(group_id,user_id,role,invited_by) SELECT ?1, m.value, 'member', ?3 FROM json_each(?2) m WHERE TRUE ON CONFLICT DO NOTHING`, g.ID, members, g.Creator)
		return err
	})
	g.CreatedAt = time.Now()
	return g, err
}

func (s *Store) GroupByID(ctx context.Context, id string) (Group, error) {
	return scanGroup(s.Pool.QueryRow(ctx, `SELECT `+groupCols+` FROM social_groups g WHERE g.id=?1`, id))
}

func (s *Store) GroupByLink(ctx context.Context, hash string) (Group, error) {
	return scanGroup(s.Pool.QueryRow(ctx, `SELECT `+groupCols+` FROM social_groups g WHERE g.link_hash=?1`, hash))
}

// DirectGroup finds the 1:1 thread between two users.
func (s *Store) DirectGroup(ctx context.Context, a, b string) (Group, error) {
	return scanGroup(s.Pool.QueryRow(ctx, `SELECT `+groupCols+` FROM social_groups g WHERE g.is_direct
		AND EXISTS (SELECT 1 FROM social_group_members m WHERE m.group_id=g.id AND m.user_id=?1)
		AND EXISTS (SELECT 1 FROM social_group_members m WHERE m.group_id=g.id AND m.user_id=?2) ORDER BY g.created_at LIMIT 1`, a, b))
}

func (s *Store) GroupsForUser(ctx context.Context, user string) ([]Group, error) {
	return s.groupsWhere(ctx, `JOIN social_group_members m ON m.group_id=g.id WHERE m.user_id=?1 AND m.role IN ('admin','member') ORDER BY g.created_at DESC`, user)
}

func (s *Store) SearchPublicGroups(ctx context.Context, viewer, q string, limit int) ([]Group, error) {
	return s.groupsWhere(ctx, `WHERE g.is_public AND (fold(g.name) LIKE fold(?2) ESCAPE '\' OR fold(g.description) LIKE fold(?2) ESCAPE '\')
		AND NOT EXISTS (SELECT 1 FROM social_group_members m WHERE m.group_id=g.id AND m.user_id=?1 AND m.role='banned') ORDER BY g.name LIMIT ?3`, viewer, "%"+likeEscape(q)+"%", limit)
}

func (s *Store) UpdateGroup(ctx context.Context, g Group) error {
	_, err := s.Pool.Exec(ctx, `UPDATE social_groups SET name=?2, description=?3, image_url=?4, requires_approval=?5, app_id=?6 WHERE id=?1`, g.ID, g.Name, g.Description, g.ImageURL, g.RequiresApproval, g.AppID)
	return err
}

func (s *Store) RotateGroupLink(ctx context.Context, id string) (string, error) {
	h, err := randomNumericID(24)
	if err != nil {
		return "", err
	}
	_, err = s.Pool.Exec(ctx, `UPDATE social_groups SET link_hash=?2 WHERE id=?1`, id, h)
	return h, err
}

func (s *Store) DeleteGroup(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM social_groups WHERE id=?1`, id)
	return err
}

func (s *Store) GroupUsers(ctx context.Context, group string, roles ...string) ([]User, error) {
	return s.usersWhere(ctx, `JOIN social_group_members m ON m.user_id=u.id WHERE m.group_id=?1 AND m.role  IN (SELECT value FROM json_each(?2)) AND NOT u.disabled ORDER BY m.created_at`, group, roles)
}

// GroupRole returns "" when the user has no relation with the group.
func (s *Store) GroupRole(ctx context.Context, group, user string) (string, error) {
	var r string
	err := s.Pool.QueryRow(ctx, `SELECT role FROM social_group_members WHERE group_id=?1 AND user_id=?2`, group, user).Scan(&r)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return r, err
}

func (s *Store) SetGroupRole(ctx context.Context, group, user, role, by string) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO social_group_members(group_id,user_id,role,invited_by) VALUES(?1,?2,?3,NULLIF(?4,'')) ON CONFLICT (group_id,user_id) DO UPDATE SET role=EXCLUDED.role`, group, user, role, by)
	return err
}

func (s *Store) RemoveGroupMember(ctx context.Context, group, user string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM social_group_members WHERE group_id=?1 AND user_id=?2`, group, user)
	return err
}

// ---------- messages ----------

func (s *Store) AddMessage(ctx context.Context, group, sender, body, sticker string) (int64, error) {
	id, _, err := s.AddMessageOnce(ctx, group, sender, body, sticker, "")
	return id, err
}

// AddMessageOnce does nothing if the sender's client already sent a message
// with this id, and then returns the first one.
func (s *Store) AddMessageOnce(ctx context.Context, group, sender, body, sticker, client string) (id int64, added bool, err error) {
	if client != "" {
		err := s.Pool.QueryRow(ctx, `SELECT id FROM social_messages WHERE sender=?1 AND client_id=?2`, sender, client).Scan(&id)
		if err == nil || !errors.Is(err, sql.ErrNoRows) {
			return id, false, err
		}
	}
	err = database.InTx(ctx, s.Pool, func(tx *database.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO social_messages(group_id,sender,body,sticker_id,client_id) VALUES(?1,?2,?3,?4,?5) RETURNING id`, group, sender, body, sticker, client).Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE social_group_members SET last_read=?3 WHERE group_id=?1 AND user_id=?2`, group, sender, id)
		return err
	})
	return id, err == nil, err
}

// SyncMessage is a message with the id that its sender's client gave it.
type SyncMessage struct {
	Message
	Client string
}

// SyncMessages returns the last messages of a group, oldest first, and leaves
// them unread.
func (s *Store) SyncMessages(ctx context.Context, group string, limit int) ([]SyncMessage, error) {
	rows, err := s.Pool.Query(ctx, `SELECT * FROM (SELECT m.id, u.oculus_id, m.body, m.sticker_id, m.created_at, m.client_id FROM social_messages m JOIN users u ON u.id=m.sender WHERE m.group_id=?1 ORDER BY m.id DESC LIMIT ?2) ORDER BY 1`, group, limit)
	return collect(rows, err, func(r database.Row) (m SyncMessage, err error) {
		return m, r.Scan(&m.ID, &m.Sender, &m.Body, &m.StickerID, &m.CreatedAt, &m.Client)
	})
}

// ReadTimes says until when each member of a group has read it, by Oculus ID.
func (s *Store) ReadTimes(ctx context.Context, group string) (map[string]time.Time, error) {
	rows, err := s.Pool.Query(ctx, `SELECT u.oculus_id, x.created_at FROM social_group_members m JOIN users u ON u.id=m.user_id
		JOIN social_messages x ON x.id=(SELECT max(id) FROM social_messages WHERE group_id=m.group_id AND id<=m.last_read) WHERE m.group_id=?1`, group)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var id string
		var t time.Time
		if err := rows.Scan(&id, &t); err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, rows.Err()
}

// ChatState changes when something in the user's chats does: the last message
// and a number for what was read and who is there.
func (s *Store) ChatState(ctx context.Context, user string) (last int64, rest string, err error) {
	err = s.Pool.QueryRow(ctx, `SELECT COALESCE((SELECT max(x.id) FROM social_messages x JOIN social_group_members m ON m.group_id=x.group_id WHERE m.user_id=?1 AND m.role IN ('admin','member')),0),
		(SELECT count(*)||'.'||COALESCE(sum(o.last_read),0) FROM social_group_members m JOIN social_group_members o ON o.group_id=m.group_id AND o.role IN ('admin','member') WHERE m.user_id=?1 AND m.role IN ('admin','member'))`, user).Scan(&last, &rest)
	return last, rest, err
}

// ReadUntil marks what a member has seen up to a time as read.
func (s *Store) ReadUntil(ctx context.Context, group, user string, t time.Time) error {
	_, err := s.Pool.Exec(ctx, `UPDATE social_group_members SET last_read=max(last_read, COALESCE((SELECT max(id) FROM social_messages WHERE group_id=?1 AND created_at<=?3),0)) WHERE group_id=?1 AND user_id=?2`, group, user, t)
	return err
}

type Message struct {
	ID        int64     `json:"id"`
	Sender    string    `json:"sender_id"`
	Body      string    `json:"body"`
	StickerID string    `json:"sticker_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// Messages returns up to limit messages newer than after, oldest first, and
// marks them read for the reader.
func (s *Store) Messages(ctx context.Context, group, reader string, after int64, limit int) ([]Message, error) {
	rows, err := s.Pool.Query(ctx, `SELECT m.id, u.oculus_id, m.body, m.sticker_id, m.created_at FROM social_messages m JOIN users u ON u.id=m.sender WHERE m.group_id=?1 AND m.id>?2 ORDER BY m.id LIMIT ?3`, group, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.Sender, &m.Body, &m.StickerID, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) > 0 {
		_, err = s.Pool.Exec(ctx, `UPDATE social_group_members SET last_read=max(last_read,?3) WHERE group_id=?1 AND user_id=?2`, group, reader, out[len(out)-1].ID)
	}
	return out, err
}

func (s *Store) UnreadThreads(ctx context.Context, user string) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM social_group_members m WHERE m.user_id=?1 AND m.role IN ('admin','member') AND EXISTS (SELECT 1 FROM social_messages x WHERE x.group_id=m.group_id AND x.id>m.last_read)`, user).Scan(&n)
	return n, err
}

// ---------- parties ----------

type Party struct {
	ID, GroupID, Leader, JoinPolicy string
	MaxSize                         int
}

const partyCols = `p.id, p.group_id, COALESCE(p.leader,''), p.join_policy, p.max_size`

func scanParty(row database.Row) (Party, error) {
	var p Party
	err := row.Scan(&p.ID, &p.GroupID, &p.Leader, &p.JoinPolicy, &p.MaxSize)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

func (s *Store) PartyByID(ctx context.Context, id string) (Party, error) {
	return scanParty(s.Pool.QueryRow(ctx, `SELECT `+partyCols+` FROM parties p WHERE p.id=?1`, id))
}

func (s *Store) PartyByGroup(ctx context.Context, group string) (Party, error) {
	return scanParty(s.Pool.QueryRow(ctx, `SELECT `+partyCols+` FROM parties p WHERE p.group_id=?1 ORDER BY p.created_at DESC LIMIT 1`, group))
}

func (s *Store) CurrentParty(ctx context.Context, user string) (Party, error) {
	return scanParty(s.Pool.QueryRow(ctx, `SELECT `+partyCols+` FROM parties p JOIN party_members m ON m.party_id=p.id WHERE m.user_id=?1 AND m.state='joined'`, user))
}

func (s *Store) InvitedParties(ctx context.Context, user string) ([]Party, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+partyCols+` FROM parties p JOIN party_members m ON m.party_id=p.id WHERE m.user_id=?1 AND m.state='invited' ORDER BY m.created_at DESC`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Party{}
	for rows.Next() {
		p, err := scanParty(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) PartyUsers(ctx context.Context, party, state string) ([]User, error) {
	return s.usersWhere(ctx, `JOIN party_members m ON m.user_id=u.id WHERE m.party_id=?1 AND m.state=?2 AND NOT u.disabled ORDER BY m.created_at`, party, state)
}

func (s *Store) PartyInviter(ctx context.Context, party, user string) (string, error) {
	var by string
	err := s.Pool.QueryRow(ctx, `SELECT COALESCE(invited_by,'') FROM party_members WHERE party_id=?1 AND user_id=?2`, party, user).Scan(&by)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return by, err
}

// EnsureParty returns the live party of a group, creating it when absent.
func (s *Store) EnsureParty(ctx context.Context, group, leader string) (Party, error) {
	if p, err := s.PartyByGroup(ctx, group); err == nil || !errors.Is(err, ErrNotFound) {
		return p, err
	}
	id, err := NewObjectID()
	if err != nil {
		return Party{}, err
	}
	_, err = s.Pool.Exec(ctx, `INSERT INTO parties(id,group_id,leader) VALUES(?1,?2,?3)`, id, group, leader)
	if err != nil {
		return Party{}, err
	}
	return s.PartyByID(ctx, id)
}

// leaveTx removes the user from the party they are in; the last one out ends
// it, and a departing leader hands over to the longest-standing member.
func leaveTx(ctx context.Context, tx *database.Tx, user string) error {
	var party string
	err := tx.QueryRow(ctx, `DELETE FROM party_members WHERE user_id=?1 AND state='joined' RETURNING party_id`, user).Scan(&party)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM parties AS p WHERE p.id=?1 AND NOT EXISTS (SELECT 1 FROM party_members m WHERE m.party_id=p.id AND m.state='joined')`, party); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE parties SET leader=(SELECT user_id FROM party_members WHERE party_id=?1 AND state='joined' ORDER BY created_at LIMIT 1) WHERE id=?1 AND leader=?2`, party, user)
	return err
}

func (s *Store) LeaveParty(ctx context.Context, user string) error {
	return database.InTx(ctx, s.Pool, func(tx *database.Tx) error { return leaveTx(ctx, tx, user) })
}

// JoinParty moves the user into the party. It returns ErrConflict when full.
func (s *Store) JoinParty(ctx context.Context, party, user string) error {
	return database.InTx(ctx, s.Pool, func(tx *database.Tx) error {
		var max, n int
		if err := tx.QueryRow(ctx, `SELECT max_size FROM parties WHERE id=?1`, party).Scan(&max); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		var already bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM party_members WHERE party_id=?1 AND user_id=?2 AND state='joined')`, party, user).Scan(&already); err != nil || already {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM party_members WHERE party_id=?1 AND state='joined'`, party).Scan(&n); err != nil {
			return err
		}
		if n >= max {
			return ErrConflict
		}
		if err := leaveTx(ctx, tx, user); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO party_members(party_id,user_id,state) VALUES(?1,?2,'joined') ON CONFLICT (party_id,user_id) DO UPDATE SET state='joined'`, party, user); err != nil {
			return err
		}
		// Everyone who shared a party with this user becomes "recently met".
		_, err := tx.Exec(ctx, `INSERT INTO social_edges(src,dst,kind)
			SELECT a,b,'met' FROM (SELECT ?2 a, user_id b FROM party_members WHERE party_id=?1 AND state='joined' AND user_id<>?2
			UNION SELECT user_id, ?2 FROM party_members WHERE party_id=?1 AND state='joined' AND user_id<>?2) x WHERE TRUE
			ON CONFLICT (src,kind,dst) DO UPDATE SET created_at=now()`, party, user)
		return err
	})
}

func (s *Store) InviteToParty(ctx context.Context, party, user, by string) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO party_members(party_id,user_id,state,invited_by) VALUES(?1,?2,'invited',?3) ON CONFLICT DO NOTHING`, party, user, by)
	return err
}

func (s *Store) CancelPartyInvite(ctx context.Context, party, user string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM party_members WHERE party_id=?1 AND user_id=?2 AND state='invited'`, party, user)
	return err
}

// ---------- presence ----------

// PresenceTTL is how long a user stays online after the last heartbeat.
const PresenceTTL = 5 * time.Minute

type Presence struct {
	ID, UserID, AppID, Destination, Lobby, Match, Deeplink string
	Joinable                                               bool
	UpdatedAt                                              time.Time
}

func (p Presence) Online() bool { return time.Since(p.UpdatedAt) < PresenceTTL }

const presenceCols = `presence_id, user_id, app_id, destination, lobby_session, match_session, deeplink, joinable, updated_at`

func scanPresence(row database.Row) (Presence, error) {
	var p Presence
	err := row.Scan(&p.ID, &p.UserID, &p.AppID, &p.Destination, &p.Lobby, &p.Match, &p.Deeplink, &p.Joinable, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

func (s *Store) PresenceOf(ctx context.Context, user string) (Presence, error) {
	return scanPresence(s.Pool.QueryRow(ctx, `SELECT `+presenceCols+` FROM presence WHERE user_id=?1`, user))
}

func (s *Store) PresenceByID(ctx context.Context, id string) (Presence, error) {
	return scanPresence(s.Pool.QueryRow(ctx, `SELECT `+presenceCols+` FROM presence WHERE presence_id=?1`, id))
}

func (s *Store) SetPresence(ctx context.Context, p Presence) (Presence, error) {
	id, err := NewObjectID()
	if err != nil {
		return p, err
	}
	return scanPresence(s.Pool.QueryRow(ctx, `INSERT INTO presence(user_id,presence_id,app_id,destination,lobby_session,match_session,deeplink,joinable) VALUES(?1,?2,?3,?4,?5,?6,?7,?8)
		ON CONFLICT (user_id) DO UPDATE SET app_id=EXCLUDED.app_id, destination=EXCLUDED.destination, lobby_session=EXCLUDED.lobby_session, match_session=EXCLUDED.match_session, deeplink=EXCLUDED.deeplink, joinable=EXCLUDED.joinable, updated_at=now() RETURNING `+presenceCols,
		p.UserID, id, p.AppID, p.Destination, p.Lobby, p.Match, p.Deeplink, p.Joinable))
}

// TouchPresence keeps the user online without changing what they are doing.
func (s *Store) TouchPresence(ctx context.Context, user string) error {
	id, err := NewObjectID()
	if err != nil {
		return err
	}
	_, err = s.Pool.Exec(ctx, `INSERT INTO presence(user_id,presence_id) VALUES(?1,?2) ON CONFLICT (user_id) DO UPDATE SET updated_at=now() WHERE presence.updated_at < ago(30)`, user, id)
	return err
}

func (s *Store) LobbyUsers(ctx context.Context, lobby string) ([]User, error) {
	return s.usersWhere(ctx, `JOIN presence p ON p.user_id=u.id WHERE p.lobby_session=?1 AND p.updated_at > ago(300) AND NOT u.disabled ORDER BY u.username`, lobby)
}

// ---------- records ----------

type Record struct {
	ID, Kind, UserID, Subject, Status string
	Data                              map[string]any
	CreatedAt, UpdatedAt              time.Time
}

const recordCols = `id, kind, COALESCE(user_id,''), subject, status, data, created_at, updated_at`

func scanRecord(row database.Row) (Record, error) {
	var r Record
	var data []byte
	err := row.Scan(&r.ID, &r.Kind, &r.UserID, &r.Subject, &r.Status, &data, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	r.Data = map[string]any{}
	return r, json.Unmarshal(data, &r.Data)
}

// PutRecord inserts or replaces a record; an empty ID is generated and ttl 0
// means it never expires. An existing record is only replaced by its owner.
func (s *Store) PutRecord(ctx context.Context, r Record, ttl time.Duration) (Record, error) {
	if r.ID == "" {
		id, err := NewObjectID()
		if err != nil {
			return r, err
		}
		r.ID = id
	}
	if r.Data == nil {
		r.Data = map[string]any{}
	}
	b, err := json.Marshal(r.Data)
	if err != nil {
		return r, err
	}
	var exp *time.Time
	if ttl > 0 {
		t := time.Now().Add(ttl)
		exp = &t
	}
	return scanRecord(s.Pool.QueryRow(ctx, `INSERT INTO records(id,kind,user_id,subject,status,data,expires_at) VALUES(?1,?2,NULLIF(?3,''),?4,?5,?6,?7)
		ON CONFLICT (id) DO UPDATE SET subject=EXCLUDED.subject, status=EXCLUDED.status, data=EXCLUDED.data, updated_at=now(), expires_at=EXCLUDED.expires_at
		WHERE records.kind=EXCLUDED.kind AND records.user_id IS NOT DISTINCT FROM EXCLUDED.user_id RETURNING `+recordCols, r.ID, r.Kind, r.UserID, r.Subject, r.Status, string(b), exp))
}

// InitRecord inserts a record once and returns whichever version won.
func (s *Store) InitRecord(ctx context.Context, r Record) (Record, error) {
	b, err := json.Marshal(r.Data)
	if err != nil {
		return r, err
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO records(id,kind,data) VALUES(?1,?2,?3) ON CONFLICT (id) DO NOTHING`, r.ID, r.Kind, string(b)); err != nil {
		return r, err
	}
	return s.RecordByID(ctx, r.Kind, r.ID)
}

func (s *Store) RecordByID(ctx context.Context, kind, id string) (Record, error) {
	return scanRecord(s.Pool.QueryRow(ctx, `SELECT `+recordCols+` FROM records WHERE kind=?1 AND id=?2 AND (expires_at IS NULL OR expires_at>now())`, kind, id))
}

// Records lists newest first. Empty user or subject means any.
func (s *Store) Records(ctx context.Context, kind, user, subject string, limit int) ([]Record, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+recordCols+` FROM records WHERE kind=?1 AND (?2='' OR user_id=NULLIF(?2,'')) AND (?3='' OR subject=?3) AND (expires_at IS NULL OR expires_at>now()) ORDER BY created_at DESC, id LIMIT ?4`, kind, user, subject, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Record{}
	for rows.Next() {
		r, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RatingTotal is how many people rated an app and the average they gave.
type RatingTotal struct {
	Count   int
	Average float64
}

// RatingTotals returns the ratings of all apps by app id.
func (s *Store) RatingTotals(ctx context.Context) (map[string]RatingTotal, error) {
	rows, err := s.Pool.Query(ctx, `SELECT subject, count(*), avg(CASE WHEN data->>'score' GLOB '[0-9]' OR data->>'score' GLOB '[0-9][0-9]' THEN CAST(data->>'score' AS INTEGER) ELSE 0 END) FROM records WHERE kind='app_review' AND (expires_at IS NULL OR expires_at>now()) GROUP BY subject`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]RatingTotal{}
	for rows.Next() {
		var id string
		var t RatingTotal
		if err := rows.Scan(&id, &t.Count, &t.Average); err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, rows.Err()
}

func (s *Store) DeleteRecord(ctx context.Context, kind, user, id string) (bool, error) {
	t, err := s.Pool.Exec(ctx, `DELETE FROM records WHERE kind=?1 AND id=?3 AND user_id=?2`, kind, user, id)
	return t.RowsAffected() > 0, err
}

func (s *Store) PurgeExpiredRecords(ctx context.Context) (int64, error) {
	// Files of expired uploads are handed to the blob collector.
	var n int64
	err := database.InTx(ctx, s.Pool, func(tx *database.Tx) error {
		now := time.Now()
		t, err := tx.Exec(ctx, `INSERT INTO records(id,kind,subject,status,data) SELECT DISTINCT 'release:'||(data->>'sha256'),'blob_release',data->>'sha256','',json_object('path',data->>'path')
			FROM records WHERE expires_at < ?1 AND data->>'sha256' <> '' AND data->>'path' <> '' ON CONFLICT DO NOTHING`, now)
		if err != nil {
			return err
		}
		n = t.RowsAffected()
		_, err = tx.Exec(ctx, `DELETE FROM records WHERE expires_at < ?1`, now)
		return err
	})
	return n, err
}

// ---------- device users ----------

func (s *Store) DeviceBySerial(ctx context.Context, serial string) (Device, error) {
	ds, err := s.ListDevicesBySerial(ctx, serial, 1)
	if err != nil {
		return Device{}, err
	}
	if len(ds) == 0 {
		return Device{}, ErrNotFound
	}
	return ds[0], nil
}

func (s *Store) AddDeviceUser(ctx context.Context, device, user, session string) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO device_users(device_id,user_id,client_session_id) VALUES(?1,?2,?3) ON CONFLICT (device_id,user_id) DO UPDATE SET client_session_id=EXCLUDED.client_session_id`, device, user, session)
	return err
}

func (s *Store) RemoveDeviceUser(ctx context.Context, device, user string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM device_users WHERE device_id=?1 AND user_id=?2`, device, user)
	return err
}

type DeviceUser struct {
	User
	IsOwner         bool
	ClientSessionID string
}

// DeviceUsers lists the owner first, then secondary users.
func (s *Store) DeviceUsers(ctx context.Context, device string) ([]DeviceUser, error) {
	rows, err := s.Pool.Query(ctx, `SELECT u.id, u.email, u.username, u.display_name, u.oculus_id, u.password_hash, u.is_admin, u.disabled, u.created_at, d.user_id=u.id AS owner, COALESCE(du.client_session_id,'')
		FROM devices d JOIN users u ON TRUE LEFT JOIN device_users du ON du.device_id=d.id AND du.user_id=u.id
		WHERE d.id=?1 AND NOT u.disabled AND (u.id=d.user_id OR du.user_id IS NOT NULL) ORDER BY (d.user_id=u.id) DESC NULLS LAST, du.added_at`, device)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DeviceUser{}
	for rows.Next() {
		var u DeviceUser
		var owner *bool
		if err := rows.Scan(&u.ID, &u.Email, &u.Username, &u.DisplayName, &u.OculusID, &u.PasswordHash, &u.IsAdmin, &u.Disabled, &u.CreatedAt, &owner, &u.ClientSessionID); err != nil {
			return nil, err
		}
		u.IsOwner = owner != nil && *owner
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) UserOnDevice(ctx context.Context, device, user string) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM devices WHERE id=?1 AND user_id=?2) OR EXISTS(SELECT 1 FROM device_users WHERE device_id=?1 AND user_id=?2)`, device, user).Scan(&ok)
	return ok, err
}

func (s *Store) SetPartyJoinPolicy(ctx context.Context, party, policy string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE parties SET join_policy=?2 WHERE id=?1`, party, policy)
	return err
}

// Chat is one of somebody's conversations as a list shows it.
type Chat struct {
	Group  Group
	Last   Message
	Unread bool
}

// Chats lists conversations with the latest message first. Groups that only
// carried a party and in which nobody wrote are left out.
func (s *Store) Chats(ctx context.Context, user string) ([]Chat, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+groupCols+`, COALESCE(x.id,0), COALESCE(u.oculus_id,''), COALESCE(x.body,''), COALESCE(x.sticker_id,''), COALESCE(x.created_at,g.created_at), COALESCE(x.id,0)>m.last_read
		FROM social_group_members m JOIN social_groups g ON g.id=m.group_id
		LEFT JOIN social_messages x ON x.id=(SELECT max(id) FROM social_messages WHERE group_id=g.id) LEFT JOIN users u ON u.id=x.sender
		WHERE m.user_id=?1 AND m.role IN ('admin','member') AND (x.id IS NOT NULL OR g.name<>'' OR g.is_direct) ORDER BY COALESCE(x.created_at,g.created_at) DESC LIMIT 200`, user)
	return collect(rows, err, func(r database.Row) (c Chat, err error) {
		g, m := &c.Group, &c.Last
		return c, r.Scan(&g.ID, &g.Name, &g.Description, &g.ImageURL, &g.IsPublic, &g.RequiresApproval, &g.IsDirect, &g.Creator, &g.AppID, &g.LinkHash, &g.CreatedAt,
			&m.ID, &m.Sender, &m.Body, &m.StickerID, &m.CreatedAt, &c.Unread)
	})
}

// RecentMessages returns the last messages of a group, oldest first.
func (s *Store) RecentMessages(ctx context.Context, group, reader string, limit int) ([]Message, error) {
	var from int64
	err := s.Pool.QueryRow(ctx, `SELECT COALESCE(min(id),1) FROM (SELECT id FROM social_messages WHERE group_id=?1 ORDER BY id DESC LIMIT ?2)`, group, limit).Scan(&from)
	if err != nil {
		return nil, err
	}
	return s.Messages(ctx, group, reader, from-1, limit)
}

func (s *Store) HasEdge(ctx context.Context, src, dst, kind string) (bool, error) {
	var has bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM social_edges WHERE src=?1 AND dst=?2 AND kind=?3)`, src, dst, kind).Scan(&has)
	return has, err
}
