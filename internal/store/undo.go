package store

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/Hout/dayledger/internal/clock"
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/errs"
)

// write is a transaction whose changes can be undone as one action.
func (s *Store) write(label string, fn func() error) error {
	return s.transaction(true, func() error {
		id, err := s.insert("INSERT INTO actions (label, at) VALUES (?, ?)", label, config.UTCISO(clock.Now()))
		if err != nil {
			return err
		}
		if err := s.exec("INSERT INTO action_recording VALUES (1, ?)", id); err != nil {
			return err
		}
		if err := fn(); err != nil {
			return err
		}
		return s.endAction(id)
	})
}

// endAction stops recording. An action that changed nothing is dropped, so that
// it does not cost what can be redone.
func (s *Store) endAction(id int64) error {
	if err := s.exec("DELETE FROM action_recording"); err != nil {
		return err
	}
	changed, err := s.exists("SELECT 1 FROM action_changes WHERE action_id = ? LIMIT 1", id)
	if err != nil {
		return err
	}
	if !changed {
		return s.exec("DELETE FROM actions WHERE id = ?", id)
	}
	if err := s.exec("DELETE FROM actions WHERE undone = 1"); err != nil {
		return err
	}
	return s.exec("DELETE FROM actions WHERE id <= (SELECT id FROM actions ORDER BY id DESC LIMIT 1 OFFSET ?)",
		UndoKeep)
}

// Action is one write that can be undone or redone.
type Action struct {
	ID        int64
	Label, At string
	Undone    bool
	// Entries and Todos are the ones it changed.
	Entries []int64
	Todos   []string
}

func (s *Store) actions(rest string, args ...any) ([]Action, error) {
	return query(s, func(scan func(...any) error) (Action, error) {
		var a Action
		err := scan(&a.ID, &a.Label, &a.At, &a.Undone)
		return a, err
	}, "SELECT id, label, at, undone FROM actions "+rest, args...)
}

func (s *Store) affected(a *Action) error {
	type ref struct{ kind, id string }
	refs, err := query(s, func(scan func(...any) error) (ref, error) {
		var r ref
		err := scan(&r.kind, &r.id)
		return r, err
	}, "SELECT DISTINCT iif(tbl IN ('entries', 'entry_tags'), 'entry', 'todo'), "+
		"CAST(json_extract(coalesce(after, before), CASE tbl WHEN 'entries' THEN '$.id' "+
		"WHEN 'entry_tags' THEN '$.entry_id' WHEN 'todos' THEN '$.id' ELSE '$.todo_id' END) AS TEXT) "+
		"FROM action_changes WHERE action_id = ?", a.ID)
	if err != nil {
		return err
	}
	for _, r := range refs {
		if r.kind == "todo" {
			a.Todos = append(a.Todos, r.id)
			continue
		}
		id, err := strconv.ParseInt(r.id, 10, 64)
		if err != nil {
			return failed(err)
		}
		a.Entries = append(a.Entries, id)
	}
	slices.Sort(a.Entries)
	slices.Sort(a.Todos)
	return nil
}

// Actions are what can be undone and redone, newest first.
func (s *Store) Actions() (out []Action, err error) {
	err = s.Snapshot(func() error {
		if out, err = s.actions("ORDER BY id DESC"); err != nil {
			return err
		}
		for i := range out {
			if err := s.affected(&out[i]); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

type rowChange struct {
	table         string
	before, after string // JSON, "" where the row does not exist
}

func outside(a Action) error {
	return errs.New(errs.Conflict, "%s",
		"Cannot restore '"+a.Label+"': the journal was changed outside dayledger")
}

// one runs a statement that must change exactly one row.
func (s *Store) one(a Action, statement string, args ...any) error {
	result, err := s.conn.ExecContext(context.Background(), statement, args...)
	if err != nil {
		if isLocked(err) {
			return failed(err)
		}
		return outside(a)
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return outside(a)
	}
	return nil
}

const extract = "json_extract(?1, '$.COL')"

// restore turns the row image from into to, refusing if the row is not as from says.
func (s *Store) restore(a Action, table, from, to string) error {
	at := slices.IndexFunc(undoTables, func(t undoTable) bool { return t.name == table })
	if at < 0 {
		return errs.Databasef("Unknown table in the undo log: %s", table)
	}
	t := undoTables[at]
	switch {
	case from == "":
		return s.one(a, "INSERT INTO "+t.name+" ("+t.list("COL", ", ")+") VALUES ("+t.list(extract, ", ")+")", to)
	case to == "":
		if err := s.reserve(table, from); err != nil {
			return err
		}
		// ON DELETE CASCADE would take rows with it that the log does not know.
		if kept, err := s.dependents(table, from); err != nil {
			return err
		} else if kept {
			return outside(a)
		}
		return s.one(a, "DELETE FROM "+t.name+" WHERE "+t.list("COL IS "+extract, " AND "), from)
	}
	return s.one(a, "UPDATE "+t.name+" SET "+t.list("COL = "+extract, ", ")+
		" WHERE "+t.list("COL IS json_extract(?2, '$.COL')", " AND "), to, from)
}

// dependents reports whether rows still refer to the row image about to be removed.
func (s *Store) dependents(table, image string) (bool, error) {
	var statement string
	switch table {
	case "entries":
		statement = "SELECT 1 FROM entry_tags WHERE entry_id = json_extract(?1, '$.id') " +
			"UNION ALL SELECT 1 FROM todos WHERE entry_id = json_extract(?1, '$.id') LIMIT 1"
	case "todos":
		statement = "SELECT 1 FROM todo_tags WHERE todo_id = json_extract(?1, '$.id') LIMIT 1"
	default:
		return false, nil
	}
	return s.exists(statement, image)
}

// reserve keeps the ID of an entry or todo that is about to be removed.
func (s *Store) reserve(table, image string) error {
	kind := map[string]string{"entries": "entry", "todos": "todo"}[table]
	if kind == "" {
		return nil
	}
	return s.exec("INSERT OR IGNORE INTO reserved_ids VALUES (?, CAST(json_extract(?, '$.id') AS TEXT))",
		kind, image)
}

// replay restores the state before an action, or with forward the state after it.
func (s *Store) replay(a Action, forward bool) error {
	order := "DESC"
	if forward {
		order = "ASC"
	}
	changes, err := query(s, func(scan func(...any) error) (rowChange, error) {
		var c rowChange
		err := scan(&c.table, &c.before, &c.after)
		return c, err
	}, "SELECT tbl, coalesce(before, ''), coalesce(after, '') FROM action_changes "+
		"WHERE action_id = ? ORDER BY id "+order, a.ID)
	if err != nil {
		return err
	}
	// Rows come back in steps; references only have to hold at the end.
	if err := s.exec("PRAGMA defer_foreign_keys = ON"); err != nil {
		return err
	}
	for _, c := range changes {
		from, to := c.after, c.before
		if forward {
			from, to = c.before, c.after
		}
		if err := s.restore(a, c.table, from, to); err != nil {
			return err
		}
	}
	broken, err := s.exists("SELECT 1 FROM pragma_foreign_key_check LIMIT 1")
	if err != nil {
		return err
	}
	if broken {
		return outside(a)
	}
	return nil
}

var errDryRun = errors.New("dry run")

// The action to undo, and the one to redo.
const (
	nextUndo = "WHERE undone = 0 ORDER BY id DESC LIMIT 1"
	nextRedo = "WHERE undone = 1 ORDER BY id LIMIT 1"
)

// Next is what undo and redo would do now; nil where there is nothing.
func (s *Store) Next() (undo, redo *Action, err error) {
	find := func(rest string) (*Action, error) {
		found, err := s.actions(rest)
		if err != nil || len(found) == 0 {
			return nil, err
		}
		return &found[0], s.affected(&found[0])
	}
	err = s.Snapshot(func() error {
		if undo, err = find(nextUndo); err != nil {
			return err
		}
		redo, err = find(nextRedo)
		return err
	})
	return undo, redo, err
}

// pick is the action to undo or redo. With expected set, it is only the one of
// that ID.
func (s *Store) pick(redo bool, expected int64) (Action, error) {
	next, none := nextUndo, "Nothing to undo"
	if redo {
		next, none = nextRedo, "Nothing to redo"
	}
	found, err := s.actions(next)
	switch {
	case err != nil:
		return Action{}, err
	case expected != 0 && (len(found) == 0 || found[0].ID != expected):
		return Action{}, errs.New(errs.Conflict, "%s", "The journal changed since it was shown")
	case len(found) == 0:
		return Action{}, errs.Invalid(none)
	}
	return found[0], s.affected(&found[0])
}

// step undoes the newest action still in effect, or redoes the oldest undone one.
// A dry run does everything and rolls back, so that it finds refusals too.
func (s *Store) step(redo, dryRun bool, expected int64) (found Action, err error) {
	err = s.transaction(true, func() error {
		if found, err = s.pick(redo, expected); err != nil {
			return err
		}
		if err := s.replay(found, redo); err != nil {
			return err
		}
		if err := s.exec("UPDATE actions SET undone = ? WHERE id = ?", !redo, found.ID); err != nil {
			return err
		}
		// The change log cannot tell of removed rows: everyone reads everything again.
		if err := s.exec("UPDATE change_meta SET epoch = lower(hex(randomblob(8)))"); err != nil {
			return err
		}
		if dryRun {
			return errDryRun
		}
		return nil
	})
	if errors.Is(err, errDryRun) {
		err = nil
	}
	return found, err
}

// Undo restores the journal to how it was before the last action.
func (s *Store) Undo(dryRun bool) (Action, error) { return s.step(false, dryRun, 0) }

// Redo applies the last undone action again.
func (s *Store) Redo(dryRun bool) (Action, error) { return s.step(true, dryRun, 0) }

// Step undoes, or with redo redoes, the action of the given ID, refusing if it is
// no longer the next one.
func (s *Store) Step(redo bool, expected int64) (Action, error) {
	return s.step(redo, false, expected)
}
