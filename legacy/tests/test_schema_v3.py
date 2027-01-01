"""Schema v3: todos.scheduled, the 'scheduled' event, and the pre-migration backup."""

from __future__ import annotations

import sqlite3
import stat
import threading
from contextlib import closing
from pathlib import Path

import pytest

from dayledger import db
from dayledger.db import connect, init_db
from dayledger.errors import DatabaseError

V2 = """
CREATE TABLE entries (
    id INTEGER PRIMARY KEY, created_at TEXT NOT NULL, tz TEXT NOT NULL,
    local_date TEXT NOT NULL, body TEXT NOT NULL CHECK (length(trim(body)) > 0),
    deleted_at TEXT);
CREATE TABLE entry_tags (
    entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    tag TEXT NOT NULL, PRIMARY KEY (entry_id, tag));
CREATE TABLE todos (
    id TEXT PRIMARY KEY,
    entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    ordinal INTEGER NOT NULL CHECK (ordinal > 0), text TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('open','done','cancelled')), due TEXT,
    priority TEXT NOT NULL CHECK (priority IN ('low','normal','high')),
    created_at TEXT NOT NULL, UNIQUE (entry_id, ordinal));
CREATE TABLE todo_tags (
    todo_id TEXT NOT NULL REFERENCES todos(id) ON DELETE CASCADE,
    tag TEXT NOT NULL, PRIMARY KEY (todo_id, tag));
CREATE TABLE todo_events (
    id INTEGER PRIMARY KEY,
    todo_id TEXT NOT NULL REFERENCES todos(id) ON DELETE RESTRICT,
    at TEXT NOT NULL,
    action TEXT NOT NULL CHECK (
        action IN ('created','status','due','priority','note','text')),
    old_value TEXT, new_value TEXT, note TEXT);
CREATE INDEX idx_entries_local_date ON entries(local_date);
CREATE INDEX idx_entries_deleted_at ON entries(deleted_at);
CREATE INDEX idx_entry_tags_tag ON entry_tags(tag);
CREATE INDEX idx_todos_status ON todos(status);
CREATE INDEX idx_todos_due ON todos(due);
CREATE INDEX idx_todo_events_todo ON todo_events(todo_id);
INSERT INTO entries VALUES (1, '2026-12-28T08:15:00Z', 'Europe/Amsterdam', '2026-12-28',
    'TODO[261228-1]: Legacy', NULL);
INSERT INTO todos VALUES ('261228-1', 1, 1, 'Legacy', 'open', '2026-12-30', 'normal',
    '2026-12-28T08:15:00Z');
INSERT INTO todo_events VALUES (7, '261228-1', '2026-12-28T08:15:00Z', 'created', NULL,
    'status=open', NULL);
INSERT INTO todo_events VALUES (9, '261228-1', '2026-12-28T09:00:00Z', 'note', NULL,
    NULL, 'kept');
PRAGMA user_version = 2;
"""


@pytest.fixture
def v2_path(tmp_path: Path) -> Path:
    path = tmp_path / "dayledger.db"
    with closing(sqlite3.connect(path)) as conn:
        conn.executescript(V2)
    return path


def migrate(path: Path) -> None:
    with closing(connect(path)) as conn:
        init_db(conn)


def rows(path: Path, sql: str) -> list[tuple[object, ...]]:
    with closing(sqlite3.connect(path)) as conn:
        return conn.execute(sql).fetchall()


def backups(path: Path) -> list[Path]:
    return sorted((path.parent / "backups").glob("*.db"))


def shape(path: Path) -> dict[str, object]:
    names = rows(path, "SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name")
    return {
        "columns": {n: rows(path, f"PRAGMA table_info({n})") for (n,) in names},
        "keys": {n: rows(path, f"PRAGMA foreign_key_list({n})") for (n,) in names},
        "indexes": rows(
            path,
            "SELECT name, tbl_name FROM sqlite_master WHERE type = 'index' ORDER BY name",
        ),
    }


def test_migration_keeps_events_and_adds_scheduled(v2_path: Path) -> None:
    before = rows(v2_path, "SELECT * FROM todo_events ORDER BY id")
    migrate(v2_path)
    assert rows(v2_path, "PRAGMA user_version") == [(5,)]
    assert rows(v2_path, "SELECT * FROM todo_events ORDER BY id") == before
    assert rows(v2_path, "SELECT due, scheduled FROM todos") == [("2026-12-30", None)]
    assert rows(v2_path, "PRAGMA foreign_key_check") == []


def test_migrated_event_table_keeps_its_constraints(v2_path: Path) -> None:
    migrate(v2_path)
    insert = "INSERT INTO todo_events (todo_id, at, action) VALUES (?, 'now', ?)"
    with closing(connect(v2_path)) as conn:
        conn.execute(insert, ("261228-1", "scheduled"))
        with pytest.raises(sqlite3.IntegrityError):
            conn.execute(insert, ("261228-1", "bogus"))
        with pytest.raises(sqlite3.IntegrityError):
            conn.execute(insert, ("261228-9", "note"))
        with pytest.raises(sqlite3.IntegrityError):
            conn.execute("DELETE FROM todos WHERE id = '261228-1'")


def test_migrated_schema_matches_fresh(v2_path: Path, tmp_path: Path) -> None:
    fresh = tmp_path / "fresh" / "dayledger.db"
    fresh.parent.mkdir()
    migrate(fresh)
    migrate(v2_path)
    assert shape(v2_path) == shape(fresh)


def test_migration_backs_up_the_old_database_once(v2_path: Path) -> None:
    migrate(v2_path)
    migrate(v2_path)
    [backup] = backups(v2_path)
    assert backup.name.startswith("dayledger-pre-v5-")
    assert rows(backup, "PRAGMA user_version") == [(2,)]
    assert rows(backup, "SELECT id FROM todos") == [("261228-1",)]
    assert stat.S_IMODE(backup.stat().st_mode) == 0o600
    assert stat.S_IMODE(backup.parent.stat().st_mode) == 0o700


def test_new_database_is_not_backed_up(tmp_path: Path) -> None:
    path = tmp_path / "dayledger.db"
    migrate(path)
    migrate(path)
    assert not (tmp_path / "backups").exists()


def test_failed_migration_leaves_v2(v2_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setitem(db.MIGRATIONS, 2, (*db.MIGRATIONS[2], "SELECT * FROM missing"))
    with pytest.raises(DatabaseError):
        migrate(v2_path)
    assert rows(v2_path, "PRAGMA user_version") == [(2,)]
    assert rows(v2_path, "SELECT COUNT(*) FROM todo_events") == [(2,)]
    assert "scheduled" not in str(rows(v2_path, "PRAGMA table_info(todos)"))


def test_no_migration_without_backup(v2_path: Path) -> None:
    (v2_path.parent / "backups").write_text("in the way")
    with pytest.raises(Exception, match="Cannot write"):
        migrate(v2_path)
    assert rows(v2_path, "PRAGMA user_version") == [(2,)]


def test_parallel_openers_migrate_once(v2_path: Path) -> None:
    errors: list[BaseException] = []

    def run() -> None:
        try:
            migrate(v2_path)
        except BaseException as exc:
            errors.append(exc)

    threads = [threading.Thread(target=run) for _ in range(6)]
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join()
    assert errors == []
    assert len(backups(v2_path)) == 1


def test_migration_from_v3_adds_blocked(v2_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    with monkeypatch.context() as local:
        local.setattr(db, "SCHEMA_VERSION", 3)
        migrate(v2_path)
    before = rows(v2_path, "SELECT * FROM todo_events ORDER BY id")
    migrate(v2_path)
    assert rows(v2_path, "PRAGMA user_version") == [(5,)]
    assert rows(v2_path, "SELECT * FROM todo_events ORDER BY id") == before
    assert rows(v2_path, "SELECT blocked FROM todos") == [(None,)]
    assert rows(v2_path, "PRAGMA foreign_key_check") == []
    assert len(backups(v2_path)) == 2
