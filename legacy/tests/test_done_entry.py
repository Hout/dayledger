"""Completing a todo writes a `DONE[id]` entry."""

from __future__ import annotations

import sqlite3
from collections.abc import Generator
from contextlib import closing
from pathlib import Path

import pytest

from dayledger import api
from dayledger.config import load_config
from dayledger.db import connect
from tests.conftest import invoke

ID = "261221-1"
DONE_AT_9 = ("add", "--at", "2026-12-21T09:00", "--text", "TODO: water plants #home")


def _run(journal: Path, *args: str) -> str:
    code, out, err = invoke(*args, journal=journal)
    assert code == 0, err
    return out


@pytest.fixture
def conn(journal: Path) -> Generator[sqlite3.Connection]:
    _run(journal, *DONE_AT_9)
    with closing(connect(journal / "dayledger.db")) as opened:
        yield opened


def _bodies(conn: sqlite3.Connection) -> list[str]:
    """Entries after the one that created the todo."""
    return [r["body"] for r in conn.execute("SELECT body FROM entries WHERE id > 1 ORDER BY id")]


def test_completing_writes_an_entry(journal: Path, conn: sqlite3.Connection) -> None:
    out = _run(journal, "todo", "edit", ID, "--status", "done")
    assert "logged as #2" in out
    assert _bodies(conn) == [f"DONE[{ID}]"]
    row = conn.execute("SELECT * FROM entries WHERE id = 2").fetchone()
    event = conn.execute("SELECT at FROM todo_events WHERE action = 'status'").fetchone()
    assert row["created_at"] == event["at"]


def test_note_goes_on_the_line_with_its_tags(journal: Path, conn: sqlite3.Connection) -> None:
    _run(journal, "todo", "edit", ID, "--status", "done", "--note", "all\nof them #garden")
    assert _bodies(conn) == [f"DONE[{ID}]: all of them #garden"]
    tags = [r["tag"] for r in conn.execute("SELECT tag FROM entry_tags WHERE entry_id = 2")]
    assert tags == ["garden"]
    notes = [r["note"] for r in conn.execute("SELECT note FROM todo_events WHERE action = 'note'")]
    assert len(notes) == 1


@pytest.mark.parametrize(
    "args",
    [("--status", "cancelled"), ("--note", "n"), ("--priority", "high")],
    ids=["cancelled", "note only", "priority"],
)
def test_other_edits_write_none(
    journal: Path, conn: sqlite3.Connection, args: tuple[str, str]
) -> None:
    _run(journal, "todo", "edit", ID, *args)
    assert _bodies(conn) == []


def test_reopen_keeps_it_and_each_completion_is_logged(
    journal: Path, conn: sqlite3.Connection
) -> None:
    for status in ("done", "done", "open", "done"):
        _run(journal, "todo", "edit", ID, "--status", status)
    assert _bodies(conn) == [f"DONE[{ID}]"] * 2


def test_typed_done_line_stays_the_only_entry(journal: Path, conn: sqlite3.Connection) -> None:
    _run(journal, "add", "--text", f"DONE[{ID}]: typed")
    _run(journal, "todo", "edit", ID, "--status", "done")
    assert _bodies(conn) == [f"DONE[{ID}]: typed"]


def test_editing_the_entry_does_not_complete_again(journal: Path, conn: sqlite3.Connection) -> None:
    _run(journal, "todo", "edit", ID, "--status", "done")
    _run(journal, "todo", "edit", ID, "--status", "open")
    _run(journal, "entry", "edit", "2", "--text", f"DONE[{ID}]\nmore")
    assert conn.execute("SELECT status FROM todos").fetchone()[0] == "open"


def test_can_be_turned_off(journal: Path, conn: sqlite3.Connection) -> None:
    (journal / "config.toml").write_text("[todos]\ndone_entry = false\n")
    out = _run(journal, "todo", "edit", ID, "--status", "done")
    assert "logged" not in out
    assert _bodies(conn) == []


def test_setting_must_be_a_boolean(journal: Path, conn: sqlite3.Connection) -> None:
    (journal / "config.toml").write_text('[todos]\ndone_entry = "no"\n')
    code, _, err = invoke("todos", journal=journal)
    assert code == 1
    assert "done_entry" in err


def test_web_api_completion_writes_it_too(journal: Path, conn: sqlite3.Connection) -> None:
    body = b'{"status": "done", "note": "from the page"}'
    response = api.handle(conn, load_config(journal), "PATCH", f"/api/v1/todos/{ID}", "", body=body)
    assert response.status == 200
    assert _bodies(conn) == [f"DONE[{ID}]: from the page"]
