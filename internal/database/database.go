// Package database opens the server's SQLite file.
package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

//go:embed migrations/*.sql
var migrations embed.FS

// timeFormat has a fixed width, so that times compare and sort as text.
const timeFormat = "2006-01-02T15:04:05.000000Z"

func timeText(t time.Time) string { return t.UTC().Format(timeFormat) }

func init() {
	// The time now, and some seconds ago.
	sqlite.MustRegisterScalarFunction("now", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		return timeText(time.Now()), nil
	})
	sqlite.MustRegisterScalarFunction("ago", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		n, ok := args[0].(int64)
		if !ok {
			return nil, errors.New("ago() takes whole seconds")
		}
		return timeText(time.Now().Add(-time.Duration(n) * time.Second)), nil
	})
	sqlite.MustRegisterScalarFunction("new_id", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		return uuid.NewString(), nil
	})
	// SQLite's own lower() leaves letters like É alone.
	sqlite.MustRegisterDeterministicScalarFunction("fold", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		if s, ok := args[0].(string); ok {
			return strings.ToLower(s), nil
		}
		return args[0], nil
	})
}

// DB is a database. Values go in and out as the types of Go that the store
// uses: times, lists of strings (JSON arrays in SQL) and raw JSON (text).
type DB struct{ db *sql.DB }

// Open opens the file, makes it if there is none, and brings its tables up to
// date.
func Open(ctx context.Context, path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// Made here, because SQLite would let everyone on the machine read it.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	_ = f.Close()
	q := url.Values{
		// A transaction may write from the start. If it began as a reader, it
		// would fail when another one has written in between.
		"_txlock": {"immediate"},
		"_pragma": {"busy_timeout(10000)", "journal_mode(WAL)", "synchronous(NORMAL)", "foreign_keys(1)"},
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: abs, RawQuery: q.Encode()}).String())
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(20)
	d := &DB{db: db}
	if err := d.migrate(ctx); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

func (d *DB) Close()                         { _ = d.db.Close() }
func (d *DB) Ping(ctx context.Context) error { return d.db.PingContext(ctx) }

// migrate applies each embedded file once, in the order of their names.
func (d *DB) migrate(ctx context.Context) error {
	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return err
	}
	return InTx(ctx, d, func(tx *Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL DEFAULT (now()))`); err != nil {
			return fmt.Errorf("create schema_migrations: %w", err)
		}
		for _, e := range entries {
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=?1)`, e.Name()).Scan(&exists); err != nil {
				return err
			}
			if exists {
				continue
			}
			body, err := migrations.ReadFile("migrations/" + e.Name())
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(body)); err != nil {
				return fmt.Errorf("apply %s: %w", e.Name(), err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations(version) VALUES(?1)`, e.Name()); err != nil {
				return err
			}
		}
		return nil
	})
}

// IsDuplicate reports whether a row with the same key exists already.
func IsDuplicate(err error) bool {
	var e *sqlite.Error
	return errors.As(err, &e) && (e.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE || e.Code() == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY)
}

type conn interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Result is what a statement changed; the zero value is nothing.
type Result struct{ rows int64 }

func (r Result) RowsAffected() int64 { return r.rows }

// Row is one row of a result. Scan answers sql.ErrNoRows if there is none.
type Row interface{ Scan(dest ...any) error }

type row struct{ r Row }

func (r row) Scan(dest ...any) error { return r.r.Scan(scanners(dest)...) }

type Rows struct{ *sql.Rows }

func (r *Rows) Scan(dest ...any) error { return r.Rows.Scan(scanners(dest)...) }
func (r *Rows) Close()                 { _ = r.Rows.Close() }

func exec(ctx context.Context, c conn, q string, args []any) (Result, error) {
	r, err := c.ExecContext(ctx, q, values(args)...)
	if err != nil {
		return Result{}, err
	}
	n, err := r.RowsAffected()
	return Result{n}, err
}

func query(ctx context.Context, c conn, q string, args []any) (*Rows, error) {
	r, err := c.QueryContext(ctx, q, values(args)...)
	if err != nil {
		return nil, err
	}
	return &Rows{r}, nil
}

func (d *DB) Exec(ctx context.Context, q string, args ...any) (Result, error) {
	return exec(ctx, d.db, q, args)
}
func (d *DB) Query(ctx context.Context, q string, args ...any) (*Rows, error) {
	return query(ctx, d.db, q, args)
}
func (d *DB) QueryRow(ctx context.Context, q string, args ...any) Row {
	return row{d.db.QueryRowContext(ctx, q, values(args)...)}
}

// Tx is a transaction. Only one runs at a time; the others wait at Begin.
type Tx struct{ tx *sql.Tx }

func (d *DB) Begin(ctx context.Context) (*Tx, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &Tx{tx}, nil
}

func (t *Tx) Commit(context.Context) error   { return t.tx.Commit() }
func (t *Tx) Rollback(context.Context) error { return t.tx.Rollback() }
func (t *Tx) Exec(ctx context.Context, q string, args ...any) (Result, error) {
	return exec(ctx, t.tx, q, args)
}
func (t *Tx) Query(ctx context.Context, q string, args ...any) (*Rows, error) {
	return query(ctx, t.tx, q, args)
}
func (t *Tx) QueryRow(ctx context.Context, q string, args ...any) Row {
	return row{t.tx.QueryRowContext(ctx, q, values(args)...)}
}

// InTx runs fn in a transaction, which is undone if fn fails.
func InTx(ctx context.Context, d *DB, fn func(*Tx) error) error {
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func values(args []any) []any {
	out := make([]any, len(args))
	for i, a := range args {
		switch v := a.(type) {
		case time.Time:
			a = timeText(v)
		case *time.Time:
			a = nil
			if v != nil {
				a = timeText(*v)
			}
		case json.RawMessage:
			a = string(v)
		case []string:
			a = nil
			if v != nil {
				b, _ := json.Marshal(v)
				a = string(b)
			}
		}
		out[i] = a
	}
	return out
}

func scanners(dest []any) []any {
	out := make([]any, len(dest))
	for i, d := range dest {
		switch v := d.(type) {
		case *time.Time:
			d = timeScanner{func(t *time.Time) error {
				if t == nil {
					return errors.New("the time is NULL")
				}
				*v = *t
				return nil
			}}
		case **time.Time:
			d = timeScanner{func(t *time.Time) error { *v = t; return nil }}
		}
		out[i] = d
	}
	return out
}

type timeScanner struct{ set func(*time.Time) error }

func (s timeScanner) Scan(src any) error {
	if src == nil {
		return s.set(nil)
	}
	text, ok := src.(string)
	if !ok {
		return fmt.Errorf("%T is not a time", src)
	}
	t, err := time.Parse(timeFormat, text)
	if err != nil {
		return err
	}
	return s.set(&t)
}

// Watch calls changed soon after anything in the database has changed, until
// ctx ends. It looks at most once per pause.
func (d *DB) Watch(ctx context.Context, pause time.Duration, changed func()) error {
	// The number only grows for changes that other connections make.
	c, err := d.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	tick := time.NewTicker(pause)
	defer tick.Stop()
	for last := int64(-1); ; {
		var n int64
		if err := c.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&n); err != nil {
			return err
		}
		if last >= 0 && n != last {
			changed()
		}
		last = n
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

// Backup writes a copy of the database into a new file, while it is in use.
func (d *DB) Backup(ctx context.Context, path string) error {
	_, err := d.db.ExecContext(ctx, `VACUUM INTO ?`, path)
	return err
}
