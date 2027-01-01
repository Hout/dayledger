package store

import (
	"strconv"

	"github.com/Hout/dayledger/internal/clock"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/pathy"
)

func (s *Store) version() (int, error) {
	found, err := value[int64](s, "PRAGMA user_version")
	return int(found), err
}

// CheckSchema requires exactly the supported schema, for callers that do not run
// Init.
func (s *Store) CheckSchema() error {
	version, err := s.version()
	if err != nil {
		return err
	}
	if version != SchemaVersion {
		return errs.Databasef("Database schema version %d does not match supported (%d)", version, SchemaVersion)
	}
	return nil
}

// Init creates or migrates the schema. A current one needs no write lock, so
// reading works while another process writes.
func (s *Store) Init() error {
	version, err := s.version()
	if err == nil && version == SchemaVersion {
		return nil
	}
	if err == nil {
		err = s.transaction(false, s.upgrade)
	}
	if err != nil && !errs.Is(err, errs.Input) {
		return errs.Wrap(err, errs.Database, "%s", "Cannot open database: "+err.Error())
	}
	return err
}

// upgrade runs inside BEGIN IMMEDIATE, so concurrent first runs cannot race to
// create the same tables.
func (s *Store) upgrade() error {
	version, err := s.version()
	switch {
	case err != nil:
		return err
	case version > SchemaVersion:
		return errs.Databasef(
			"Database schema version %d is newer than supported (%d); upgrade dayledger.", version, SchemaVersion)
	case version == 0:
		return s.apply(schemaStatements, SchemaVersion)
	case version < SchemaVersion:
		if err := s.backupBeforeMigration(); err != nil {
			return err
		}
		for ; version < SchemaVersion; version++ {
			if err := s.apply(migrations[version], version+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) apply(statements []string, version int) error {
	for _, statement := range statements {
		if err := s.exec(statement); err != nil {
			return err
		}
	}
	return s.exec("PRAGMA user_version = " + strconv.Itoa(version))
}

// liveFile is the database file's full path, as SQLite resolved it.
func (s *Store) liveFile() (string, error) {
	return s.text("SELECT file FROM pragma_database_list WHERE name = 'main'")
}

// backupBeforeMigration copies the database as last committed; the caller holds
// the write lock.
func (s *Store) backupBeforeMigration() error {
	live, err := s.liveFile()
	if err != nil {
		return err
	}
	stamp := clock.Now().UTC().Format("20060102-150405")
	target := unusedPath(pathy.Join(pathy.Parent(live), "backups",
		"dayledger-pre-v"+strconv.Itoa(SchemaVersion)+"-"+stamp+".db"))
	// A second connection: one with an open write transaction cannot be copied.
	reader, err := Connect(live)
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()
	_, err = reader.Backup(target, false)
	return err
}
