package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/database"
)

var ErrNotFound = errors.New("not found")
var ErrConflict = errors.New("conflict")

// IsDuplicate reports whether an insert failed because the row exists already.
func IsDuplicate(err error) bool { return database.IsDuplicate(err) }

type Store struct{ Pool *database.DB }

func New(pool *database.DB) *Store { return &Store{Pool: pool} }

type User struct {
	ID           string    `json:"id"`
	Email        string    `json:"email"`
	Username     string    `json:"username"`
	DisplayName  string    `json:"display_name"`
	OculusID     string    `json:"oculus_id"`
	PasswordHash string    `json:"-"`
	IsAdmin      bool      `json:"is_admin"`
	Disabled     bool      `json:"disabled"`
	CreatedAt    time.Time `json:"created_at"`
}

type Device struct {
	ID           string          `json:"id"`
	UserID       string          `json:"user_id,omitempty"`
	Model        string          `json:"model"`
	Serial       string          `json:"serial"`
	SocSerial    string          `json:"soc_serial"`
	DeviceEntID  string          `json:"device_ent_id"`
	Status       string          `json:"status"`
	Metadata     json.RawMessage `json:"metadata"`
	RegisteredAt time.Time       `json:"registered_at"`
	LastSeenAt   time.Time       `json:"last_seen_at"`
}

type DeviceCertificate struct {
	ID                string
	DeviceID          string
	FingerprintSHA256 string
	Subject           string
	SerialHex         string
	CertPEM           string
	CAFingerprint     string
	ExpiresAt         time.Time
	RevokedAt         *time.Time
	CreatedAt         time.Time
}

type App struct {
	ID             string          `json:"id"`
	PackageName    string          `json:"package_name"`
	DisplayName    string          `json:"display_name"`
	DeveloperName  string          `json:"developer_name"`
	Description    string          `json:"description"`
	Category       string          `json:"category"`
	IconURL        string          `json:"icon_url"`
	HeroURL        string          `json:"hero_url"`
	Version        string          `json:"version"`
	VersionCode    int64           `json:"version_code"`
	LatestBinaryID string          `json:"latest_binary_id"`
	Published      bool            `json:"published"`
	Metadata       json.RawMessage `json:"metadata"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
	Review         string          `json:"review"` // "" (not sent) | pending | approved | rejected
	ReviewNote     string          `json:"review_note"`
}

type Binary struct {
	ID          string    `json:"id"`
	AppID       string    `json:"app_id"`
	PackageName string    `json:"package_name"`
	Version     string    `json:"version"`
	VersionCode int64     `json:"version_code"`
	Size        int64     `json:"size"`
	SHA256      string    `json:"sha256"`
	BlobPath    string    `json:"blob_path"`
	CreatedAt   time.Time `json:"created_at"`
	Notes       string    `json:"notes"`
	UploadedBy  string    `json:"uploaded_by"`
}

type AppAsset struct {
	ID        string    `json:"id"`
	AppID     string    `json:"app_id"`
	BinaryID  string    `json:"binary_id"`
	Kind      string    `json:"kind"`
	Filename  string    `json:"filename"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	BlobPath  string    `json:"blob_path"`
	CreatedAt time.Time `json:"created_at"`
}

type Entitlement struct {
	UserID     string
	AppID      string
	Source     string
	Active     bool
	GrantedAt  time.Time
	LastUsedAt *time.Time
	App        App
}

type CloudBackup struct {
	ID        string          `json:"id"`
	UserID    string          `json:"user_id"`
	AppID     string          `json:"app_id"`
	Size      int64           `json:"size"`
	SHA256    string          `json:"sha256"`
	BlobPath  string          `json:"blob_path"`
	Metadata  json.RawMessage `json:"metadata"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

type OTAChannel struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type OTARelease struct {
	ID               string    `json:"id"`
	Channel          string    `json:"channel"`
	Version          string    `json:"version"`
	BuildFingerprint string    `json:"build_fingerprint"`
	PayloadPath      string    `json:"payload_path,omitempty"`
	PayloadSize      int64     `json:"payload_size"`
	PayloadSHA256    string    `json:"payload_sha256"`
	PropertiesPath   string    `json:"properties_path,omitempty"`
	RollbackIndex    int64     `json:"rollback_index"`
	Published        bool      `json:"published"`
	CreatedAt        time.Time `json:"created_at"`
	// OTA delivery (migration 0002)
	DeviceType       string   `json:"device_type"`
	TargetVersion    int64    `json:"target_version,string"`
	BaseVersion      int64    `json:"base_version,string"`
	PayloadOffset    int64    `json:"payload_offset"`
	PayloadBytes     int64    `json:"payload_bytes"`
	PayloadHeaders   []string `json:"payload_headers"`
	InstallType      string   `json:"install_type"`
	FileChecksum     string   `json:"file_checksum"`
	ReleaseTag       string   `json:"release_tag"`
	BuildDisplayName string   `json:"build_display_name"`
	SemanticVersion  string   `json:"semantic_version"`
	ReleaseNotes     string   `json:"release_notes"`
}

// ---------- IDs ----------

func randomNumericID(digits int) (string, error) {
	if digits < 2 {
		return "", errors.New("digits too small")
	}
	b := make([]byte, digits)
	first, err := rand.Int(rand.Reader, big.NewInt(9))
	if err != nil {
		return "", err
	}
	b[0] = byte('1' + first.Int64())
	for i := 1; i < digits; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", err
		}
		b[i] = byte('0' + n.Int64())
	}
	return string(b), nil
}

func randomHexID(prefix string, n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b), nil
}

func NewOculusID() (string, error)    { return randomNumericID(17) }
func NewDeviceEntID() (string, error) { return randomNumericID(16) }

// ---------- Users ----------

const userCols = `id, email, username, display_name, oculus_id, password_hash, is_admin, disabled, created_at`

func scanUser(row database.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Email, &u.Username, &u.DisplayName, &u.OculusID, &u.PasswordHash, &u.IsAdmin, &u.Disabled, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

func (s *Store) CreateUser(ctx context.Context, email, username, displayName, passwordHash string, isAdmin bool) (User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || username == "" {
		return User{}, errors.New("email and username required")
	}
	if displayName == "" {
		displayName = username
	}
	oid, err := NewOculusID()
	if err != nil {
		return User{}, err
	}
	row := s.Pool.QueryRow(ctx, `INSERT INTO users(email, username, display_name, oculus_id, password_hash, is_admin)
		VALUES(?1,?2,?3,?4,?5,?6) RETURNING `+userCols, email, username, displayName, oid, passwordHash, isAdmin)
	u, err := scanUser(row)
	if err != nil {
		if IsDuplicate(err) {
			return User{}, ErrConflict
		}
		return User{}, err
	}
	return u, nil
}

func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	return scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE fold(email)=fold(?1)`, strings.TrimSpace(email)))
}

func (s *Store) UserByID(ctx context.Context, id string) (User, error) {
	return scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id=?1`, id))
}

func (s *Store) UserByOculusID(ctx context.Context, oculusID string) (User, error) {
	return scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE oculus_id=?1`, oculusID))
}

func (s *Store) ListUsers(ctx context.Context, limit int) ([]User, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+userCols+` FROM users ORDER BY created_at DESC LIMIT ?1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ---------- Sessions ----------

func (s *Store) CreateSession(ctx context.Context, tokenHash []byte, userID, deviceID, kind string, expires time.Time) error {
	var uid *string
	if userID != "" {
		uid = &userID
	}
	var did *string
	if deviceID != "" {
		did = &deviceID
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO sessions(token_hash, user_id, kind, device_id, expires_at) VALUES(?1,?2,?3,?4,?5)`,
		tokenHash, uid, kind, did, expires)
	return err
}

type SessionInfo struct {
	UserID   string
	DeviceID string
	Kind     string
	AppID    string
	Expires  time.Time
}

func (s *Store) SessionByHash(ctx context.Context, tokenHash []byte) (SessionInfo, error) {
	var si SessionInfo
	err := s.Pool.QueryRow(ctx, `SELECT COALESCE(user_id,''), COALESCE(device_id,''), kind, app_id, expires_at
		FROM sessions WHERE token_hash=?1 AND revoked_at IS NULL AND expires_at > now()`, tokenHash).Scan(&si.UserID, &si.DeviceID, &si.Kind, &si.AppID, &si.Expires)
	if errors.Is(err, sql.ErrNoRows) {
		return si, ErrNotFound
	}
	if err != nil {
		return si, err
	}
	_, _ = s.Pool.Exec(ctx, `UPDATE sessions SET last_used_at=now() WHERE token_hash=?1`, tokenHash)
	return si, nil
}

func (s *Store) RevokeSession(ctx context.Context, tokenHash []byte) error {
	_, err := s.Pool.Exec(ctx, `UPDATE sessions SET revoked_at=now() WHERE token_hash=?1`, tokenHash)
	return err
}

// ---------- Devices & certificates ----------

const deviceCols = `id, COALESCE(user_id,''), model, serial, soc_serial, device_ent_id, status, metadata, registered_at, last_seen_at`

func scanDevice(row database.Row) (Device, error) {
	var d Device
	var meta []byte
	err := row.Scan(&d.ID, &d.UserID, &d.Model, &d.Serial, &d.SocSerial, &d.DeviceEntID, &d.Status, &meta, &d.RegisteredAt, &d.LastSeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	if len(meta) > 0 {
		d.Metadata = meta
	} else {
		d.Metadata = json.RawMessage("{}")
	}
	return d, err
}

func (s *Store) CreateDevice(ctx context.Context, model, serial, socSerial string, metadata []byte) (Device, error) {
	id, err := randomHexID("dev_", 12)
	if err != nil {
		return Device{}, err
	}
	ent, err := NewDeviceEntID()
	if err != nil {
		return Device{}, err
	}
	if model == "" {
		model = "eureka"
	}
	if len(metadata) == 0 || !json.Valid(metadata) {
		metadata = []byte("{}")
	}
	return scanDevice(s.Pool.QueryRow(ctx, `INSERT INTO devices(id, model, serial, soc_serial, device_ent_id, metadata)
		VALUES(?1,?2,?3,?4,?5,?6) RETURNING `+deviceCols, id, model, serial, socSerial, ent, string(metadata)))
}

func (s *Store) DeviceByID(ctx context.Context, id string) (Device, error) {
	return scanDevice(s.Pool.QueryRow(ctx, `SELECT `+deviceCols+` FROM devices WHERE id=?1`, id))
}

func (s *Store) DeviceByEntID(ctx context.Context, entID string) (Device, error) {
	return scanDevice(s.Pool.QueryRow(ctx, `SELECT `+deviceCols+` FROM devices WHERE device_ent_id=?1`, entID))
}

// ModelName is what people call a headset; the server keeps its code name.
func ModelName(model string) string {
	if n := map[string]string{"eureka": "Quest 3", "hollywood": "Quest 2"}[model]; n != "" {
		return n
	}
	return model
}

func (s *Store) SetDeviceModel(ctx context.Context, id, model string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE devices SET model=?2 WHERE id=?1`, id, model)
	return err
}

func (s *Store) TouchDevice(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE devices SET last_seen_at=now() WHERE id=?1`, id)
	return err
}

func (s *Store) BindDeviceUser(ctx context.Context, deviceID, userID string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE devices SET user_id=?2 WHERE id=?1`, deviceID, userID)
	return err
}

// ClaimDevice makes the user the owner unless somebody else is.
func (s *Store) ClaimDevice(ctx context.Context, deviceID, userID string) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE devices SET user_id=?2, last_seen_at=now() WHERE id=?1 AND (user_id IS NULL OR user_id=?2)`, deviceID, userID)
	return tag.RowsAffected() == 1, err
}

func (s *Store) AddDeviceCertificate(ctx context.Context, c DeviceCertificate) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO device_certificates(device_id, fingerprint_sha256, subject, serial_hex, cert_pem, ca_fingerprint, expires_at)
		VALUES(?1,?2,?3,?4,?5,?6,?7)`, c.DeviceID, c.FingerprintSHA256, c.Subject, c.SerialHex, c.CertPEM, c.CAFingerprint, c.ExpiresAt)
	return err
}

func (s *Store) ListDevicesBySerial(ctx context.Context, serial string, limit int) ([]Device, error) {
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+deviceCols+` FROM devices WHERE serial=?1 ORDER BY registered_at DESC LIMIT ?2`, serial, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) UpdateDeviceSocSerial(ctx context.Context, deviceID, socSerial string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE devices SET soc_serial=?2 WHERE id=?1`, deviceID, socSerial)
	return err
}

type UnknownOperation struct {
	ID            int64           `json:"id"`
	DocID         string          `json:"doc_id"`
	OperationName string          `json:"operation_name"`
	AppHint       string          `json:"app_hint"`
	Variables     json.RawMessage `json:"variables"`
	OccurredAt    time.Time       `json:"occurred_at"`
}

func (s *Store) ListUnknownOperations(ctx context.Context, limit int) ([]UnknownOperation, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.Pool.Query(ctx, `SELECT id, doc_id, operation_name, app_hint, variables, occurred_at FROM unknown_graphql_operations ORDER BY id DESC LIMIT ?1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UnknownOperation
	for rows.Next() {
		var u UnknownOperation
		var vars []byte
		if err := rows.Scan(&u.ID, &u.DocID, &u.OperationName, &u.AppHint, &vars, &u.OccurredAt); err != nil {
			return nil, err
		}
		if len(vars) > 0 {
			u.Variables = vars
		} else {
			u.Variables = json.RawMessage("{}")
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) CertificateByFingerprint(ctx context.Context, fp string) (DeviceCertificate, error) {
	var c DeviceCertificate
	err := s.Pool.QueryRow(ctx, `SELECT id, device_id, fingerprint_sha256, subject, serial_hex, cert_pem, expires_at, revoked_at, created_at
		FROM device_certificates WHERE fingerprint_sha256=?1`, fp).Scan(&c.ID, &c.DeviceID, &c.FingerprintSHA256, &c.Subject, &c.SerialHex, &c.CertPEM, &c.ExpiresAt, &c.RevokedAt, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

func (s *Store) RevokeDeviceCertificate(ctx context.Context, fingerprint string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE device_certificates SET revoked_at=now() WHERE fingerprint_sha256=?1`, fingerprint)
	return err
}

func (s *Store) RevokedCertificates(ctx context.Context) ([]DeviceCertificate, error) {
	rows, err := s.Pool.Query(ctx, `SELECT fingerprint_sha256, serial_hex, revoked_at FROM device_certificates WHERE revoked_at IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeviceCertificate
	for rows.Next() {
		var c DeviceCertificate
		if err := rows.Scan(&c.FingerprintSHA256, &c.SerialHex, &c.RevokedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ---------- Device challenges ----------

func (s *Store) CreateChallenge(ctx context.Context, challenge, fingerprint, serial string, expires time.Time) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO device_challenges(challenge, fingerprint_sha256, device_serial, expires_at) VALUES(?1,?2,?3,?4)`,
		challenge, fingerprint, serial, expires)
	return err
}

// ConsumeChallenge returns the challenge row only if it exists, is unused and unexpired. It marks it used atomically.
func (s *Store) ConsumeChallenge(ctx context.Context, challenge string) (fingerprint, serial string, err error) {
	err = s.Pool.QueryRow(ctx, `UPDATE device_challenges SET used_at=now()
		WHERE challenge=?1 AND used_at IS NULL AND expires_at > now()
		RETURNING fingerprint_sha256, device_serial`, challenge).Scan(&fingerprint, &serial)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return fingerprint, serial, err
}

// ---------- Apps / binaries / assets ----------

const appCols = `id, package_name, display_name, developer_name, description, category, icon_url, hero_url, version, version_code, latest_binary_id, published, metadata, created_at, updated_at, review, review_note`

func scanApp(row database.Row) (App, error) {
	var a App
	var meta []byte
	err := row.Scan(&a.ID, &a.PackageName, &a.DisplayName, &a.DeveloperName, &a.Description, &a.Category, &a.IconURL, &a.HeroURL, &a.Version, &a.VersionCode, &a.LatestBinaryID, &a.Published, &meta, &a.CreatedAt, &a.UpdatedAt, &a.Review, &a.ReviewNote)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	if len(meta) > 0 {
		a.Metadata = meta
	} else {
		a.Metadata = json.RawMessage("{}")
	}
	return a, err
}

func (s *Store) CreateApp(ctx context.Context, a App) (App, error) {
	if a.ID == "" {
		id, err := NewOculusID()
		if err != nil {
			return App{}, err
		}
		a.ID = id
	}
	if a.Category == "" {
		a.Category = "Apps"
	}
	if len(a.Metadata) == 0 || !json.Valid(a.Metadata) {
		a.Metadata = []byte("{}")
	}
	app, err := scanApp(s.Pool.QueryRow(ctx, `INSERT INTO apps(id, package_name, display_name, developer_name, description, category, icon_url, hero_url, version, version_code, published, metadata, review)
		VALUES(?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12,CASE WHEN ?11 THEN 'approved' ELSE '' END) RETURNING `+appCols,
		a.ID, a.PackageName, a.DisplayName, a.DeveloperName, a.Description, a.Category, a.IconURL, a.HeroURL, a.Version, a.VersionCode, a.Published, a.Metadata))
	if err != nil && IsDuplicate(err) {
		return App{}, ErrConflict
	}
	return app, err
}

func (s *Store) AppByID(ctx context.Context, id string) (App, error) {
	return scanApp(s.Pool.QueryRow(ctx, `SELECT `+appCols+` FROM apps WHERE id=?1`, id))
}

func (s *Store) AppByPackage(ctx context.Context, pkg string) (App, error) {
	return scanApp(s.Pool.QueryRow(ctx, `SELECT `+appCols+` FROM apps WHERE package_name=?1`, pkg))
}

// UpdateApp stores the descriptive fields; package name and version stay. What
// is published counts as approved.
func (s *Store) UpdateApp(ctx context.Context, a App) (App, error) {
	return scanApp(s.Pool.QueryRow(ctx, `UPDATE apps SET display_name=?2, developer_name=?3, description=?4, category=?5, icon_url=?6, hero_url=?7, published=?8, metadata=?9, review=CASE WHEN ?8 THEN 'approved' ELSE review END
		WHERE id=?1 RETURNING `+appCols, a.ID, a.DisplayName, a.DeveloperName, a.Description, a.Category, a.IconURL, a.HeroURL, a.Published, a.Metadata))
}

func (s *Store) ListApps(ctx context.Context, onlyPublished bool) ([]App, error) {
	q := `SELECT ` + appCols + ` FROM apps`
	if onlyPublished {
		q += ` WHERE published = TRUE`
	}
	q += ` ORDER BY display_name COLLATE NOCASE`
	rows, err := s.Pool.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []App
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) SetAppBinary(ctx context.Context, appID, version string, versionCode int64, binaryID string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE apps SET version=?2, version_code=?3, latest_binary_id=?4, updated_at=now() WHERE id=?1`, appID, version, versionCode, binaryID)
	return err
}

const binaryCols = `id, app_id, package_name, version, version_code, size, sha256, blob_path, created_at, notes, uploaded_by`

func scanBinary(row database.Row) (Binary, error) {
	var b Binary
	err := row.Scan(&b.ID, &b.AppID, &b.PackageName, &b.Version, &b.VersionCode, &b.Size, &b.SHA256, &b.BlobPath, &b.CreatedAt, &b.Notes, &b.UploadedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, err
}

func (s *Store) CreateBinary(ctx context.Context, b Binary) (Binary, error) {
	if b.ID == "" {
		id, err := randomHexID("bin_", 12)
		if err != nil {
			return Binary{}, err
		}
		b.ID = id
	}
	return scanBinary(s.Pool.QueryRow(ctx, `INSERT INTO binaries(id, app_id, package_name, version, version_code, size, sha256, blob_path, notes, uploaded_by)
		VALUES(?1,?2,?3,?4,?5,?6,?7,?8,?9,?10) RETURNING `+binaryCols, b.ID, b.AppID, b.PackageName, b.Version, b.VersionCode, b.Size, b.SHA256, b.BlobPath, b.Notes, b.UploadedBy))
}

func (s *Store) BinaryByID(ctx context.Context, id string) (Binary, error) {
	return scanBinary(s.Pool.QueryRow(ctx, `SELECT `+binaryCols+` FROM binaries WHERE id=?1`, id))
}

// LatestBinary is the build that everybody gets who isn't testing.
func (s *Store) LatestBinary(ctx context.Context, appID string) (Binary, error) {
	return scanBinary(s.Pool.QueryRow(ctx, `SELECT `+binaryCols+` FROM binaries WHERE id=(SELECT latest_binary_id FROM apps WHERE id=?1)`, appID))
}

func (s *Store) CreateAsset(ctx context.Context, a AppAsset) (AppAsset, error) {
	if a.Kind == "" {
		a.Kind = "asset"
	}
	err := s.Pool.QueryRow(ctx, `INSERT INTO app_assets(app_id, binary_id, kind, filename, size, sha256, blob_path)
		VALUES(?1,?2,?3,?4,?5,?6,?7) RETURNING id, created_at`, a.AppID, a.BinaryID, a.Kind, a.Filename, a.Size, a.SHA256, a.BlobPath).Scan(&a.ID, &a.CreatedAt)
	return a, err
}

func (s *Store) AssetsByBinary(ctx context.Context, binaryID string) ([]AppAsset, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, app_id, binary_id, kind, filename, size, sha256, blob_path, created_at FROM app_assets WHERE binary_id=?1 ORDER BY created_at`, binaryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AppAsset
	for rows.Next() {
		var a AppAsset
		if err := rows.Scan(&a.ID, &a.AppID, &a.BinaryID, &a.Kind, &a.Filename, &a.Size, &a.SHA256, &a.BlobPath, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ---------- Entitlements ----------

func (s *Store) GrantEntitlement(ctx context.Context, userID, appID, source string) error {
	if source == "" {
		source = "admin"
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO entitlements(user_id, app_id, source, active) VALUES(?1,?2,?3,TRUE)
		ON CONFLICT (user_id, app_id) DO UPDATE SET active=TRUE, source=EXCLUDED.source, granted_at=now()`, userID, appID, source)
	return err
}

func (s *Store) RevokeEntitlement(ctx context.Context, userID, appID string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE entitlements SET active=FALSE WHERE user_id=?1 AND app_id=?2`, userID, appID)
	return err
}

func (s *Store) TouchEntitlement(ctx context.Context, userID, appID string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE entitlements SET last_used_at=now() WHERE user_id=?1 AND app_id=?2`, userID, appID)
	return err
}

// ListEntitlements gives each app with the build of the user's release channel.
func (s *Store) ListEntitlements(ctx context.Context, userID string) ([]Entitlement, error) {
	rows, err := s.Pool.Query(ctx, `SELECT e.app_id, e.source, e.active, e.granted_at, e.last_used_at, `+
		`a.id, a.package_name, a.display_name, a.developer_name, a.description, a.category, a.icon_url, a.hero_url, a.version, a.version_code, a.latest_binary_id, a.published, a.metadata, a.created_at, a.updated_at
		FROM entitlements e JOIN apps a ON a.id=e.app_id WHERE e.user_id=?1 AND e.active=TRUE ORDER BY e.granted_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Entitlement
	for rows.Next() {
		var e Entitlement
		var meta []byte
		err := rows.Scan(&e.AppID, &e.Source, &e.Active, &e.GrantedAt, &e.LastUsedAt,
			&e.App.ID, &e.App.PackageName, &e.App.DisplayName, &e.App.DeveloperName, &e.App.Description, &e.App.Category, &e.App.IconURL, &e.App.HeroURL,
			&e.App.Version, &e.App.VersionCode, &e.App.LatestBinaryID, &e.App.Published, &meta, &e.App.CreatedAt, &e.App.UpdatedAt)
		if err != nil {
			return nil, err
		}
		if len(meta) > 0 {
			e.App.Metadata = meta
		} else {
			e.App.Metadata = json.RawMessage("{}")
		}
		e.UserID = userID
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		if out[i].App, err = s.AppFor(ctx, out[i].App, userID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) UserHasEntitlement(ctx context.Context, userID, appID string) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM entitlements WHERE user_id=?1 AND app_id=?2 AND active=TRUE)`, userID, appID).Scan(&ok)
	return ok, err
}

// ---------- Cloud backups ----------

const backupCols = `id, user_id, app_id, size, sha256, blob_path, metadata, created_at, updated_at`

func scanBackup(row database.Row) (CloudBackup, error) {
	var b CloudBackup
	var meta []byte
	err := row.Scan(&b.ID, &b.UserID, &b.AppID, &b.Size, &b.SHA256, &b.BlobPath, &meta, &b.CreatedAt, &b.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	if len(meta) > 0 {
		b.Metadata = meta
	} else {
		b.Metadata = json.RawMessage("{}")
	}
	return b, err
}

func (s *Store) CreateBackup(ctx context.Context, b CloudBackup) (CloudBackup, error) {
	if len(b.Metadata) == 0 || !json.Valid(b.Metadata) {
		b.Metadata = []byte("{}")
	}
	return scanBackup(s.Pool.QueryRow(ctx, `INSERT INTO cloud_backups(user_id, app_id, size, sha256, blob_path, metadata)
		VALUES(?1,?2,?3,?4,?5,?6) RETURNING `+backupCols, b.UserID, b.AppID, b.Size, b.SHA256, b.BlobPath, b.Metadata))
}

func (s *Store) UpdateBackup(ctx context.Context, userID, id string, size int64, sha, blobPath string, metadata []byte) (CloudBackup, error) {
	if len(metadata) == 0 || !json.Valid(metadata) {
		metadata = []byte("{}")
	}
	return scanBackup(s.Pool.QueryRow(ctx, `UPDATE cloud_backups SET size=?3, sha256=?4, blob_path=?5, metadata=?6, updated_at=now()
		WHERE id=?1 AND user_id=?2 RETURNING `+backupCols, id, userID, size, sha, blobPath, string(metadata)))
}

func (s *Store) ListBackups(ctx context.Context, userID string) ([]CloudBackup, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+backupCols+` FROM cloud_backups WHERE user_id=?1 ORDER BY updated_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CloudBackup
	for rows.Next() {
		b, err := scanBackup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) BackupByID(ctx context.Context, userID, id string) (CloudBackup, error) {
	return scanBackup(s.Pool.QueryRow(ctx, `SELECT `+backupCols+` FROM cloud_backups WHERE id=?1 AND user_id=?2`, id, userID))
}

func (s *Store) DeleteBackup(ctx context.Context, userID, id string) error {
	ct, err := s.Pool.Exec(ctx, `DELETE FROM cloud_backups WHERE id=?1 AND user_id=?2`, id, userID)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------- OTA ----------

func (s *Store) ListChannels(ctx context.Context) ([]OTAChannel, error) {
	rows, err := s.Pool.Query(ctx, `SELECT name, description FROM ota_channels ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OTAChannel
	for rows.Next() {
		var c OTAChannel
		if err := rows.Scan(&c.Name, &c.Description); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

const otaCols = `id, channel, version, build_fingerprint, payload_path, payload_size, payload_sha256, properties_path, rollback_index, published, created_at,
	device_type, target_version, base_version, payload_offset, payload_bytes, payload_headers, install_type, file_checksum, release_tag, build_display_name, semantic_version, release_notes`

func scanOTA(row database.Row) (OTARelease, error) {
	var r OTARelease
	var headers []byte
	err := row.Scan(&r.ID, &r.Channel, &r.Version, &r.BuildFingerprint, &r.PayloadPath, &r.PayloadSize, &r.PayloadSHA256, &r.PropertiesPath, &r.RollbackIndex, &r.Published, &r.CreatedAt,
		&r.DeviceType, &r.TargetVersion, &r.BaseVersion, &r.PayloadOffset, &r.PayloadBytes, &headers, &r.InstallType, &r.FileChecksum, &r.ReleaseTag, &r.BuildDisplayName, &r.SemanticVersion, &r.ReleaseNotes)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if len(headers) > 0 {
		_ = json.Unmarshal(headers, &r.PayloadHeaders)
	}
	if r.PayloadHeaders == nil {
		r.PayloadHeaders = []string{}
	}
	return r, nil
}

func (s *Store) EnsureChannel(ctx context.Context, name, description string) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO ota_channels(name, description) VALUES(?1,?2)
		ON CONFLICT (name) DO UPDATE SET description = CASE WHEN EXCLUDED.description <> '' THEN EXCLUDED.description ELSE ota_channels.description END`, name, description)
	return err
}

func (s *Store) CreateOTARelease(ctx context.Context, r OTARelease) (OTARelease, error) {
	if r.Channel == "" {
		r.Channel = "stable"
	}
	if r.RollbackIndex <= 0 {
		r.RollbackIndex = 1
	}
	if r.PayloadBytes <= 0 {
		r.PayloadBytes = r.PayloadSize - r.PayloadOffset
	}
	headers, err := json.Marshal(append([]string{}, r.PayloadHeaders...))
	if err != nil {
		return r, err
	}
	return scanOTA(s.Pool.QueryRow(ctx, `INSERT INTO ota_releases(channel, version, build_fingerprint, payload_path, payload_size, payload_sha256, properties_path, rollback_index, published,
			device_type, target_version, base_version, payload_offset, payload_bytes, payload_headers, install_type, file_checksum, release_tag, build_display_name, semantic_version, release_notes)
		VALUES(?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12,?13,?14,?15,?16,?17,?18,?19,?20,?21) RETURNING `+otaCols,
		r.Channel, r.Version, r.BuildFingerprint, r.PayloadPath, r.PayloadSize, r.PayloadSHA256, r.PropertiesPath, r.RollbackIndex, r.Published,
		r.DeviceType, r.TargetVersion, r.BaseVersion, r.PayloadOffset, r.PayloadBytes, string(headers), r.InstallType, r.FileChecksum, r.ReleaseTag, r.BuildDisplayName, r.SemanticVersion, r.ReleaseNotes))
}

func (s *Store) LatestOTARelease(ctx context.Context, channel string) (OTARelease, error) {
	if channel == "" {
		channel = "stable"
	}
	return scanOTA(s.Pool.QueryRow(ctx, `SELECT `+otaCols+`
		FROM ota_releases WHERE channel=?1 AND published=TRUE ORDER BY target_version DESC, rollback_index DESC, created_at DESC LIMIT 1`, channel))
}

func (s *Store) OTAReleaseByID(ctx context.Context, id string) (OTARelease, error) {
	return scanOTA(s.Pool.QueryRow(ctx, `SELECT `+otaCols+` FROM ota_releases WHERE id=?1`, id))
}

// ListOTAReleases returns releases newest target first. An empty channel lists
// every channel.
func (s *Store) ListOTAReleases(ctx context.Context, channel string, onlyPublished bool) ([]OTARelease, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+otaCols+` FROM ota_releases
		WHERE (?1='' OR channel=?1) AND (NOT ?2 OR published) ORDER BY target_version DESC, created_at DESC LIMIT 1000`, channel, onlyPublished)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OTARelease{}
	for rows.Next() {
		r, err := scanOTA(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) SetOTAReleasePublished(ctx context.Context, id string, published bool) error {
	ct, err := s.Pool.Exec(ctx, `UPDATE ota_releases SET published=?2 WHERE id=?1`, id, published)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteOTARelease(ctx context.Context, id string) error {
	ct, err := s.Pool.Exec(ctx, `DELETE FROM ota_releases WHERE id=?1`, id)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeviceOTAChannel returns the release channel a device is assigned to.
func (s *Store) DeviceOTAChannel(ctx context.Context, deviceID string) (string, error) {
	var ch string
	err := s.Pool.QueryRow(ctx, `SELECT ota_channel FROM devices WHERE id=?1`, deviceID).Scan(&ch)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return ch, err
}

func (s *Store) SetDeviceOTAChannel(ctx context.Context, deviceID, channel string) error {
	ct, err := s.Pool.Exec(ctx, `UPDATE devices SET ota_channel=?2 WHERE id=?1`, deviceID, channel)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------- Telemetry / unknown ops / audit / flags ----------

func (s *Store) InsertTelemetry(ctx context.Context, source, eventName string, payload []byte) error {
	if len(payload) == 0 || !json.Valid(payload) {
		payload = []byte("{}")
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO telemetry_events(source, event_name, payload) VALUES(?1,?2,?3)`, source, eventName, string(payload))
	return err
}

func (s *Store) InsertUnknownOperation(ctx context.Context, docID, opName, appHint string, vars []byte) error {
	if len(vars) == 0 || !json.Valid(vars) {
		vars = []byte("{}")
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO unknown_graphql_operations(doc_id, operation_name, app_hint, variables) VALUES(?1,?2,?3,?4)`, docID, opName, appHint, string(vars))
	return err
}

func (s *Store) ClearUnknownOperations(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM unknown_graphql_operations`)
	return err
}

func (s *Store) CountUnknownOperations(ctx context.Context) (int64, error) {
	var n int64
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM unknown_graphql_operations`).Scan(&n)
	return n, err
}

func (s *Store) Audit(ctx context.Context, actor, action, subject string, detail []byte) {
	if len(detail) == 0 || !json.Valid(detail) {
		detail = []byte("{}")
	}
	_, _ = s.Pool.Exec(ctx, `INSERT INTO audit_log(actor, action, subject, detail) VALUES(?1,?2,?3,?4)`, actor, action, subject, string(detail))
}

func (s *Store) FeatureFlags(ctx context.Context) (map[string]json.RawMessage, error) {
	rows, err := s.Pool.Query(ctx, `SELECT name, value FROM feature_flags`)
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

func (s *Store) SetFeatureFlag(ctx context.Context, name string, value []byte) error {
	if len(value) == 0 || !json.Valid(value) {
		return fmt.Errorf("flag value must be valid json")
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO feature_flags(name, value) VALUES(?1,?2) ON CONFLICT (name) DO UPDATE SET value=EXCLUDED.value, updated_at=now()`, name, string(value))
	return err
}
