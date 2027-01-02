package store_test

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/store"
)

func (j journal) raw() *sql.DB {
	j.t.Helper()
	db := must(sql.Open("sqlite", j.Path))(j.t)
	j.t.Cleanup(func() { _ = db.Close() })
	return db
}

// dump is every row of the journal's data.
func (j journal) dump() string {
	j.t.Helper()
	db := j.raw()
	var out strings.Builder
	for _, query := range []string{
		"SELECT * FROM entries ORDER BY id",
		"SELECT * FROM entry_tags ORDER BY entry_id, tag",
		"SELECT * FROM todos ORDER BY id",
		"SELECT * FROM todo_tags ORDER BY todo_id, tag",
		"SELECT * FROM todo_events ORDER BY id",
	} {
		rows, err := db.Query(query)
		ok(j.t, err)
		defer func() { _ = rows.Close() }()
		columns := must(rows.Columns())(j.t)
		for rows.Next() {
			values, into := make([]any, len(columns)), make([]any, len(columns))
			for i := range values {
				into[i] = &values[i]
			}
			ok(j.t, rows.Scan(into...))
			fmt.Fprintf(&out, "%q\n", fmt.Sprint(values...))
		}
		if err := rows.Err(); err != nil {
			j.t.Fatal(err)
		}
		out.WriteString("--\n")
	}
	return out.String()
}

func (j journal) undo() store.Action {
	j.t.Helper()
	return must(j.Undo(false))(j.t)
}

func (j journal) redo() store.Action {
	j.t.Helper()
	return must(j.Redo(false))(j.t)
}

// roundTrip runs one write and checks that undo and redo give exactly the states
// around it.
func (j journal) roundTrip(name string, write func()) {
	j.t.Helper()
	before := j.dump()
	write()
	after := j.dump()
	if before == after {
		j.t.Fatalf("%s: nothing was written", name)
	}
	j.undo()
	if got := j.dump(); got != before {
		j.t.Errorf("%s: after undo\n%s\nwant\n%s", name, got, before)
	}
	j.redo()
	if got := j.dump(); got != after {
		j.t.Errorf("%s: after redo\n%s\nwant\n%s", name, got, after)
	}
}

func TestUndoRoundTrips(t *testing.T) {
	j := open(t)
	j.roundTrip("add", func() { j.add("Call #car\nTODO: Book MOT #car") })
	id := "261228-1"
	j.roundTrip("todo edit text", func() {
		text := "Book MOT #garage"
		ok(t, j.edit(id, store.TodoEdit{Text: &text}))
	})
	j.roundTrip("block", func() {
		reason := "no slot"
		ok(t, j.edit(id, store.TodoEdit{Block: &reason}))
	})
	j.roundTrip("done with entry", func() { ok(t, j.edit(id, store.TodoEdit{Status: "done"})) })
	j.roundTrip("entry delete", func() { must(j.DeleteEntry(1))(t) })
	j.roundTrip("entry restore", func() { must(j.RestoreEntry(1))(t) })
	j.roundTrip("entry edit", func() {
		text := "Rang the garage #phone"
		must(j.EditEntry(j.cfg, 1, store.EntryEdit{Text: &text, Now: now, Today: today}))(t)
	})
	j.roundTrip("tag rename", func() { must(j.RenameTags("garage", "shed", false, false))(t) })
	j.roundTrip("day", func() {
		base := must(j.DayText(j.cfg, today, today))(t)
		must(j.SaveDay(j.cfg, store.DaySave{
			Day: today, Text: base + "\n## 12:00\nLunch\nTODO: Pay\n", Base: base, Now: now,
		}))(t)
	})
}

func TestUndoStack(t *testing.T) {
	j := open(t)
	_, err := j.Undo(false)
	fails(t, err, errs.Input, "Nothing to undo")
	empty := j.dump()
	j.add("one")
	j.add("TODO: two")
	both := j.dump()

	preview := must(j.Undo(true))(t)
	if j.dump() != both || preview.Label != "add" || len(preview.Entries) != 1 || preview.Todos[0] != "261228-1" {
		t.Errorf("dry run = %+v", preview)
	}
	before := must(j.Current())(t)
	j.undo()
	if _, _, all, err := j.Poll(before); err != nil || !all {
		t.Errorf("poll after undo: all=%v err=%v", all, err)
	}
	j.undo()
	if got := j.dump(); got != empty {
		t.Errorf("after two undos:\n%s", got)
	}
	actions := must(j.Actions())(t)
	if len(actions) != 2 || !actions[0].Undone || !actions[1].Undone {
		t.Errorf("actions = %+v", actions)
	}
	j.redo()
	j.redo()
	if got := j.dump(); got != both {
		t.Errorf("after two redos:\n%s", got)
	}
	_, err = j.Redo(false)
	fails(t, err, errs.Input, "Nothing to redo")
}

func TestUndoKeepsIDsReserved(t *testing.T) {
	j := open(t)
	j.add("TODO: gone")
	j.undo()
	added := j.add("TODO: new")
	if added.EntryID != 2 || added.Todos[0].ID != "261228-2" {
		t.Errorf("added = %+v", added)
	}
	_, err := j.AddEntry(j.cfg, parse.Text("TODO[261228-1]: again"), now, today, nil)
	fails(t, err, errs.Input, "already exists")
	// The new write dropped what could be redone.
	_, err = j.Redo(false)
	fails(t, err, errs.Input, "Nothing to redo")
}

func TestNoOpKeepsRedo(t *testing.T) {
	j := open(t)
	j.add("one")
	j.add("TODO: two")
	j.undo()
	text := "one"
	must(j.EditEntry(j.cfg, 1, store.EntryEdit{Text: &text, Now: now, Today: today}))(t)
	j.redo()
}

func TestUndoRefusesOutsideChanges(t *testing.T) {
	j := open(t)
	j.add("first")
	j.add("TODO: second")
	must(j.raw().Exec("UPDATE todos SET text = 'edited by hand'"))(t)
	before := j.dump()
	_, err := j.Undo(false)
	fails(t, err, errs.Conflict, "changed outside dayledger")
	if got := j.dump(); got != before {
		t.Errorf("partial undo:\n%s", got)
	}

	must(j.raw().Exec("UPDATE todos SET text = 'second'"))(t)
	j.undo()
	// A row added by hand where redo wants to put one back.
	must(j.raw().Exec("INSERT INTO entries (id, created_at, tz, local_date, body) " +
		"VALUES (2, '2026-12-28T00:00:00Z', 'UTC', '2026-12-28', 'by hand')"))(t)
	_, err = j.Redo(false)
	fails(t, err, errs.Conflict, "changed outside dayledger")
}

func TestUndoLimit(t *testing.T) {
	j := open(t)
	for range store.UndoKeep + 2 {
		j.add("x")
	}
	if got := len(must(j.Actions())(t)); got != store.UndoKeep {
		t.Errorf("kept %d actions", got)
	}
}

// A row added by hand below an entry would vanish with it through ON DELETE CASCADE.
func TestUndoRefusesUnloggedDependents(t *testing.T) {
	j := open(t)
	j.add("first")
	must(j.raw().Exec("INSERT INTO entry_tags VALUES (1, 'byhand')"))(t)
	before := j.dump()
	_, err := j.Undo(false)
	fails(t, err, errs.Conflict, "changed outside dayledger")
	if got := j.dump(); got != before {
		t.Errorf("partial undo:\n%s", got)
	}
}

// A reference broken by hand is a conflict, not a database error.
func TestRedoRefusesBrokenReference(t *testing.T) {
	j := open(t)
	j.add("TODO: first")
	j.undo()
	db := j.raw()
	must(db.Exec("PRAGMA foreign_keys = OFF"))(t)
	// Redo restores todo rows for an entry that hand-made data leaves dangling.
	must(db.Exec("INSERT INTO entry_tags VALUES (99, 'orphan')"))(t)
	_, err := j.Redo(false)
	fails(t, err, errs.Conflict, "changed outside dayledger")
}
