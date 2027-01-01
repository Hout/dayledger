"""Read API: routes, validation and error mapping, without sockets."""

from __future__ import annotations

import json
import sqlite3
from collections.abc import Generator
from contextlib import closing
from dataclasses import replace
from datetime import UTC, datetime
from pathlib import Path
from typing import Any
from urllib.parse import quote

import pytest

from dayledger import api
from dayledger.config import Config, load_config
from dayledger.db import connect, delete_entry, edit_todo
from tests.conftest import invoke

pytestmark = pytest.mark.usefixtures("due_defaults")

NOW = datetime(2027, 1, 5, 12, 0, tzinfo=UTC)
TODO_ID = "261228-1"


def add(journal: Path, at: str, text: str, *extra: str) -> None:
    code, _, err = invoke("add", "--at", at, *extra, text, journal=journal)
    assert code == 0, err


@pytest.fixture
def cfg(journal: Path) -> Config:
    add(journal, "2026-12-28T09:15:00+01:00", "Took the #bus\nTODO: Call #car")
    add(journal, "2026-12-29T10:00:00+01:00", "Second \u202e entry")
    return load_config(journal).with_zone("Europe/Amsterdam")


@pytest.fixture
def conn(journal: Path, cfg: Config) -> Generator[sqlite3.Connection]:
    with closing(connect(journal / "dayledger.db")) as connection:
        yield connection


@pytest.fixture
def get(conn: sqlite3.Connection, cfg: Config):
    def call(path: str, query: str = "", method: str = "GET") -> tuple[int, Any]:
        response = api.handle(conn, cfg, method, f"/api/v1{path}", query, now=NOW)
        assert not conn.in_transaction
        return response.status, json.loads(response.body)

    return call


def test_meta(get) -> None:
    status, data = get("/meta")
    assert status == 200
    assert data["today"] == "2027-01-05"
    assert data["zone"] == "Europe/Amsterdam"
    assert data["date_format"] == "%Y-%m-%d"
    assert data["default_priority"] == "normal"
    assert data["working_days"] == [0, 1, 2, 3, 4]


def test_meta_identifies_the_journal(
    get, conn: sqlite3.Connection, cfg: Config, tmp_path: Path
) -> None:
    def journal_id(config: Config) -> str:
        return json.loads(api.handle(conn, config, "GET", "/api/v1/meta", "").body)["journal"]

    own = get("/meta")[1]["journal"]
    assert own == journal_id(cfg)
    assert own != journal_id(replace(cfg, data_dir=tmp_path / "other"))


def test_entry_fields(get) -> None:
    status, entry = get("/entries/1")
    assert status == 200
    assert entry["created_at"] == "2026-12-28T08:15:00Z"
    assert entry["created_display"] == "2026-12-28 09:15 Europe/Amsterdam"
    assert entry["display_date"] == "2026-12-28"
    assert entry["display_day"] == "Monday 2026-12-28"
    assert entry["display_time"] == "09:15"
    assert entry["editable_body"] == f"{entry['body']} due:2026-12-30"
    assert entry["deleted_at"] is None
    assert entry["deleted_display"] is None
    (todo,) = entry["todos"]
    assert (todo["due"], todo["due_display"]) == ("2026-12-30", "2026-12-30")
    assert todo["text_display"] == "Call #car"


def test_display_fields_escape_but_raw_fields_do_not(get) -> None:
    entry = get("/entries/2")[1]
    assert entry["body"] == "Second \u202e entry"
    assert entry["body_display"] == "Second \\u202e entry"


def test_display_date_uses_config_zone(journal: Path, get) -> None:
    add(journal, "2026-12-31T20:00:00-05:00", "New York evening", "--tz", "America/New_York")
    entry = get("/entries/3")[1]
    assert entry["local_date"] == "2026-12-31"
    assert entry["display_date"] == "2027-01-01"


@pytest.mark.parametrize(
    ("query", "ids"),
    [
        ("", [2, 1]),
        ("date=2026-12-28", [1]),
        ("from=2026-12-29", [2]),
        ("to=2026-12-28", [1]),
        ("tag=Car", [1]),
        ("tag=nope", []),
        ("tag=bus", [1]),
        ("q=call", [1]),
        ("q=%23bus&limit=0", [1]),
    ],
)
def test_list_entries(get, query: str, ids: list[int]) -> None:
    status, data = get("/entries", query)
    assert status == 200
    assert [item["id"] for item in data["items"]] == ids


@pytest.mark.parametrize(
    ("limit", "count", "has_more"),
    [("1", 1, True), ("2", 2, False), ("0", 2, False), ("9" * 40, 2, False)],
)
def test_has_more(get, limit: str, count: int, has_more: bool) -> None:
    data = get("/entries", f"limit={limit}")[1]
    assert (len(data["items"]), data["has_more"]) == (count, has_more)


def test_deleted_entries(journal: Path, get) -> None:
    assert invoke("entry", "delete", "1", journal=journal)[0] == 0
    status, data = get("/entries/deleted")
    assert status == 200
    assert [item["id"] for item in data["items"]] == [1]
    assert data["items"][0]["deleted_display"].endswith("Europe/Amsterdam")
    assert get("/entries/1")[0] == 404
    assert get(f"/todos/{TODO_ID}")[0] == 404
    assert get("/todos")[1]["items"] == []
    assert get("/tags")[1]["items"] == []


@pytest.mark.parametrize(
    ("query", "count"),
    [
        ("", 1),
        ("status=open&priority=normal&tag=car", 1),
        ("status=done", 0),
        ("overdue=true", 1),
        ("overdue=false", 1),
        ("no_due=1", 0),
        ("due_before=2026-12-30", 0),
        ("due_after=2026-12-29", 1),
        ("q=call", 1),
    ],
)
def test_list_todos(get, query: str, count: int) -> None:
    status, data = get("/todos", query)
    assert status == 200
    assert len(data["items"]) == count
    assert data["has_more"] is False


def test_todo_and_history(conn: sqlite3.Connection, cfg: Config, get) -> None:
    edit_todo(conn, cfg, TODO_ID, due="none", note="later \u202e", now=NOW)
    status, todo = get(f"/todos/{TODO_ID}")
    assert status == 200
    assert (todo["id"], todo["due"], todo["due_display"]) == (TODO_ID, None, None)
    events = get(f"/todos/{TODO_ID}/history")[1]["items"]
    assert [event["action"] for event in events] == ["created", "due", "note"]
    assert events[1]["old_display"] == "2026-12-30"
    assert events[1]["new_display"] is None
    assert events[2]["note_display"] == "later \\u202e"
    assert events[2]["at_display"] == "2027-01-05 13:00 Europe/Amsterdam"


def test_tags(get) -> None:
    assert get("/tags")[1]["items"] == [{"tag": "bus", "count": 1}, {"tag": "car", "count": 1}]


def test_export(conn: sqlite3.Connection, cfg: Config) -> None:
    response = api.handle(conn, cfg, "GET", "/api/v1/export", "")
    assert response.status == 200
    assert response.content_type == "text/markdown; charset=utf-8"
    assert "Second \u202e entry" in response.body.decode()


@pytest.mark.parametrize(
    ("path", "query"),
    [
        ("/entries", "date=28-12-2026"),
        ("/entries", "from="),
        ("/entries", "limit=-1"),
        ("/entries", "limit=ten"),
        ("/entries", "untagged=true&tag=bus"),
        ("/entries", "nope=1"),
        ("/entries", "tag=a&tag=b"),
        ("/entries", "q=%ff"),
        ("/entries", "q=%zz"),
        ("/entries", "q=%ed%a0%80"),
        ("/entries", "q=é"),
        ("/meta", "limit=1"),
        ("/todos", "status=closed"),
        ("/todos", "priority=urgent"),
        ("/todos", "overdue=maybe"),
        ("/todos", "due_before=soon"),
        ("/todos", "untagged=maybe"),
    ],
)
def test_bad_input_is_400(get, path: str, query: str) -> None:
    status, data = get(path, query)
    assert status == 400
    assert data["error"]["code"] == "input"
    assert data["error"]["message"]


@pytest.mark.parametrize(
    "path",
    [
        "/nope",
        "/entries/99",
        "/entries/0",
        "/entries/abc",
        "/entries/9999999999999999999",
        "/entries/" + "9" * 5000,
        "/todos/261228",
        "/todos/261228-9/history",
    ],
)
def test_not_found(get, path: str) -> None:
    status, data = get(path)
    assert status == 404
    assert data["error"]["code"] == "not_found"


def test_wrong_method_is_405(conn: sqlite3.Connection, cfg: Config) -> None:
    response = api.handle(conn, cfg, "POST", "/api/v1/meta", "")
    assert response.status == 405
    assert ("Allow", "GET") in response.headers


@pytest.mark.parametrize("version", [0, 99])
def test_other_schema_version_is_503(conn: sqlite3.Connection, get, version: int) -> None:
    conn.execute(f"PRAGMA user_version = {version}")
    status, data = get("/entries")
    assert status == 503
    assert data["error"]["code"] == "database"


def test_read_while_another_connection_writes(journal: Path, get) -> None:
    with closing(connect(journal / "dayledger.db")) as writer:
        writer.execute("BEGIN IMMEDIATE")
        writer.execute("UPDATE entries SET body = 'uncommitted' WHERE id = 1")
        status, entry = get("/entries/1")
        writer.execute("ROLLBACK")
    assert status == 200
    assert entry["body"].startswith("Took")


def test_unexpected_error_is_generic(
    get, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    def boom(*_: object) -> None:
        raise RuntimeError("secret journal text")

    monkeypatch.setattr(api, "all_tags", boom)
    status, data = get("/tags")
    assert status == 500
    assert data["error"] == {"code": "internal", "message": "Internal error"}
    captured = capsys.readouterr()
    assert "secret" not in captured.out + captured.err
    assert "RuntimeError" in captured.err


def test_meta_formats_today(conn: sqlite3.Connection, cfg: Config) -> None:
    custom = replace(cfg, date_format="%d/%m/%Y")
    data = json.loads(api.handle(conn, custom, "GET", "/api/v1/meta", "", now=NOW).body)
    assert (data["today"], data["today_display"]) == ("2027-01-05", "05/01/2027")


def test_editable_body_has_an_escaped_display_form(get) -> None:
    entry = get("/entries/2")[1]
    assert entry["editable_body"] == "Second \u202e entry"
    assert entry["editable_body_display"] == "Second \\u202e entry"


def test_todo_patch_succeeds_if_entry_is_deleted_right_after(
    conn: sqlite3.Connection, cfg: Config, monkeypatch: pytest.MonkeyPatch
) -> None:
    def edit_then_delete(*args: Any, **kwargs: Any) -> None:
        edit_todo(*args, **kwargs)
        delete_entry(conn, 1)

    monkeypatch.setattr(api, "edit_todo", edit_then_delete)
    path = f"/api/v1/todos/{TODO_ID}"
    response = api.handle(conn, cfg, "PATCH", path, "", body=b'{"status": "done"}', now=NOW)
    assert response.status == 200
    assert json.loads(response.body)["status"] == "done"


@pytest.mark.parametrize("query", ["", "q=item&"])
def test_todos_are_paged(journal: Path, get, query: str) -> None:
    add(journal, "2026-12-30T10:00:00+01:00", "\n".join(f"TODO: item {n}" for n in range(21)))

    def page(extra: str) -> tuple[int, bool]:
        status, data = get("/todos", f"{query}{extra}")
        assert status == 200, data
        return len(data["items"]), data["has_more"]

    total = 21 if query else 22
    assert page("") == (20, True)
    assert page("limit=2") == (2, True)
    assert page(f"limit={total}") == (total, False)
    assert page("limit=0") == (total, False)


def test_entry_view_reads_todos_once(get, conn: sqlite3.Connection) -> None:
    statements: list[str] = []
    conn.set_trace_callback(statements.append)
    status, entry = get("/entries/1")
    assert status == 200
    assert len(entry["todos"]) == 1
    assert sum("FROM todos" in statement for statement in statements) == 1


@pytest.mark.parametrize("query", ["CAFÉ", "éCOLE", "STRASSE", "ÜBER"])
def test_search_ignores_case_beyond_ascii(journal: Path, get, query: str) -> None:
    add(journal, "2026-12-30T10:00:00+01:00", "café École Straße\nTODO: café école straße #über")

    for path in ("/entries", "/todos"):
        status, data = get(path, f"q={quote(query)}")
        assert status == 200, data
        assert len(data["items"]) == 1, path
