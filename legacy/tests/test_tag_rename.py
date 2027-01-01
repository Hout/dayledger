"""'dayledger tag rename' rewrites a tag in entries and todos, or changes nothing."""

from __future__ import annotations

import sqlite3
from collections.abc import Generator
from contextlib import closing
from pathlib import Path

import pytest

from dayledger.config import load_config
from dayledger.db import connect, edit_entry, get_entry
from dayledger.errors import ConflictError
from dayledger.parse import rename_tag
from tests.conftest import invoke

AT = "2026-12-28T09:15:00+01:00"
TODO = "261228-1"


@pytest.mark.parametrize(
    ("text", "expected"),
    [
        ("#bus #Bus (#BUS)", "#car #car (#car)"),
        ("#bus-stop #bus_2 #buses a#bus", "#bus-stop #bus_2 #buses a#bus"),
        ("##bus\n- TODO: ride #bus\n", "##car\n- TODO: ride #car\n"),
        ("no tags", "no tags"),
    ],
)
def test_rename_in_text(text: str, expected: str) -> None:
    assert rename_tag(text, "bus", "car") == expected


def add(journal: Path, text: str) -> None:
    code, _, err = invoke("add", "--at", AT, text, journal=journal)
    assert code == 0, err


def rename(journal: Path, *args: str) -> tuple[int, str, str]:
    return invoke("tag", "rename", *args, journal=journal)


@pytest.fixture
def conn(journal: Path) -> Generator[sqlite3.Connection]:
    add(journal, "Rode the #Bus\nTODO: buy #bus ticket")
    with closing(connect(journal / "dayledger.db")) as connection:
        yield connection


def rows(conn: sqlite3.Connection, sql: str) -> list[tuple[object, ...]]:
    return [tuple(row) for row in conn.execute(sql)]


def stored(conn: sqlite3.Connection) -> list[list[tuple[object, ...]]]:
    return [
        rows(conn, f"SELECT * FROM {table} ORDER BY 1, 2")
        for table in ("entries", "todos", "todo_events", "entry_tags", "todo_tags")
    ]


def backups(journal: Path) -> list[Path]:
    return sorted((journal / "backups").glob("*.db"))


def body(conn: sqlite3.Connection, entry_id: int = 1) -> str:
    return conn.execute("SELECT body FROM entries WHERE id = ?", (entry_id,)).fetchone()[0]


def test_rename_entries_todos_and_history(journal: Path, conn: sqlite3.Connection) -> None:
    code, out, err = rename(journal, "#BUS", "#Tram")
    assert code == 0, err
    assert "renamed #bus -> #tram: 1 entry, 1 todo" in out
    assert body(conn) == f"Rode the #tram\nTODO[{TODO}]: buy #tram ticket"
    assert rows(conn, "SELECT text FROM todos") == [("buy #tram ticket",)]
    assert rows(conn, "SELECT tag FROM entry_tags") == [("tram",)]
    assert rows(conn, "SELECT tag FROM todo_tags") == [("tram",)]
    assert rows(
        conn, "SELECT action, old_value, new_value FROM todo_events WHERE action = 'text'"
    ) == [("text", "buy #bus ticket", "buy #tram ticket")]


def test_backup_holds_the_old_tag(journal: Path, conn: sqlite3.Connection) -> None:
    code, out, err = rename(journal, "bus", "tram")
    assert code == 0, err
    code, _, err = rename(journal, "tram", "train")
    assert code == 0, err
    first, second = sorted(backups(journal), key=lambda path: path.stat().st_mtime_ns)
    assert str(first) in out
    for path, tag in ((first, "bus"), (second, "tram")):
        with closing(sqlite3.connect(path)) as copy:
            assert copy.execute("SELECT tag FROM entry_tags").fetchall() == [(tag,)]


def test_merge_needs_flag(journal: Path, conn: sqlite3.Connection) -> None:
    add(journal, "#car and #bus")
    before = stored(conn)
    code, _, err = rename(journal, "bus", "car")
    assert code == 1
    assert "--merge" in err
    assert stored(conn) == before
    assert backups(journal) == []

    code, out, err = rename(journal, "bus", "car", "--merge")
    assert code == 0, err
    assert "2 entries, 1 todo" in out
    assert body(conn, 2) == "#car and #car"
    assert rows(conn, "SELECT tag FROM entry_tags WHERE entry_id = 2") == [("car",)]


def test_dry_run_writes_nothing(journal: Path, conn: sqlite3.Connection) -> None:
    before = stored(conn)
    code, out, err = rename(journal, "bus", "tram", "--dry-run")
    assert code == 0, err
    assert "would rename #bus -> #tram: 1 entry, 1 todo" in out
    assert stored(conn) == before
    assert backups(journal) == []


@pytest.mark.parametrize(
    ("args", "code"),
    [
        (("nope", "tram"), 2),
        (("bus", "BUS"), 1),
        (("bus", "two words"), 1),
        (("bus", "##tram"), 1),
        (("bus", ""), 1),
    ],
)
def test_rejected(
    journal: Path, conn: sqlite3.Connection, args: tuple[str, str], code: int
) -> None:
    before = stored(conn)
    assert rename(journal, *args)[0] == code
    assert stored(conn) == before
    assert backups(journal) == []


def test_rollback_when_another_tag_would_be_lost(journal: Path) -> None:
    add(journal, "fine #bus-\nTODO: odd #bus-#car")
    with closing(connect(journal / "dayledger.db")) as conn:
        before = stored(conn)
        code, _, err = rename(journal, "bus-", "bus")
        assert code == 1
        assert "tags" in err
        assert stored(conn) == before
    assert backups(journal) == []


def test_deleted_entry_is_renamed_too(journal: Path, conn: sqlite3.Connection) -> None:
    assert invoke("entry", "delete", "1", journal=journal)[0] == 0
    code, out, err = rename(journal, "bus", "tram")
    assert code == 0, err
    assert "1 deleted entry" in out
    assert invoke("entry", "restore", "1", journal=journal)[0] == 0
    assert invoke("tags", journal=journal)[1] == "tram  (1)\n"


def test_unicode_and_closing_lines(journal: Path, conn: sqlite3.Connection) -> None:
    add(journal, f"DONE[{TODO}]: paid at #Café")
    events = rows(conn, "SELECT * FROM todo_events WHERE action != 'text'")
    code, _, err = rename(journal, "café", "thé")
    assert code == 0, err
    assert body(conn, 2) == f"DONE[{TODO}]: paid at #thé"
    assert rows(conn, "SELECT * FROM todo_events WHERE action != 'text'") == events


def test_open_editor_gets_conflict(journal: Path, conn: sqlite3.Connection) -> None:
    base = get_entry(conn, 1)["body"]
    assert rename(journal, "bus", "tram")[0] == 0
    with pytest.raises(ConflictError):
        edit_entry(conn, load_config(journal), 1, text=base, editor_base=base)
