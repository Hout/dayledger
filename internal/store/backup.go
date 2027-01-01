package store

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"modernc.org/sqlite"

	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/pathy"
)

// unusedPath is base, numbered if something is already there.
func unusedPath(base string) string {
	extension := filepath.Ext(base)
	path := base
	for number := 2; pathy.Exists(path); number++ {
		path = strings.TrimSuffix(base, extension) + "-" + strconv.Itoa(number) + extension
	}
	return path
}

// DefaultBackupPath is where a backup made at now goes.
func DefaultBackupPath(cfg config.Config, now time.Time) string {
	stamp := now.In(cfg.Zone).Format("20060102-150405")
	return pathy.Join(cfg.DataDir, "backups", "journal-"+stamp+".db")
}

func sameFile(a, b string) bool {
	x, errA := os.Stat(a)
	y, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(x, y)
}

func isSymlink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

// checkReplaceable refuses to overwrite anything that is not an idle database or
// an empty file.
func (s *Store) checkReplaceable(target string) error {
	live, err := s.liveFile()
	if err != nil {
		return err
	}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		own := live + suffix
		if pathy.Absolute(target) == own || (!isSymlink(target) && sameFile(target, own)) {
			return errs.Invalid("Backup target is part of the live journal: " + target)
		}
	}
	for _, suffix := range []string{"-wal", "-journal"} {
		if info, err := os.Stat(target + suffix); err == nil && info.Size() > 0 {
			return errs.Invalid("Backup target has a leftover log file: " + target + suffix)
		}
	}
	return checkHeader(target)
}

func checkHeader(target string) error {
	info, err := os.Stat(target)
	if isSymlink(target) || err != nil {
		return nil
	}
	if !info.Mode().IsRegular() {
		return errs.Invalid("Backup target is not a regular file: " + target)
	}
	handle, err := os.Open(target)
	if err != nil {
		return err
	}
	defer func() { _ = handle.Close() }()
	header := make([]byte, 16)
	read, err := io.ReadFull(handle, header)
	if read > 0 && string(header[:read]) != "SQLite format 3\x00" {
		return errs.Databasef("%s", "Backup failed for "+target+": file is not a database")
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return nil
	}
	return err
}

// moveIntoPlace renames source to target; a symlink at target is replaced, never
// followed.
func moveIntoPlace(source, target string, force bool) error {
	if force {
		return os.Rename(source, target)
	}
	// Reserve the name: fails for any existing file or symlink, even a dangling one.
	handle, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if os.IsExist(err) {
		return targetExists(target)
	}
	if err != nil {
		return err
	}
	_ = handle.Close()
	if err := os.Rename(source, target); err != nil {
		_ = os.Remove(target)
		return err
	}
	return nil
}

func targetExists(target string) error {
	return errs.Invalid("Backup target exists: " + target + " (use --force to overwrite)")
}

// copyTo writes an online copy of the database, with its own change-log epoch so
// that cursors reset if it is restored.
func (s *Store) copyTo(path string) error {
	err := s.conn.Raw(func(driverConn any) error {
		source, ok := driverConn.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errs.Databasef("this SQLite driver cannot back up")
		}
		backup, err := source.NewBackup(uri(path))
		if err != nil {
			return err
		}
		_, err = backup.Step(-1)
		if finished := backup.Finish(); err == nil {
			err = finished
		}
		return err
	})
	if err != nil {
		return err
	}
	copied, err := open(path)
	if err != nil {
		return err
	}
	defer func() { _ = copied.Close() }()
	// Copies made before a migration have no change log yet.
	found, err := copied.exists("SELECT 1 FROM sqlite_master WHERE name = 'change_meta'")
	if err != nil || !found {
		return err
	}
	_, err = copied.conn.ExecContext(context.Background(), "UPDATE change_meta SET epoch = lower(hex(randomblob(8)))")
	return err
}

// Backup writes a WAL-safe copy of the database to target.
func (s *Store) Backup(target string, force bool) (string, error) {
	err := s.backup(target, force)
	expected, ok := errors.AsType[*errs.Error](err)
	switch {
	case err == nil:
		return target, nil
	case ok && expected.Kind != errs.Database:
		return "", err
	case ok && expected.Cause == nil:
		return "", err
	case ok:
		return "", errs.Databasef("%s", "Backup failed for "+target+": "+expected.Cause.Error())
	case isFileError(err):
		return "", errs.Invalid("Cannot write " + target + ": " + err.Error())
	}
	return "", errs.Databasef("%s", "Backup failed for "+target+": "+err.Error())
}

func (s *Store) backup(target string, force bool) error {
	if pathy.Exists(target) && !force {
		return targetExists(target)
	}
	if err := s.checkReplaceable(target); err != nil {
		return err
	}
	parent := pathy.Parent(target)
	if err := pathy.MkdirPrivate(parent); err != nil {
		return err
	}
	// Written in a private directory, so nobody can redirect or read the copy.
	work, err := os.MkdirTemp(parent, ".backup-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()
	copied := pathy.Join(work, "backup.db")
	createPrivate(copied)
	if err := s.copyTo(copied); err != nil {
		return err
	}
	return moveIntoPlace(copied, target, force)
}
