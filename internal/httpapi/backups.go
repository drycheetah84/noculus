package httpapi

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	copiesKept = 7
	backupStart = "noculus-"
)

// RunBackups copies the database once a day into data/backups and keeps the
// last ones. The copies hold what the database holds: keep them as safe.
func (s *Server) RunBackups(ctx context.Context) {
	dir := filepath.Join(s.Cfg.DataDir, "backups")
	for {
		if name := backupStart + time.Now().UTC().Format(time.DateOnly) + ".db"; !exists(filepath.Join(dir, name)) {
			if err := s.backUp(ctx, dir, name); err != nil && ctx.Err() == nil {
				s.Log.Error("no backup of the database", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func (s *Server) backUp(ctx context.Context, dir, name string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Under another name until it is whole. SQLite only fills empty files, so
	// make one that nobody else can read.
	part := filepath.Join(dir, name+".part")
	_ = os.Remove(part)
	f, err := os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_ = f.Close()
	if err := s.Store.Pool.Backup(ctx, part); err != nil {
		_ = os.Remove(part)
		return err
	}
	if err := os.Rename(part, filepath.Join(dir, name)); err != nil {
		return err
	}
	l, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var old []string
	for _, e := range l {
		if n := e.Name(); strings.HasPrefix(n, backupStart) && strings.HasSuffix(n, ".db") {
			old = append(old, n)
		}
	}
	sort.Strings(old)
	for ; len(old) > copiesKept; old = old[1:] {
		_ = os.Remove(filepath.Join(dir, old[0]))
	}
	s.Log.Info("backed up the database", "file", name)
	return nil
}
