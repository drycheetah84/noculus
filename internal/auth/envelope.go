package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"strings"

	"github.com/quest-private/meta-backend/internal/store"
)

// Horizon never sends a password as typed. It fetches a public key from
// /pwd_key_fetch and sends "#PWD_<app>:<version>:<unix time>:<payload>"
// (X.153 and libcryptopub.so in Horizon.apk):
//
//	version 0  payload is the password itself
//	version 1  sealed for Meta's built-in key because no key was fetched;
//	           nobody but Meta can open it
//	version 2  sealed for the fetched key
//
// Sealed payload (base64): 0x01, key id, 12 byte IV, uint16 LE length of the
// RSA PKCS#1 v1.5 encrypted AES-256 key, that key, 16 byte GCM tag,
// ciphertext. The time string is the additional data.

const passwordKeyID = 101

// ErrSealedForMeta means the client had not fetched this server's key yet.
var ErrSealedForMeta = errors.New("password was encrypted for another server; try again")

func (s *Service) passwordKey(ctx context.Context) (*rsa.PrivateKey, error) {
	const id = "secret:password_rsa"
	r, err := s.Store.RecordByID(ctx, "server_secret", id)
	if errors.Is(err, store.ErrNotFound) {
		k, kerr := rsa.GenerateKey(rand.Reader, 2048)
		if kerr != nil {
			return nil, kerr
		}
		der := base64.StdEncoding.EncodeToString(x509.MarshalPKCS1PrivateKey(k))
		r, err = s.Store.InitRecord(ctx, store.Record{ID: id, Kind: "server_secret", Data: map[string]any{"key": der}})
	}
	if err != nil {
		return nil, err
	}
	enc, _ := r.Data["key"].(string)
	der, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return nil, err
	}
	return x509.ParsePKCS1PrivateKey(der)
}

// PasswordPublicKey returns what /pwd_key_fetch hands out.
func (s *Service) PasswordPublicKey(ctx context.Context) (id int, pemKey string, err error) {
	k, err := s.passwordKey(ctx)
	if err != nil {
		return 0, "", err
	}
	der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		return 0, "", err
	}
	return passwordKeyID, string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), nil
}

// openPassword returns the password as typed.
func (s *Service) openPassword(ctx context.Context, in string) (string, error) {
	if !strings.HasPrefix(in, "#PWD_") {
		return in, nil
	}
	p := strings.SplitN(in, ":", 4)
	if len(p) != 4 {
		return in, nil
	}
	switch p[1] {
	case "0":
		return p[3], nil
	case "1":
		return "", ErrSealedForMeta
	case "2":
	default:
		return in, nil
	}
	b, err := base64.StdEncoding.DecodeString(p[3])
	if err != nil || len(b) < 16 || b[0] != 1 {
		return "", ErrInvalidCredentials
	}
	if b[1] != passwordKeyID {
		return "", ErrSealedForMeta
	}
	iv, n, rest := b[2:14], int(binary.LittleEndian.Uint16(b[14:16])), b[16:]
	if len(rest) < n+16 {
		return "", ErrInvalidCredentials
	}
	priv, err := s.passwordKey(ctx)
	if err != nil {
		return "", err
	}
	// A wrong RSA padding leaves the random key in place, so that it cannot be
	// told apart from a wrong tag.
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return "", err
	}
	if err := rsa.DecryptPKCS1v15SessionKey(nil, priv, rest[:n], key); err != nil {
		return "", ErrInvalidCredentials
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	tag, ct := rest[n:n+16], rest[n+16:]
	pt, err := gcm.Open(nil, iv, append(append([]byte{}, ct...), tag...), []byte(p[2]))
	if err != nil {
		return "", ErrInvalidCredentials
	}
	return string(pt), nil
}
