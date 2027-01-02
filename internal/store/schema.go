package store

import "slices"

// SchemaVersion is the user_version this program reads and writes.
const SchemaVersion = 7

// ChangeLogKeep is how many change_log rows the triggers keep.
const ChangeLogKeep = 5000

var schemaStatements = append([]string{
	`CREATE TABLE entries (
        id INTEGER PRIMARY KEY,
        created_at TEXT NOT NULL,
        tz TEXT NOT NULL,
        local_date TEXT NOT NULL,
        body TEXT NOT NULL CHECK (length(trim(body)) > 0),
        deleted_at TEXT,
        subject TEXT CHECK (subject IS NULL OR (length(trim(subject)) > 0 AND instr(subject, char(10)) = 0))
    )`,
	`CREATE TABLE entry_tags (
        entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
        tag TEXT NOT NULL,
        PRIMARY KEY (entry_id, tag)
    )`,
	`CREATE TABLE todos (
        id TEXT PRIMARY KEY,
        entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
        ordinal INTEGER NOT NULL CHECK (ordinal > 0),
        text TEXT NOT NULL,
        status TEXT NOT NULL CHECK (status IN ('open','done','cancelled')),
        due TEXT,
        priority TEXT NOT NULL CHECK (priority IN ('low','normal','high')),
        created_at TEXT NOT NULL,
        scheduled TEXT,
        blocked TEXT CHECK (blocked IS NULL OR status = 'open'),
        UNIQUE (entry_id, ordinal)
    )`,
	`CREATE TABLE todo_tags (
        todo_id TEXT NOT NULL REFERENCES todos(id) ON DELETE CASCADE,
        tag TEXT NOT NULL,
        PRIMARY KEY (todo_id, tag)
    )`,
	`CREATE TABLE todo_events (
        id INTEGER PRIMARY KEY,
        todo_id TEXT NOT NULL REFERENCES todos(id) ON DELETE RESTRICT,
        at TEXT NOT NULL,
        action TEXT NOT NULL CHECK (
            action IN ('created','status','due','scheduled','priority','note','text','blocked','unblocked')
        ),
        old_value TEXT,
        new_value TEXT,
        note TEXT
    )`,
	`CREATE INDEX idx_entries_local_date ON entries(local_date)`,
	`CREATE INDEX idx_entries_deleted_at ON entries(deleted_at)`,
	`CREATE INDEX idx_entry_tags_tag ON entry_tags(tag)`,
	`CREATE INDEX idx_todos_status ON todos(status)`,
	`CREATE INDEX idx_todos_due ON todos(due)`,
	`CREATE INDEX idx_todo_events_todo ON todo_events(todo_id)`,
	`CREATE INDEX idx_todos_scheduled ON todos(scheduled)`,
	`CREATE TABLE change_log (
            seq INTEGER PRIMARY KEY AUTOINCREMENT,
            kind TEXT NOT NULL CHECK (kind IN ('entry','todo')),
            entity_id TEXT NOT NULL,
            op TEXT NOT NULL CHECK (op IN ('insert','update')),
            fields TEXT NOT NULL,
            at TEXT NOT NULL
        )`,
	`CREATE TABLE change_meta (
            one INTEGER PRIMARY KEY CHECK (one = 1),
            epoch TEXT NOT NULL,
            pruned_through INTEGER NOT NULL
        )`,
	`INSERT INTO change_meta VALUES (1, lower(hex(randomblob(8))), 0)`,
	`CREATE TRIGGER change_log_prune AFTER INSERT ON change_log
            WHEN new.seq > 5000 BEGIN
            DELETE FROM change_log WHERE seq <= new.seq - 5000;
            UPDATE change_meta SET pruned_through = new.seq - 5000;
        END`,
	`CREATE TRIGGER change_log_entries_insert AFTER INSERT ON entries BEGIN
                INSERT INTO change_log (kind, entity_id, op, fields, at) VALUES ('entry', new.id, 'insert', '', strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));
            END`,
	changeLogEntriesUpdate,
	`CREATE TRIGGER change_log_todos_insert AFTER INSERT ON todos BEGIN
                INSERT INTO change_log (kind, entity_id, op, fields, at) VALUES ('todo', new.id, 'insert', '', strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));
            END`,
	`CREATE TRIGGER change_log_todos_update AFTER UPDATE ON todos
                WHEN old.text IS NOT new.text OR old.status IS NOT new.status OR old.due IS NOT new.due OR old.scheduled IS NOT new.scheduled OR old.priority IS NOT new.priority OR old.blocked IS NOT new.blocked BEGIN
                INSERT INTO change_log (kind, entity_id, op, fields, at) VALUES ('todo', new.id, 'update', rtrim(iif(old.text IS NOT new.text, 'text,', '') || iif(old.status IS NOT new.status, 'status,', '') || iif(old.due IS NOT new.due, 'due,', '') || iif(old.scheduled IS NOT new.scheduled, 'scheduled,', '') || iif(old.priority IS NOT new.priority, 'priority,', '') || iif(old.blocked IS NOT new.blocked, 'blocked,', ''), ','), strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));
            END`,
}, undoStatements(undoTables)...)

// Statements that take a database from the version in the key to the next.
var migrations = map[int][]string{
	1: {
		`ALTER TABLE entries ADD COLUMN deleted_at TEXT`,
		`CREATE INDEX idx_entries_deleted_at ON entries(deleted_at)`,
	},
	2: {
		`ALTER TABLE todos ADD COLUMN scheduled TEXT`,
		`CREATE INDEX idx_todos_scheduled ON todos(scheduled)`,
		`ALTER TABLE todo_events RENAME TO todo_events_old`,
		`CREATE TABLE todo_events (
        id INTEGER PRIMARY KEY,
        todo_id TEXT NOT NULL REFERENCES todos(id) ON DELETE RESTRICT,
        at TEXT NOT NULL,
        action TEXT NOT NULL CHECK (
            action IN ('created','status','due','scheduled','priority','note','text')
        ),
        old_value TEXT,
        new_value TEXT,
        note TEXT
    )`,
		`INSERT INTO todo_events SELECT * FROM todo_events_old`,
		`DROP TABLE todo_events_old`,
		`CREATE INDEX idx_todo_events_todo ON todo_events(todo_id)`,
	},
	3: {
		`ALTER TABLE todos ADD COLUMN blocked TEXT CHECK (blocked IS NULL OR status = 'open')`,
		`ALTER TABLE todo_events RENAME TO todo_events_old`,
		`CREATE TABLE todo_events (
        id INTEGER PRIMARY KEY,
        todo_id TEXT NOT NULL REFERENCES todos(id) ON DELETE RESTRICT,
        at TEXT NOT NULL,
        action TEXT NOT NULL CHECK (
            action IN ('created','status','due','scheduled','priority','note','text','blocked','unblocked')
        ),
        old_value TEXT,
        new_value TEXT,
        note TEXT
    )`,
		`INSERT INTO todo_events SELECT * FROM todo_events_old`,
		`DROP TABLE todo_events_old`,
		`CREATE INDEX idx_todo_events_todo ON todo_events(todo_id)`,
	},
	4: {
		`CREATE TABLE change_log (
            seq INTEGER PRIMARY KEY AUTOINCREMENT,
            kind TEXT NOT NULL CHECK (kind IN ('entry','todo')),
            entity_id TEXT NOT NULL,
            op TEXT NOT NULL CHECK (op IN ('insert','update')),
            fields TEXT NOT NULL,
            at TEXT NOT NULL
        )`,
		`CREATE TABLE change_meta (
            one INTEGER PRIMARY KEY CHECK (one = 1),
            epoch TEXT NOT NULL,
            pruned_through INTEGER NOT NULL
        )`,
		`INSERT INTO change_meta VALUES (1, lower(hex(randomblob(8))), 0)`,
		`CREATE TRIGGER change_log_prune AFTER INSERT ON change_log
            WHEN new.seq > 5000 BEGIN
            DELETE FROM change_log WHERE seq <= new.seq - 5000;
            UPDATE change_meta SET pruned_through = new.seq - 5000;
        END`,
		`CREATE TRIGGER change_log_entries_insert AFTER INSERT ON entries BEGIN
                INSERT INTO change_log (kind, entity_id, op, fields, at) VALUES ('entry', new.id, 'insert', '', strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));
            END`,
		`CREATE TRIGGER change_log_entries_update AFTER UPDATE ON entries
                WHEN old.created_at IS NOT new.created_at OR old.local_date IS NOT new.local_date OR old.body IS NOT new.body OR old.deleted_at IS NOT new.deleted_at BEGIN
                INSERT INTO change_log (kind, entity_id, op, fields, at) VALUES ('entry', new.id, 'update', rtrim(iif(old.created_at IS NOT new.created_at, 'created_at,', '') || iif(old.local_date IS NOT new.local_date, 'local_date,', '') || iif(old.body IS NOT new.body, 'body,', '') || iif(old.deleted_at IS NOT new.deleted_at, 'deleted_at,', ''), ','), strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));
            END`,
		`CREATE TRIGGER change_log_todos_insert AFTER INSERT ON todos BEGIN
                INSERT INTO change_log (kind, entity_id, op, fields, at) VALUES ('todo', new.id, 'insert', '', strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));
            END`,
		`CREATE TRIGGER change_log_todos_update AFTER UPDATE ON todos
                WHEN old.text IS NOT new.text OR old.status IS NOT new.status OR old.due IS NOT new.due OR old.scheduled IS NOT new.scheduled OR old.priority IS NOT new.priority OR old.blocked IS NOT new.blocked BEGIN
                INSERT INTO change_log (kind, entity_id, op, fields, at) VALUES ('todo', new.id, 'update', rtrim(iif(old.text IS NOT new.text, 'text,', '') || iif(old.status IS NOT new.status, 'status,', '') || iif(old.due IS NOT new.due, 'due,', '') || iif(old.scheduled IS NOT new.scheduled, 'scheduled,', '') || iif(old.priority IS NOT new.priority, 'priority,', '') || iif(old.blocked IS NOT new.blocked, 'blocked,', ''), ','), strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));
            END`,
	},
	5: undoStatements(undoTablesV6),
	6: slices.Concat([]string{
		`ALTER TABLE entries ADD COLUMN subject TEXT CHECK (subject IS NULL OR (length(trim(subject)) > 0 AND instr(subject, char(10)) = 0))`,
		`DROP TRIGGER change_log_entries_update`,
		changeLogEntriesUpdate,
		`DROP TRIGGER undo_entries_insert`,
		`DROP TRIGGER undo_entries_update`,
		`DROP TRIGGER undo_entries_delete`,
	}, undoTriggers(undoTables[0])),
}

// changeLogEntriesUpdate logs changes to the columns of an entry that views show
// (schema v7: with the subject).
const changeLogEntriesUpdate = `CREATE TRIGGER change_log_entries_update AFTER UPDATE ON entries
                WHEN old.created_at IS NOT new.created_at OR old.local_date IS NOT new.local_date OR old.body IS NOT new.body OR old.deleted_at IS NOT new.deleted_at OR old.subject IS NOT new.subject BEGIN
                INSERT INTO change_log (kind, entity_id, op, fields, at) VALUES ('entry', new.id, 'update', rtrim(iif(old.created_at IS NOT new.created_at, 'created_at,', '') || iif(old.local_date IS NOT new.local_date, 'local_date,', '') || iif(old.body IS NOT new.body, 'body,', '') || iif(old.deleted_at IS NOT new.deleted_at, 'deleted_at,', '') || iif(old.subject IS NOT new.subject, 'subject,', ''), ','), strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));
            END`
