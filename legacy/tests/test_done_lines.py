"""DONE[<id>] and CANCELLED[<id>] lines in a new entry close existing todos."""

from __future__ import annotations

import json
import sqlite3
from collections.abc import Generator
from contextlib import closing
from pathlib import Path

import pytest

from dayledger import api
from dayledger.config import load_config
from dayledger.db import connect
from dayledger.parse import parse_entry
from tests.conftest import invoke

AT = "2026-12-28T09:15:00+01:00"
LATER = "2026-12-29T09:15:00+01:00"
FIRST = "261228-1"
SECOND = "261228-2"


def add(journal: Path, text: str, at: str = LATER) -> tuple[int, str, str]:
    return invoke("add", "--at", at, text, journal=journal)


@pytest.fixture
def todos(journal: Path) -> Path:
    code, _, err = add(journal, "TODO: Fix login\nTODO: Book dentist", at=AT)
    assert code == 0, err
    return journal


@pytest.fixture
def conn(todos: Path) -> Generator[sqlite3.Connection]:
    with closing(connect(todos / "dayledger.db")) as connection:
        yield connection


def status(conn: sqlite3.Connection, todo_id: str) -> str:
    return conn.execute("SELECT status FROM todos WHERE id = ?", (todo_id,)).fetchone()[0]


def events(conn: sqlite3.Connection, todo_id: str) -> list[tuple[object, ...]]:
    rows = conn.execute(
        "SELECT action, old_value, new_value, note FROM todo_events "
        "WHERE todo_id = ? AND action != 'created' ORDER BY id",
        (todo_id,),
    )
    return [tuple(row) for row in rows]


def stored(conn: sqlite3.Connection) -> list[list[tuple[object, ...]]]:
    return [
        [tuple(row) for row in conn.execute(f"SELECT * FROM {table} ORDER BY 1, 2")]
        for table in ("entries", "todos", "todo_events", "entry_tags", "todo_tags")
    ]


@pytest.mark.parametrize(
    ("line", "note"),
    [
        (f"DONE[{FIRST}]", None),
        (f"done[{FIRST}]:", None),
        (f"- Done[{FIRST}]: shipped it ", "shipped it"),
        (f"  * DONE[{FIRST}]:shipped", "shipped"),
    ],
)
def test_parse_done(line: str, note: str | None) -> None:
    parsed = parse_entry(f"Prose\n{line}\n")
    assert [(item.id, item.note) for item in parsed.closings] == [(FIRST, note)]
    assert parsed.todos == ()


@pytest.mark.parametrize(
    "line",
    [
        "DONE: foo",
        "DONE",
        f"DONE[{FIRST}] no colon",
        f"Not DONE[{FIRST}]",
        "DONE[1]",
        f"TODO: check DONE[{FIRST}]",
    ],
)
def test_parse_done_ignores_other_text(line: str) -> None:
    assert parse_entry(line).closings == ()


def test_add_closes_todo(todos: Path, conn: sqlite3.Connection) -> None:
    code, out, err = add(todos, f"Fixed.\nDONE[{FIRST}]: released #work")
    assert code == 0, err
    assert f"[{FIRST}] Fix login" in out
    assert "done" in out
    assert status(conn, FIRST) == "done"
    assert status(conn, SECOND) == "open"
    assert events(conn, FIRST) == [
        ("status", "open", "done", None),
        ("note", None, None, "released #work"),
    ]
    body = conn.execute("SELECT body FROM entries WHERE id = 2").fetchone()[0]
    assert body == f"Fixed.\nDONE[{FIRST}]: released #work"


def test_add_closes_several(todos: Path, conn: sqlite3.Connection) -> None:
    code, _, err = add(todos, f"DONE[{FIRST}]\nDONE[{SECOND}]")
    assert code == 0, err
    assert (status(conn, FIRST), status(conn, SECOND)) == ("done", "done")


def test_done_todo_gets_note_only(todos: Path, conn: sqlite3.Connection) -> None:
    assert add(todos, f"DONE[{FIRST}]")[0] == 0
    assert add(todos, f"DONE[{FIRST}]: again")[0] == 0
    assert events(conn, FIRST) == [
        ("status", "open", "done", None),
        ("note", None, None, "again"),
    ]


def test_cancelled_todo_becomes_done(todos: Path, conn: sqlite3.Connection) -> None:
    assert invoke("todo", "edit", FIRST, "--status", "cancelled", journal=todos)[0] == 0
    assert add(todos, f"DONE[{FIRST}]")[0] == 0
    assert status(conn, FIRST) == "done"


def test_close_todo_created_in_same_entry(todos: Path, conn: sqlite3.Connection) -> None:
    code, _, err = add(todos, "TODO[261229-1]: Call\nDONE[261229-1]")
    assert code == 0, err
    assert status(conn, "261229-1") == "done"


@pytest.mark.parametrize(
    ("line", "exit_code"),
    [
        ("DONE[261228-9]", 2),
        ("DONE[261228-1]\nDONE[261228-1]", 1),
    ],
)
def test_bad_done_stores_nothing(
    todos: Path, conn: sqlite3.Connection, line: str, exit_code: int
) -> None:
    before = stored(conn)
    code, _, err = add(todos, f"TODO: New #x\nDONE[{SECOND}]: ok\n{line}")
    assert code == exit_code, err
    assert stored(conn) == before


def test_done_needs_exact_id(todos: Path, conn: sqlite3.Connection) -> None:
    assert add(todos, "TODO[261229-10]: Call")[0] == 0
    assert add(todos, "DONE[261229-1]")[0] == 2
    assert status(conn, "261229-10") == "open"


def test_done_of_deleted_entry_is_refused(todos: Path, conn: sqlite3.Connection) -> None:
    assert invoke("entry", "delete", "1", journal=todos)[0] == 0
    before = stored(conn)
    assert add(todos, f"DONE[{FIRST}]")[0] == 2
    assert stored(conn) == before


@pytest.fixture
def closed(todos: Path) -> Path:
    code, _, err = add(todos, f"Fixed.\nDONE[{FIRST}]: released")
    assert code == 0, err
    return todos


def edit(
    journal: Path, monkeypatch: pytest.MonkeyPatch, text: str, editor: bool
) -> tuple[int, str, str]:
    if not editor:
        return invoke("entry", "edit", "2", "--text", text, journal=journal)
    monkeypatch.setattr("dayledger.cli.edit_text_in_editor", lambda initial="": text)
    return invoke("entry", "edit", "2", "--editor", journal=journal)


@pytest.mark.parametrize("editor", [False, True])
def test_edit_adding_done_closes_todo(
    closed: Path, conn: sqlite3.Connection, monkeypatch: pytest.MonkeyPatch, editor: bool
) -> None:
    text = f"Fixed.\nDONE[{FIRST}]: released\nDONE[{SECOND}]: booked"
    code, out, err = edit(closed, monkeypatch, text, editor)
    assert code == 0, err
    assert f"[{SECOND}] Book dentist" in out
    assert status(conn, SECOND) == "done"
    assert events(conn, SECOND) == [
        ("status", "open", "done", None),
        ("note", None, None, "booked"),
    ]
    assert len(events(conn, FIRST)) == 2


@pytest.mark.parametrize(
    ("line", "exit_code"),
    [
        ("DONE[261228-9]", 2),
        (f"DONE[{SECOND}]\nDONE[{SECOND}]", 1),
        (f"DONE[{SECOND}]\nCANCELLED[{SECOND}]", 1),
    ],
)
def test_edit_with_bad_done_stores_nothing(
    closed: Path, conn: sqlite3.Connection, line: str, exit_code: int
) -> None:
    before = stored(conn)
    text = f"Changed #x.\nDONE[{FIRST}]: released\n{line}"
    code, _, err = invoke("entry", "edit", "2", "--text", text, journal=closed)
    assert code == exit_code, err
    assert stored(conn) == before


def test_edit_changing_done_to_cancelled(closed: Path, conn: sqlite3.Connection) -> None:
    code, _, err = invoke("entry", "edit", "2", "--text", f"CANCELLED[{FIRST}]", journal=closed)
    assert code == 0, err
    assert status(conn, FIRST) == "cancelled"


@pytest.mark.parametrize(
    "text",
    [f"Better.\nDONE[{FIRST}]: released", f"Fixed.\ndone[{FIRST}]: reworded", "Fixed."],
)
def test_edit_keeps_existing_done_without_effect(
    closed: Path, conn: sqlite3.Connection, text: str
) -> None:
    assert invoke("todo", "edit", FIRST, "--status", "open", journal=closed)[0] == 0
    before = events(conn, FIRST)
    code, _, err = invoke("entry", "edit", "2", "--text", text, journal=closed)
    assert code == 0, err
    assert status(conn, FIRST) == "open"
    assert events(conn, FIRST) == before


def _send(
    conn: sqlite3.Connection, journal: Path, method: str, path: str, data: object
) -> tuple[int, str]:
    cfg = load_config(journal).with_zone("Europe/Amsterdam")
    body = json.dumps(data).encode()
    response = api.handle(conn, cfg, method, f"/api/v1{path}", "", body=body)
    return response.status, response.body.decode()


def test_api_add_closes_todo(todos: Path, conn: sqlite3.Connection) -> None:
    code, body = _send(conn, todos, "POST", "/entries", {"text": f"DONE[{FIRST}]"})
    assert code == 201, body
    assert status(conn, FIRST) == "done"


@pytest.mark.parametrize(
    ("text", "expected"),
    [("DONE[261228-9]", 404), (f"DONE[{FIRST}]\nDONE[{FIRST}]", 400)],
)
def test_api_bad_done_stores_nothing(
    todos: Path, conn: sqlite3.Connection, text: str, expected: int
) -> None:
    before = stored(conn)
    assert _send(conn, todos, "POST", "/entries", {"text": text})[0] == expected
    assert stored(conn) == before


def test_api_edit_adding_done_closes_todo(todos: Path, conn: sqlite3.Connection) -> None:
    body = conn.execute("SELECT body FROM entries WHERE id = 1").fetchone()[0]
    body = json.loads(_send(conn, todos, "GET", "/entries/1", None)[1])["editable_body"]
    data = {"text": f"{body}\nDONE[{FIRST}]", "base_body": body}
    code, response = _send(conn, todos, "PATCH", "/entries/1", data)
    assert code == 200, response
    assert status(conn, FIRST) == "done"


def test_api_stale_edit_does_not_close(todos: Path, conn: sqlite3.Connection) -> None:
    before = stored(conn)
    data = {"text": f"DONE[{FIRST}]", "base_body": "Old body"}
    assert _send(conn, todos, "PATCH", "/entries/1", data)[0] == 409
    assert stored(conn) == before


@pytest.mark.parametrize(
    ("line", "note"),
    [(f"CANCELLED[{FIRST}]", None), (f"- cancelled[{FIRST}]: not needed", "not needed")],
)
def test_parse_cancelled(line: str, note: str | None) -> None:
    parsed = parse_entry(line)
    assert [(c.status, c.id, c.note) for c in parsed.closings] == [("cancelled", FIRST, note)]


@pytest.mark.parametrize("line", ["CANCELLED: foo", f"CANCELED[{FIRST}]"])
def test_parse_cancelled_ignores_other_text(line: str) -> None:
    assert parse_entry(line).closings == ()


def test_add_cancels_todo(todos: Path, conn: sqlite3.Connection) -> None:
    code, out, err = add(todos, f"CANCELLED[{FIRST}]: obsolete\nDONE[{SECOND}]")
    assert code == 0, err
    assert "cancelled" in out
    assert (status(conn, FIRST), status(conn, SECOND)) == ("cancelled", "done")
    assert events(conn, FIRST) == [
        ("status", "open", "cancelled", None),
        ("note", None, None, "obsolete"),
    ]


def test_done_and_cancelled_same_todo_stores_nothing(todos: Path, conn: sqlite3.Connection) -> None:
    before = stored(conn)
    assert add(todos, f"DONE[{FIRST}]\nCANCELLED[{FIRST}]")[0] == 1
    assert stored(conn) == before


@pytest.mark.parametrize(
    ("keyword", "expected"), [("CLOSE", "done"), ("close", "done"), ("Cancel", "cancelled")]
)
def test_keyword_aliases(
    todos: Path, conn: sqlite3.Connection, keyword: str, expected: str
) -> None:
    code, _, err = add(todos, f"- {keyword}[{FIRST}]: why")
    assert code == 0, err
    assert status(conn, FIRST) == expected
    assert events(conn, FIRST) == [
        ("status", "open", expected, None),
        ("note", None, None, "why"),
    ]


def test_edit_rewording_done_as_close_has_no_effect(closed: Path, conn: sqlite3.Connection) -> None:
    assert invoke("todo", "edit", FIRST, "--status", "open", journal=closed)[0] == 0
    code, _, err = invoke("entry", "edit", "2", "--text", f"CLOSE[{FIRST}]", journal=closed)
    assert code == 0, err
    assert status(conn, FIRST) == "open"
