package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/quest-private/meta-backend/internal/store"
)

const (
	argonTime    = 3
	argonMemory  = 64 * 1024
	argonThreads = 2
	argonKeyLen  = 32
	argonSaltLen = 16
)

var ErrInvalidCredentials = errors.New("invalid credentials")
var ErrUnauthorized = errors.New("unauthorized")

type Service struct {
	Store   *store.Store
	UserTTL time.Duration
	checks  Limiter
}

func New(st *store.Store, userTTL time.Duration) *Service {
	return &Service{Store: st, UserTTL: userTTL}
}

func HashPassword(password string) (string, error) {
	if len(password) < 8 {
		return "", errors.New("password must be at least 8 characters")
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

func VerifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var mem, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &t, &p); err != nil {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, t, mem, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

func newRawToken(prefix string) (string, []byte, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	raw := prefix + base64.RawURLEncoding.EncodeToString(b)
	return raw, HashToken(raw), nil
}

func HashToken(raw string) []byte {
	h := sha256.Sum256([]byte(raw))
	return h[:]
}

func randomNumeric(digits int) (string, error) {
	if digits < 2 {
		return "", errors.New("digits too small")
	}
	b := make([]byte, digits)
	var first byte
	if _, err := rand.Read([]byte{0}); err != nil {
		return "", err
	}
	// crypto/rand for first digit 1-9
	nbuf := make([]byte, 1)
	if _, err := rand.Read(nbuf); err != nil {
		return "", err
	}
	first = byte('1' + int(nbuf[0])%9)
	b[0] = first
	// remaining 0-9 (rejection-free modulo bias is negligible for opaque IDs; use hex-free decimal bytes)
	rb := make([]byte, digits-1)
	if _, err := rand.Read(rb); err != nil {
		return "", err
	}
	for i := 1; i < digits; i++ {
		b[i] = byte('0' + int(rb[i-1])%10)
	}
	return string(b), nil
}

// Register creates a user and an initial session token.
func (s *Service) Register(ctx context.Context, email, username, displayName, password string) (store.User, string, error) {
	hash, err := HashPassword(password)
	if err != nil {
		return store.User{}, "", err
	}
	u, err := s.Store.CreateUser(ctx, email, username, displayName, hash, false)
	if err != nil {
		return store.User{}, "", err
	}
	raw, h, err := newRawToken("omu_")
	if err != nil {
		return store.User{}, "", err
	}
	if err := s.Store.CreateSession(ctx, h, u.ID, "", "user", time.Now().Add(s.UserTTL)); err != nil {
		return store.User{}, "", err
	}
	return u, raw, nil
}

func (s *Service) Login(ctx context.Context, email, password string) (store.User, string, error) {
	password, err := s.openPassword(ctx, password)
	if err != nil {
		return store.User{}, "", err
	}
	u, err := s.Store.UserByEmail(ctx, email)
	if errors.Is(err, store.ErrNotFound) {
		u, err = s.Store.UserByUsername(ctx, email)
	}
	if err != nil {
		return store.User{}, "", ErrInvalidCredentials
	}
	if u.Disabled || !VerifyPassword(u.PasswordHash, password) {
		return store.User{}, "", ErrInvalidCredentials
	}
	raw, h, err := newRawToken("omu_")
	if err != nil {
		return store.User{}, "", err
	}
	if err := s.Store.CreateSession(ctx, h, u.ID, "", "user", time.Now().Add(s.UserTTL)); err != nil {
		return store.User{}, "", err
	}
	return u, raw, nil
}

// CreateDeviceSession issues an opaque device access token bound to a device id.
func (s *Service) CreateDeviceSession(ctx context.Context, deviceID string, ttl time.Duration) (string, error) {
	raw, h, err := newRawToken("dva_")
	if err != nil {
		return "", err
	}
	if err := s.Store.CreateSession(ctx, h, "", deviceID, "device", time.Now().Add(ttl)); err != nil {
		return "", err
	}
	return raw, nil
}

type Principal struct {
	User     *store.User
	DeviceID string
	Kind     string
	Token    string
	AppID    string // application the token was issued to, "" for other tokens
}

// Delegated reports whether the token was handed to an application or a
// headset rather than to the user. Such tokens must not change account
// security, reach private files or be exchanged for other tokens.
func (p *Principal) Delegated() bool {
	return p.Kind == "app" || p.Kind == "app_device" || p.Kind == "device"
}

// Resolve validates an access token (user or device session) or an admin token.
func (s *Service) Resolve(ctx context.Context, token string) (*Principal, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, ErrUnauthorized
	}
	si, err := s.Store.SessionByHash(ctx, HashToken(token))
	if err != nil {
		return nil, ErrUnauthorized
	}
	p := &Principal{DeviceID: si.DeviceID, Kind: si.Kind, Token: token, AppID: si.AppID}
	if si.UserID != "" {
		u, err := s.Store.UserByID(ctx, si.UserID)
		if err != nil || u.Disabled {
			return nil, ErrUnauthorized
		}
		p.User = &u
	}
	return p, nil
}

func (s *Service) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return s.Store.RevokeSession(ctx, HashToken(token))
}

func NewAPIKeyHex() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// IssueUserToken mints an additional opaque access token for an existing user,
// optionally bound to a device. kind labels what the token was issued for
// ("app", "device_scoped", "profile", "frl"); it resolves like any user session.
func (s *Service) IssueUserToken(ctx context.Context, userID, deviceID, kind string, ttl time.Duration) (string, error) {
	return s.IssueAppToken(ctx, userID, deviceID, kind, "", ttl)
}

// IssueAppToken is IssueUserToken for a token that identifies an application.
func (s *Service) IssueAppToken(ctx context.Context, userID, deviceID, kind, appID string, ttl time.Duration) (string, error) {
	if userID == "" {
		return "", ErrUnauthorized
	}
	if ttl <= 0 {
		ttl = s.UserTTL
	}
	raw, h, err := newRawToken("omu_")
	if err != nil {
		return "", err
	}
	if err := s.Store.CreateAppSession(ctx, h, userID, deviceID, kind, appID, time.Now().Add(ttl)); err != nil {
		return "", err
	}
	return raw, nil
}

// ChangePassword verifies the current password, stores the new one and signs
// every other session out. keepToken stays valid.
func (s *Service) ChangePassword(ctx context.Context, u store.User, current, next, keepToken string) error {
	if err := s.CheckPassword(ctx, u, current); err != nil {
		return err
	}
	next, err := s.openPassword(ctx, next)
	if err != nil {
		return err
	}
	hash, err := HashPassword(next)
	if err != nil {
		return err
	}
	return s.Store.ChangePassword(ctx, u.ID, hash, HashToken(keepToken))
}

// ErrTooManyAttempts is returned while an account's password checks are blocked.
var ErrTooManyAttempts = errors.New("too many attempts; try again later")

// CheckPassword confirms the password of a signed-in user.
func (s *Service) CheckPassword(ctx context.Context, u store.User, password string) error {
	if !s.checks.Allow(u.ID) {
		return ErrTooManyAttempts
	}
	password, err := s.openPassword(ctx, password)
	if err != nil {
		return err
	}
	if !VerifyPassword(u.PasswordHash, password) {
		s.checks.Fail(u.ID)
		return ErrInvalidCredentials
	}
	s.checks.Reset(u.ID)
	return nil
}
