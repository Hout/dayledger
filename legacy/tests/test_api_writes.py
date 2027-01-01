"""Write API: add, edit, delete, restore, todo changes, conflicts and backup."""

from __future__ import annotations

import json
import sqlite3
from collections.abc import Generator
from contextlib import closing
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

import pytest

from dayledger import api
from dayledger.config import Config, load_config
from dayledger.db import connect
from tests.conftest import invoke

pytestmark = pytest.mark.usefixtures("due_defaults")

NOW = datetime(2026, 12, 28, 12, 0, tzinfo=UTC)
TODO_ID = "261228-1"
BODY = f"Took the #bus\nTODO[{TODO_ID}]: Call #car"
# The same entry as the editor shows it.
SHOWN = f"{BODY} due:2026-12-30"


@pytest.fixture
def cfg(journal: Path) -> Config:
    at = "2026-12-28T09:15:00+01:00"
    code, _, err = invoke("add", "--at", at, "Took the #bus\nTODO: Call #car", journal=journal)
    assert code == 0, err
    return load_config(journal).with_zone("Europe/Amsterdam")


@pytest.fixture
def conn(journal: Path, cfg: Config) -> Generator[sqlite3.Connection]:
    with closing(connect(journal / "dayledger.db")) as connection:
        yield connection


@pytest.fixture
def send(conn: sqlite3.Connection, cfg: Config):
    def call(method: str, path: str, data: object = None) -> tuple[int, Any]:
        if data is None:
            body = b""
        else:
            body = data if isinstance(data, bytes) else json.dumps(data).encode()
        response = api.handle(conn, cfg, method, f"/api/v1{path}", "", body=body, now=NOW)
        assert not conn.in_transaction
        return response.status, json.loads(response.body)

    return call


def stored(conn: sqlite3.Connection) -> tuple[list[tuple[object, ...]], ...]:
    """Everything a rejected request must leave alone."""
    return tuple(
        [tuple(row) for row in conn.execute(f"SELECT * FROM {table} ORDER BY 1, 2")]
        for table in ("entries", "todos", "todo_events", "entry_tags", "todo_tags")
    )


def test_add_entry(send) -> None:
    status, entry = send("POST", "/entries", {"text": "Later #new\nTODO: Buy milk"})
    assert status == 201
    assert entry["id"] == 2
    assert entry["created_at"] == "2026-12-28T12:00:00Z"
    assert entry["tz"] == "Europe/Amsterdam"
    assert entry["tags"] == ["new"]
    assert [todo["id"] for todo in entry["todos"]] == ["261228-2"]


def test_add_entry_at_and_tz(send) -> None:
    data = {"text": "Trip", "at": "2026-12-27 23:30", "tz": "America/New_York"}
    status, entry = send("POST", "/entries", data)
    assert status == 201
    assert entry["created_at"] == "2026-12-28T04:30:00Z"
    assert (entry["local_date"], entry["display_date"]) == ("2026-12-27", "2026-12-28")


@pytest.mark.parametrize(
    "data",
    [
        {},
        {"text": "  \n "},
        {"text": None},
        {"text": 1},
        {"text": True},
        {"text": "a\x00b"},
        {"text": "a", "extra": "b"},
        {"text": "a", "at": "2026-03-29 02:30"},
        {"text": "a", "at": ""},
        {"text": "a", "tz": "Mars/Olympus"},
        {"text": "a", "tz": ""},
        {"text": f"TODO[{TODO_ID}]: duplicate"},
        ["text"],
        "text",
        b"{",
        b'{"text": "\\ud800"}',
        b'{"\\ud800": "a"}',
        b'{"text": "\xff"}',
        '{"text": "a"}'.encode("utf-16"),
        b"[" * 100_000,
        b'{"text": ' + b"9" * 5000 + b"}",
        b"",
    ],
)
def test_bad_add_is_400_and_stores_nothing(conn: sqlite3.Connection, send, data: object) -> None:
    before = stored(conn)
    status, response = send("POST", "/entries", data)
    assert status == 400, response
    assert response["error"]["code"] == "input"
    assert stored(conn) == before


def test_edit_entry_prose(send) -> None:
    new = f"Took the #train\nTODO[{TODO_ID}]: Call #car"
    data = {"text": f"{new} due:2026-12-30", "base_body": SHOWN}
    status, entry = send("PATCH", "/entries/1", data)
    assert status == 200
    assert entry["body"] == new
    assert entry["tags"] == ["train", "car"]


def test_edit_entry_time(send) -> None:
    status, entry = send("PATCH", "/entries/1", {"at": "2026-12-28 10:00"})
    assert status == 200
    assert entry["created_at"] == "2026-12-28T09:00:00Z"
    status, entry = send("PATCH", "/entries/1", {"tz": "UTC"})
    assert (status, entry["tz"]) == (200, "UTC")


def test_edit_entry_missing_todo_line_is_400(send) -> None:
    status, response = send("PATCH", "/entries/1", {"text": "No todos", "base_body": SHOWN})
    assert status == 400
    assert f"CANCELLED[{TODO_ID}]" in response["error"]["message"]


def test_edit_entry_adds_todo(send) -> None:
    data = {"text": f"{SHOWN}\nTODO: Wash #car", "base_body": SHOWN}
    status, entry = send("PATCH", "/entries/1", data)
    assert status == 200
    assert [todo["text"] for todo in entry["todos"]] == ["Call #car", "Wash #car"]
    assert entry["body"].endswith("]: Wash #car")


def test_entry_changed_by_cli_is_409(journal: Path, conn: sqlite3.Connection, send) -> None:
    assert invoke("entry", "edit", "1", "--text", "CLI wins", journal=journal)[0] == 0
    before = stored(conn)
    status, response = send("PATCH", "/entries/1", {"text": "Mine", "base_body": SHOWN})
    assert (status, response["error"]["code"]) == (409, "conflict")
    assert stored(conn) == before


@pytest.mark.parametrize(
    "data",
    [
        {},
        {"base_body": SHOWN},
        {"text": "a"},
        {"text": "", "base_body": SHOWN},
        {"at": None},
        {"tz": None},
        {"at": "2026-12-29 10:00"},
        {"body": "a"},
    ],
)
def test_bad_entry_patch_is_400(conn: sqlite3.Connection, send, data: object) -> None:
    before = stored(conn)
    assert send("PATCH", "/entries/1", data)[0] == 400
    assert stored(conn) == before


def test_delete_and_restore(send) -> None:
    assert send("DELETE", "/entries/1") == (200, {"id": 1, "todos_hidden": 1})
    assert send("DELETE", "/entries/1")[0] == 404
    status, entry = send("POST", "/entries/1/restore")
    assert (status, entry["id"], entry["deleted_at"]) == (200, 1, None)
    assert send("POST", "/entries/1/restore", {})[0] == 400


@pytest.mark.parametrize(
    ("method", "path"),
    [("DELETE", "/entries/1"), ("POST", "/entries/1/restore"), ("POST", "/backup")],
)
def test_bodyless_routes_take_no_fields(send, method: str, path: str) -> None:
    assert send(method, path, {"force": "true"})[0] == 400


@pytest.mark.parametrize(
    ("method", "path", "data"),
    [
        ("PATCH", "/entries/9", {"at": "2026-12-28 10:00"}),
        ("DELETE", "/entries/9", None),
        ("POST", "/entries/9/restore", None),
        ("PATCH", "/todos/261228", {"status": "done"}),
    ],
)
def test_write_to_missing_is_404(send, method: str, path: str, data: object) -> None:
    assert send(method, path, data)[0] == 404


@pytest.mark.parametrize(
    ("data", "expected"),
    [
        ({"status": "done"}, ("done", "normal", "2026-12-30")),
        ({"priority": "high"}, ("open", "high", "2026-12-30")),
        ({"due": "2027-01-08"}, ("open", "normal", "2027-01-08")),
        ({"due": None}, ("open", "normal", None)),
        ({"note": "hm"}, ("open", "normal", "2026-12-30")),
    ],
)
def test_patch_todo(send, data: dict[str, object], expected: tuple[object, ...]) -> None:
    status, todo = send("PATCH", f"/todos/{TODO_ID}", data)
    assert status == 200
    assert (todo["status"], todo["priority"], todo["due"]) == expected


def test_patch_todo_due_auto(send) -> None:
    send("PATCH", f"/todos/{TODO_ID}", {"due": None})
    assert send("PATCH", f"/todos/{TODO_ID}", {"due": "auto"})[1]["due"] == "2026-12-30"


def test_patch_todo_text(send) -> None:
    data = {"text": "Call #garage", "base_text": "Call #car"}
    status, todo = send("PATCH", f"/todos/{TODO_ID}", data)
    assert (status, todo["text"], todo["tags"]) == (200, "Call #garage", ["garage"])
    events = send("GET", f"/todos/{TODO_ID}/history")[1]["items"]
    assert [event["action"] for event in events] == ["created", "text"]
    assert events[-1]["at"] == "2026-12-28T12:00:00Z"


def test_todo_changed_by_cli_is_409(journal: Path, conn: sqlite3.Connection, send) -> None:
    assert invoke("todo", "edit", TODO_ID, "--text", "CLI wins", journal=journal)[0] == 0
    before = stored(conn)
    data = {"text": "Mine", "base_text": "Call #car", "status": "done"}
    status, response = send("PATCH", f"/todos/{TODO_ID}", data)
    assert (status, response["error"]["code"]) == (409, "conflict")
    assert stored(conn) == before


@pytest.mark.parametrize(
    "data",
    [
        {},
        {"base_text": "Call #car"},
        {"text": "a"},
        {"status": "closed"},
        {"status": None},
        {"priority": "urgent"},
        {"priority": None},
        {"note": None},
        {"note": " "},
        {"due": "none"},
        {"due": "tomorrow"},
        {"due": False},
        {"text": "a\nb", "base_text": "Call #car"},
        {"status": "done", "note": " "},
        {"id": "261228-2"},
    ],
)
def test_bad_todo_patch_is_400(conn: sqlite3.Connection, send, data: object) -> None:
    before = stored(conn)
    status, response = send("PATCH", f"/todos/{TODO_ID}", data)
    assert status == 400, response
    assert stored(conn) == before


def test_backup(journal: Path, send) -> None:
    status, response = send("POST", "/backup")
    assert status == 201
    target = Path(response["path"])
    assert target == journal.absolute() / "backups" / "journal-20261228-130000.db"
    with closing(sqlite3.connect(target)) as copy:
        assert copy.execute("SELECT COUNT(*) FROM entries").fetchone()[0] == 1


def test_backup_never_overwrites(journal: Path, send) -> None:
    target = Path(send("POST", "/backup")[1]["path"])
    before = target.read_bytes()
    status, response = send("POST", "/backup")
    assert (status, response["error"]["code"]) == (409, "conflict")
    assert "--force" not in response["error"]["message"]
    assert target.read_bytes() == before


@pytest.mark.parametrize("version", [0, 99])
@pytest.mark.parametrize(
    ("method", "path", "data"),
    [("POST", "/entries", {"text": "a"}), ("POST", "/backup", None)],
)
def test_write_to_other_schema_version_is_503(
    conn: sqlite3.Connection, send, version: int, method: str, path: str, data: object
) -> None:
    conn.execute(f"PRAGMA user_version = {version}")
    before = stored(conn)
    assert send(method, path, data)[0] == 503
    assert stored(conn) == before


def test_schema_changed_just_before_write_is_503(
    conn: sqlite3.Connection, send, monkeypatch: pytest.MonkeyPatch
) -> None:
    """The version is checked inside the write transaction, not only before it."""
    monkeypatch.setattr(api, "check_schema", lambda _: None)
    conn.execute("PRAGMA user_version = 99")
    before = stored(conn)
    assert send("POST", "/entries", {"text": "a"})[0] == 503
    assert stored(conn) == before


def test_locked_database_is_503(conn: sqlite3.Connection, journal: Path, send) -> None:
    conn.execute("PRAGMA busy_timeout = 10")
    with closing(connect(journal / "dayledger.db")) as writer:
        writer.execute("BEGIN IMMEDIATE")
        status, response = send("POST", "/entries", {"text": "a"})
        writer.execute("ROLLBACK")
    assert (status, response["error"]["code"]) == (503, "database")
