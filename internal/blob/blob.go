package blob

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Store is a content-addressed, crash-safe local blob store. Files are written
// to a temp file, fsynced, then atomically renamed to blobs/<sha[:2]>/<sha>.
type Store struct {
	Root string
	mu   sync.Mutex // serialises publishing and removing files
}

func New(root string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(root, "tmp"), 0o750); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(root, "blobs"), 0o750); err != nil {
		return nil, err
	}
	return &Store{Root: root}, nil
}

// Save streams r into the store and returns its sha256 hex, size and relative blob path.
func (s *Store) Save(r io.Reader) (sha string, size int64, rel string, err error) {
	tmp, err := os.CreateTemp(filepath.Join(s.Root, "tmp"), "upload-*")
	if err != nil {
		return "", 0, "", err
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmpName)
		}
	}()
	h := sha256.New()
	size, err = io.Copy(io.MultiWriter(tmp, h), r)
	if err != nil {
		_ = tmp.Close()
		return "", 0, "", err
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", 0, "", err
	}
	if err = tmp.Close(); err != nil {
		return "", 0, "", err
	}
	sha = hex.EncodeToString(h.Sum(nil))
	rel = filepath.Join("blobs", sha[:2], sha)
	dst := filepath.Join(s.Root, rel)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, statErr := os.Stat(dst); statErr == nil {
		now := time.Now() // in use again: keep RemoveIdle away
		_ = os.Chtimes(dst, now, now)
		_ = os.Remove(tmpName)
		return sha, size, rel, nil
	}
	if err = os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return "", 0, "", err
	}
	if err = os.Rename(tmpName, dst); err != nil {
		// On Windows rename can fail if destination appeared concurrently; treat existing as success.
		if _, statErr := os.Stat(dst); statErr == nil {
			_ = os.Remove(tmpName)
			return sha, size, rel, nil
		}
		return "", 0, "", err
	}
	return sha, size, rel, nil
}

// Resolve validates a relative blob path and returns its absolute path.
func (s *Store) Resolve(rel string) (string, error) {
	if rel == "" {
		return "", errors.New("empty blob path")
	}
	clean := filepath.Clean(rel)
	if filepath.IsAbs(clean) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "\\") ||
		filepath.VolumeName(clean) != "" || strings.HasPrefix(clean, "..") ||
		strings.Contains(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("invalid blob path")
	}
	full := filepath.Join(s.Root, clean)
	absRoot, err := filepath.Abs(s.Root)
	if err != nil {
		return "", err
	}
	absFull, err := filepath.Abs(full)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(absFull, absRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("blob path escapes root")
	}
	return absFull, nil
}

func (s *Store) Open(rel string) (*os.File, int64, error) {
	full, err := s.Resolve(rel)
	if err != nil {
		return nil, 0, err
	}
	f, err := os.Open(full)
	if err != nil {
		return nil, 0, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	return f, st.Size(), nil
}

// SaveBytes is a convenience wrapper for small payloads.
func (s *Store) SaveBytes(data []byte) (sha string, size int64, rel string, err error) {
	return s.Save(strings.NewReader(string(data)))
}

// RemoveIdle deletes a file that was not saved again within the given time and
// reports whether it is gone. The caller must know that nothing refers to it.
func (s *Store) RemoveIdle(rel string, idle time.Duration) (bool, error) {
	full, err := s.Resolve(rel)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := os.Stat(full)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil || time.Since(st.ModTime()) < idle {
		return false, err
	}
	return true, os.Remove(full)
}
