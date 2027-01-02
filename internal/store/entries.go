package store

import (
	"math"
	"strconv"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/clock"
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/pytext"
)

func noEntry(id int64) error {
	return errs.NotFoundf("%s", "No entry #"+strconv.FormatInt(id, 10))
}

// Entry reads one entry; includeDeleted also finds deleted ones.
func (s *Store) Entry(id int64, includeDeleted bool) (Entry, error) {
	if id <= 0 {
		return Entry{}, noEntry(id)
	}
	clause := " AND e.deleted_at IS NULL"
	if includeDeleted {
		clause = ""
	}
	found, err := s.entries("WHERE e.id = ?"+clause, id)
	switch {
	case err != nil:
		return Entry{}, err
	case len(found) == 0:
		return Entry{}, noEntry(id)
	}
	return found[0], nil
}

func (s *Store) countTodos(entryID int64) (int, error) {
	count, err := value[int64](s, "SELECT COUNT(*) FROM todos WHERE entry_id = ?", entryID)
	return int(count), err
}

// deleteEntry is DeleteEntry inside a transaction the caller has opened.
func (s *Store) deleteEntry(id int64) (int, error) {
	if _, err := s.Entry(id, false); err != nil {
		return 0, err
	}
	if err := s.exec("UPDATE entries SET deleted_at = ? WHERE id = ?", config.UTCISO(clock.Now()), id); err != nil {
		return 0, err
	}
	return s.countTodos(id)
}

// DeleteEntry soft-deletes an entry, hiding it and its todos while preserving
// history; it returns how many todos are hidden.
func (s *Store) DeleteEntry(id int64) (hidden int, err error) {
	err = s.write("entry delete #"+strconv.FormatInt(id, 10), func() error {
		hidden, err = s.deleteEntry(id)
		return err
	})
	return hidden, err
}

// RestoreEntry makes a deleted entry and its todos visible again.
func (s *Store) RestoreEntry(id int64) (shown int, err error) {
	err = s.write("entry restore #"+strconv.FormatInt(id, 10), func() error {
		row, err := s.Entry(id, true)
		if err != nil {
			return err
		}
		if row.DeletedAt == "" {
			return errs.Invalid("Entry #" + strconv.FormatInt(id, 10) + " is not deleted")
		}
		if err := s.exec("UPDATE entries SET deleted_at = NULL WHERE id = ?", id); err != nil {
			return err
		}
		shown, err = s.countTodos(id)
		return err
	})
	return shown, err
}

// limitArg is SQLite's LIMIT for a limit where 0 means all.
func limitArg(limit int64) int64 {
	if limit == 0 {
		return math.MaxInt64
	}
	return limit
}

// DeletedEntries are the soft-deleted entries, most recently deleted first.
func (s *Store) DeletedEntries(limit int64) ([]Entry, error) {
	return s.entries("WHERE e.deleted_at IS NOT NULL ORDER BY e.deleted_at DESC, e.id DESC LIMIT ?",
		limitArg(limit))
}

// EntryQuery selects visible entries. Zero values do not filter.
type EntryQuery struct {
	On civil.Date
	// Half-open UTC bounds of the creation time.
	After, Before string
	Match         Match
	// Subject keeps the entries that have it, whatever its case; "" does not filter.
	Subject string
	// Limit 0 means all.
	Limit int64
}

func (q EntryQuery) filter() filter {
	f := filter{}
	f.add("e.deleted_at IS NULL")
	if q.On != 0 {
		f.add("e.local_date = ?", q.On.String())
	}
	if q.After != "" {
		f.add("e.created_at >= ?", q.After)
	}
	if q.Before != "" {
		f.add("e.created_at < ?", q.Before)
	}
	if q.Subject != "" {
		f.add("casefold(e.subject) = ?", pytext.Casefold(q.Subject))
	}
	f.match(q.Match, matchEntry)
	return f
}

// ListEntries returns entries, newest first.
func (s *Store) ListEntries(q EntryQuery) ([]Entry, error) {
	f := q.filter()
	return s.entries("WHERE "+f.where()+" ORDER BY e.created_at DESC, e.id DESC LIMIT ?",
		append(f.args, limitArg(q.Limit))...)
}

// EntryTimes are the creation times of the entries a query selects.
func (s *Store) EntryTimes(q EntryQuery) ([]string, error) {
	f := q.filter()
	return values[string](s, "SELECT e.created_at FROM entries e WHERE "+f.where(), f.args...)
}

// TodosPlanned are the todos planned, or else due, from start through end,
// highest priority first.
func (s *Store) TodosPlanned(start, end civil.Date, m Match) ([]Todo, error) {
	f := filter{}
	f.add("e.deleted_at IS NULL")
	f.add("COALESCE(t.scheduled, t.due) BETWEEN ? AND ?", start.String(), end.String())
	f.match(m, matchTodo)
	return s.todos("JOIN entries e ON e.id = t.entry_id WHERE "+f.where()+
		" ORDER BY CASE t.priority WHEN 'high' THEN 0 WHEN 'normal' THEN 1 ELSE 2 END, "+
		"COALESCE(t.scheduled, t.due), t.id", f.args...)
}
