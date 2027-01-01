package store

import (
	"slices"
	"strings"
)

// UndoKeep is how many actions can be undone.
const UndoKeep = 100

type undoTable struct {
	name    string
	columns []string
}

// undoTables are the tables that undo restores, with all their columns. A new
// column needs a migration that recreates the triggers to include it.
var undoTables = []undoTable{
	{"entries", []string{"id", "created_at", "tz", "local_date", "body", "deleted_at", "subject"}},
	{"entry_tags", []string{"entry_id", "tag"}},
	{"todos", []string{
		"id", "entry_id", "ordinal", "text", "status", "due", "priority", "created_at", "scheduled", "blocked",
	}},
	{"todo_tags", []string{"todo_id", "tag"}},
	{"todo_events", []string{"id", "todo_id", "at", "action", "old_value", "new_value", "note"}},
}

// undoTablesV6 are the tables as schema v6 logged them, for the migration that
// created the undo log: a migration must not change when a column is added.
var undoTablesV6 = slices.Concat(
	[]undoTable{{"entries", undoTables[0].columns[:6]}}, undoTables[1:])

// list joins one rendering of each column, where COL stands for its name.
func (t undoTable) list(pattern, separator string) string {
	out := make([]string, len(t.columns))
	for i, column := range t.columns {
		out[i] = strings.ReplaceAll(pattern, "COL", column)
	}
	return strings.Join(out, separator)
}

// image is the row as JSON; row is "old" or "new".
func (t undoTable) image(row string) string {
	return "json_object(" + t.list("'COL', "+row+".COL", ", ") + ")"
}

func (t undoTable) trigger(event, when, before, after string) string {
	return "CREATE TRIGGER undo_" + t.name + "_" + strings.ToLower(event) + " AFTER " + event + " ON " + t.name +
		when + " BEGIN INSERT INTO action_changes (action_id, tbl, before, after) SELECT action_id, '" +
		t.name + "', " + before + ", " + after + " FROM action_recording; END"
}

// undoStatements create the undo log of schema v6. It fills only while a row in
// action_recording names the action being written.
func undoStatements(tables []undoTable) []string {
	statements := []string{
		`CREATE TABLE actions (
            id INTEGER PRIMARY KEY,
            label TEXT NOT NULL,
            at TEXT NOT NULL,
            undone INTEGER NOT NULL DEFAULT 0 CHECK (undone IN (0, 1))
        )`,
		`CREATE TABLE action_changes (
            id INTEGER PRIMARY KEY,
            action_id INTEGER NOT NULL REFERENCES actions(id) ON DELETE CASCADE,
            tbl TEXT NOT NULL,
            before TEXT,
            after TEXT,
            CHECK (before IS NOT NULL OR after IS NOT NULL)
        )`,
		`CREATE INDEX idx_action_changes_action ON action_changes(action_id)`,
		`CREATE TABLE action_recording (
            one INTEGER PRIMARY KEY CHECK (one = 1),
            action_id INTEGER NOT NULL
        )`,
		// IDs of rows that undo removed, so that they are never given out again.
		`CREATE TABLE reserved_ids (
            kind TEXT NOT NULL CHECK (kind IN ('entry','todo')),
            id TEXT NOT NULL,
            PRIMARY KEY (kind, id)
        )`,
	}
	for _, t := range tables {
		statements = append(statements, undoTriggers(t)...)
	}
	return statements
}

// undoTriggers log the inserts, updates and deletes of a table.
func undoTriggers(t undoTable) []string {
	changed := " WHEN " + t.list("old.COL IS NOT new.COL", " OR ")
	return []string{
		t.trigger("INSERT", "", "NULL", t.image("new")),
		t.trigger("UPDATE", changed, t.image("old"), t.image("new")),
		t.trigger("DELETE", "", t.image("old"), "NULL"),
	}
}
