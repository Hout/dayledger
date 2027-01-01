"""The change log: what triggers record, cursor polling, pruning and file replacement."""

from __future__ import annotations

import shutil
import sqlite3
from collections.abc import Generator
from contextlib import closing
from pathlib import Path

import pytest

from dayledger import changes
from dayledger.db import connect, init_db
from tests.conftest import invoke


def _run(journal: Path, *args: str) -> None:
    code, _, err = invoke(*args, journal=journal)
    assert code == 0, err


def _add(journal: Path, text: str) -> None:
    _run(journal, "add", "--at", "2026-12-21T09:00", "--text", text)


@pytest.fixture
def conn(journal: Path) -> Generator[sqlite3.Connection]:
    _add(journal, "first")
    with closing(connect(journal / "dayledger.db")) as opened:
        yield opened


def _seen(conn: sqlite3.Connection, cursor: changes.Cursor) -> list[tuple[str, str, str]]:
    result = changes.poll(conn, cursor)
    assert result.changes is not None
    return [(c.kind, c.entity_id, c.op) for c in result.changes]


def test_new_entry_and_todo_are_logged(journal: Path, conn: sqlite3.Connection) -> None:
    cursor = changes.current(conn)
    _add(journal, "TODO: a")
    assert _seen(conn, cursor) == [("entry", "2", "insert"), ("todo", "261221-1", "insert")]


def test_update_names_the_changed_fields(journal: Path, conn: sqlite3.Connection) -> None:
    _add(journal, "TODO: a")
    cursor = changes.current(conn)
    _run(journal, "todo", "edit", "261221-1", "--status", "done")
    result = changes.poll(conn, cursor)
    assert result.changes is not None
    assert [(c.kind, c.op, c.fields) for c in result.changes] == [
        ("todo", "update", ("status",)),
        ("entry", "insert", ()),  # the DONE entry
    ]
    assert result.cursor.seq == result.changes[-1].seq


def test_soft_delete_is_logged(journal: Path, conn: sqlite3.Connection) -> None:
    cursor = changes.current(conn)
    _run(journal, "entry", "delete", "1")
    result = changes.poll(conn, cursor)
    assert result.changes is not None
    assert [c.fields for c in result.changes] == [("deleted_at",)]


def test_update_without_a_change_is_not_logged(conn: sqlite3.Connection) -> None:
    cursor = changes.current(conn)
    conn.execute("UPDATE entries SET body = body")
    assert _seen(conn, cursor) == []


def test_log_is_pruned_and_an_old_cursor_resets(conn: sqlite3.Connection) -> None:
    old = changes.current(conn)
    for n in range(changes.KEEP + 5):
        conn.execute("UPDATE entries SET body = ?", (f"text {n}",))
    assert conn.execute("SELECT count(*) FROM change_log").fetchone()[0] == changes.KEEP
    result = changes.poll(conn, old)
    assert result.changes is None
    assert result.cursor == changes.current(conn)


@pytest.mark.parametrize(
    "stale",
    [
        lambda c: changes.Cursor("another", c.seq),
        lambda c: changes.Cursor(c.epoch, c.seq + 100),
    ],
    ids=["other epoch", "ahead of the log"],
)
def test_foreign_cursor_resets(conn: sqlite3.Connection, stale) -> None:
    assert changes.poll(conn, stale(changes.current(conn))).changes is None


def test_backup_gets_its_own_epoch(journal: Path, conn: sqlite3.Connection, tmp_path: Path) -> None:
    target = tmp_path / "copy.db"
    _run(journal, "backup", str(target))
    with closing(connect(target)) as copy:
        assert changes.current(copy).epoch != changes.current(conn).epoch


def test_feed_version_moves_on_a_commit(journal: Path) -> None:
    _add(journal, "first")
    with changes.Feed(journal / "dayledger.db") as feed:
        before = feed.version()
        assert feed.version() == before
        _add(journal, "second")
        assert feed.version() != before


def test_feed_follows_a_replaced_database(journal: Path, tmp_path: Path) -> None:
    other = tmp_path / "other"
    _add(journal, "old")
    _add(other, "new")
    path = journal / "dayledger.db"
    with changes.Feed(path) as feed:
        before = feed.version()
        aside = journal / "old"
        aside.mkdir()
        for file in journal.glob("dayledger.db*"):
            file.rename(aside / file.name)
        # Nothing is created while the file is gone.
        assert feed.version() == before
        assert not path.exists()
        shutil.copy(other / "dayledger.db", path)
        assert feed.version() != before
        assert feed.conn.execute("SELECT body FROM entries").fetchone()[0] == "new"
    with closing(connect(path)) as check:
        assert check.execute("PRAGMA integrity_check").fetchone()[0] == "ok"


def test_migration_from_v4_adds_the_log(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    journal.mkdir(mode=0o700)
    path = journal / "dayledger.db"
    with monkeypatch.context() as old:
        old.setattr("dayledger.db.SCHEMA_VERSION", 4)
        old.setattr("dayledger.db.SCHEMA_STATEMENTS", _v4_statements())
        with closing(connect(path)) as opened:
            init_db(opened)
    with closing(connect(path)) as opened:
        init_db(opened)
        assert changes.current(opened).seq == 0
        triggers = "SELECT count(*) FROM sqlite_master WHERE type = 'trigger'"
        assert opened.execute(triggers).fetchone()[0] == 5
    assert len(list((journal / "backups").glob("dayledger-pre-v5-*.db"))) == 1


def _v4_statements() -> tuple[str, ...]:
    from dayledger import db

    return tuple(s for s in db.SCHEMA_STATEMENTS if "change_" not in s)
