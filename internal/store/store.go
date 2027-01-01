// Package store is the SQLite storage: schema, migrations and repository
// operations.
package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/pytext"
)

func init() {
	// LIKE ignores case for ASCII only; search compares casefolded text.
	sqlite.MustRegisterDeterministicScalarFunction("casefold", 1,
		func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			text, ok := args[0].(string)
			if !ok {
				return args[0], nil
			}
			return pytext.Casefold(text), nil
		})
}

// Store is one connection to a journal database. It is not for concurrent use.
type Store struct {
	db   *sql.DB
	conn *sql.Conn
	// Path of the database file, as opened.
	Path string
}

// uri names a database file, so that "?" and "#" in a path stay part of it.
func uri(path string) string {
	escaped := (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()
	escaped = strings.ReplaceAll(escaped, "?", "%3F")
	if strings.HasPrefix(escaped, "//") {
		escaped = "//" + escaped
	}
	return "file:" + escaped
}

// createPrivate creates a missing database file readable by the owner only; SQLite
// gives its WAL files the same mode. Failures are left for SQLite to report.
func createPrivate(path string) {
	if handle, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err == nil {
		_ = handle.Close()
	}
}

func failed(err error) error {
	if err == nil {
		return nil
	}
	return errs.Wrap(err, errs.Database, "%s", "Database error: "+err.Error())
}

// open makes one plain connection.
func open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", uri(path))
	if err != nil {
		return nil, failed(err)
	}
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(context.Background())
	if err != nil {
		_ = db.Close()
		return nil, errs.Wrap(err, errs.Database, "%s", "Cannot open database: "+err.Error())
	}
	return &Store{db, conn, path}, nil
}

// Connect opens a journal database in WAL mode, creating it if missing.
func Connect(path string) (*Store, error) {
	createPrivate(path)
	s, err := open(path)
	if err != nil {
		return nil, err
	}
	if err := s.configure(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) configure() error {
	for _, pragma := range []string{"PRAGMA busy_timeout = 5000", "PRAGMA foreign_keys = ON"} {
		if err := s.exec(pragma); err != nil {
			return err
		}
	}
	// Setting WAL mode during concurrent first-run creation can raise SQLITE_BUSY
	// even with busy_timeout, so check first and retry briefly.
	deadline := time.Now().Add(5 * time.Second)
	for {
		mode, err := s.text("PRAGMA journal_mode")
		if err == nil && !strings.EqualFold(mode, "wal") {
			err = s.exec("PRAGMA journal_mode = WAL")
		}
		if err == nil {
			return nil
		}
		if !isLocked(err) || time.Now().After(deadline) {
			return errs.Wrap(err, errs.Database, "%s", "Cannot open database: "+err.Error())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// isLocked reports whether another connection holds the database.
func isLocked(err error) bool {
	failure, ok := errors.AsType[*sqlite.Error](err)
	if !ok {
		return false
	}
	// The low byte is the primary result code.
	code := failure.Code() & 0xff
	return code == sqlite3.SQLITE_BUSY || code == sqlite3.SQLITE_LOCKED
}

// Close releases the connection.
func (s *Store) Close() error {
	err := s.conn.Close()
	if closed := s.db.Close(); err == nil {
		err = closed
	}
	return failed(err)
}

func (s *Store) exec(query string, args ...any) error {
	_, err := s.conn.ExecContext(context.Background(), query, args...)
	return failed(err)
}

func (s *Store) insert(query string, args ...any) (int64, error) {
	result, err := s.conn.ExecContext(context.Background(), query, args...)
	if err != nil {
		return 0, failed(err)
	}
	id, err := result.LastInsertId()
	return id, failed(err)
}

// query reads every row, so that the connection is free again on return.
func query[T any](s *Store, scan func(func(...any) error) (T, error), statement string, args ...any) ([]T, error) {
	rows, err := s.conn.QueryContext(context.Background(), statement, args...)
	if err != nil {
		return nil, failed(err)
	}
	defer func() { _ = rows.Close() }()
	var out []T
	for rows.Next() {
		item, err := scan(rows.Scan)
		if err != nil {
			return nil, failed(err)
		}
		out = append(out, item)
	}
	return out, failed(rows.Err())
}

func scanOne[T any](scan func(...any) error) (T, error) {
	var value T
	err := scan(&value)
	return value, err
}

func values[T any](s *Store, statement string, args ...any) ([]T, error) {
	return query(s, scanOne[T], statement, args...)
}

// value reads the first column of the first row, or the zero value without rows.
func value[T any](s *Store, statement string, args ...any) (T, error) {
	found, err := values[T](s, statement, args...)
	var zero T
	if err != nil || len(found) == 0 {
		return zero, err
	}
	return found[0], nil
}

func (s *Store) text(statement string, args ...any) (string, error) {
	return value[string](s, statement, args...)
}

func (s *Store) exists(statement string, args ...any) (bool, error) {
	found, err := values[any](s, statement, args...)
	return len(found) > 0, err
}

// transaction runs fn under the write lock. requireSchema is off only where the
// schema is being created.
func (s *Store) transaction(requireSchema bool, fn func() error) (err error) {
	if err := s.exec("BEGIN IMMEDIATE"); err != nil {
		return errs.Wrap(err, errs.Database, "%s", "Database is locked: "+err.Error())
	}
	done := false
	defer func() {
		if !done {
			_ = s.exec("ROLLBACK")
		}
	}()
	// Inside the lock, so no other process can migrate between check and write.
	if requireSchema {
		if err := s.CheckSchema(); err != nil {
			return err
		}
	}
	if err := fn(); err != nil {
		return err
	}
	if err := s.exec("COMMIT"); err != nil {
		return err
	}
	done = true
	return nil
}

// Snapshot runs fn in one read transaction, so everything read in it is consistent.
func (s *Store) Snapshot(fn func() error) error {
	if err := s.exec("BEGIN"); err != nil {
		return err
	}
	defer func() { _ = s.exec("ROLLBACK") }()
	if err := s.CheckSchema(); err != nil {
		return err
	}
	return fn()
}
