package graphapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/url"
	"strconv"
	"time"
)

// Private files are fetched by image loaders and download managers that send
// no access token, so the API hands out links that carry an expiry and an
// HMAC over the path instead.

func (s *Service) signature(ctx context.Context, path, exp string) (string, error) {
	key, err := s.secret(ctx, "url_signing")
	if err != nil {
		return "", err
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte(path + "\n" + exp))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)), nil
}

// SignedURL returns a link to path that works for one to two days. The expiry
// is a day boundary so that the same file keeps the same URL and stays cached.
func (s *Service) SignedURL(ctx context.Context, path string) (string, error) {
	const day = 24 * time.Hour
	exp := strconv.FormatInt(time.Now().Truncate(day).Add(2*day).Unix(), 10)
	sig, err := s.signature(ctx, path, exp)
	if err != nil {
		return "", err
	}
	return s.link(path, url.Values{"exp": {exp}, "sig": {sig}}), nil
}

// VerifySigned checks the exp and sig parameters for path.
func (s *Service) VerifySigned(ctx context.Context, path string, q url.Values) bool {
	exp, err := strconv.ParseInt(q.Get("exp"), 10, 64)
	if err != nil || time.Now().Unix() >= exp {
		return false
	}
	want, err := s.signature(ctx, path, q.Get("exp"))
	return err == nil && hmac.Equal([]byte(want), []byte(q.Get("sig")))
}

func (x *exec) signed(path string) any {
	u, err := x.s.SignedURL(x.ctx, path)
	if !x.ok(err) {
		return nil
	}
	return u
}
