package store

import (
	"os"
	"strconv"
	"strings"
)

// Cursor is how far a consumer has read; only valid for the database with its epoch.
type Cursor struct {
	Epoch string
	Seq   int64
}

// Change is one row of the change log.
type Change struct {
	Seq      int64
	Kind     string
	EntityID string
	Op       string
	Fields   []string
}

// Current is the cursor at the newest change.
func (s *Store) Current() (Cursor, error) {
	found, err := query(s, func(scan func(...any) error) (Cursor, error) {
		var c Cursor
		err := scan(&c.Epoch, &c.Seq)
		return c, err
	}, "SELECT epoch, max(pruned_through, (SELECT coalesce(max(seq), 0) FROM change_log)) FROM change_meta")
	if err != nil || len(found) == 0 {
		return Cursor{}, err
	}
	return found[0], nil
}

// Poll gives the changes after cursor. all is true when the cursor is of no use any
// more, so that everything must be read again. Call inside a read transaction to
// read the changed rows from the same snapshot.
func (s *Store) Poll(cursor Cursor) (latest Cursor, changes []Change, all bool, err error) {
	if latest, err = s.Current(); err != nil {
		return latest, nil, false, err
	}
	pruned, err := value[int64](s, "SELECT pruned_through FROM change_meta")
	if err != nil {
		return latest, nil, false, err
	}
	if cursor.Epoch != latest.Epoch || cursor.Seq < pruned || cursor.Seq > latest.Seq {
		return latest, nil, true, nil
	}
	changes, err = query(s, func(scan func(...any) error) (Change, error) {
		var c Change
		var fields string
		err := scan(&c.Seq, &c.Kind, &c.EntityID, &c.Op, &fields)
		if fields != "" {
			c.Fields = strings.Split(fields, ",")
		}
		return c, err
	}, "SELECT seq, kind, entity_id, op, fields FROM change_log WHERE seq > ? AND seq <= ? ORDER BY seq",
		cursor.Seq, latest.Seq)
	return latest, changes, false, err
}

// Stamp moves with every logged change and history event; compare for equality
// only. History is counted too, since a note-only todo edit changes no row.
func (s *Store) Stamp() (string, error) {
	return s.text("SELECT epoch || '.' || (SELECT coalesce(max(seq), 0) FROM change_log) || '.' || " +
		"(SELECT coalesce(max(id), 0) FROM todo_events) FROM change_meta")
}

// Feed is a long-running reader's own connection, reopened when the file is
// replaced: an open connection keeps reading a file that was renamed away.
type Feed struct {
	path string
	file os.FileInfo
	// generation counts the replacements seen.
	generation int
	Store      *Store
}

// NewFeed connects to the database at path.
func NewFeed(path string) (*Feed, error) {
	info, _ := os.Stat(path)
	s, err := Connect(path)
	if err != nil {
		return nil, err
	}
	return &Feed{path: path, file: info, Store: s}, nil
}

// Version differs from the previous value after another connection's commit. It is
// a hint only: it can also move when nothing changed.
func (f *Feed) Version() (string, error) {
	found, err := os.Stat(f.path)
	// While the file is missing, stay on the old one; connecting would create it.
	if err == nil && (f.file == nil || !os.SameFile(found, f.file)) {
		// Try again at the next call if the new file cannot be opened yet.
		if replacement, err := Connect(f.path); err == nil {
			_ = f.Store.Close()
			f.Store, f.file = replacement, found
			f.generation++
		}
	}
	number, err := value[int64](f.Store, "PRAGMA data_version")
	return strconv.Itoa(f.generation) + "-" + strconv.FormatInt(number, 10), err
}

// Close releases the connection.
func (f *Feed) Close() error { return f.Store.Close() }
