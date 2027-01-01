"""The completed-todo view: repository, API and CLI."""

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
from dayledger.db import Match, connect, delete_entry, edit_todo, list_todos
from tests.conftest import invoke

pytestmark = pytest.mark.usefixtures("due_defaults")

NOW = datetime(2026, 4, 1, 12, tzinfo=UTC)
ENTRIES = (
    ("2026-03-02T09:00:00+01:00", "TODO: Call #car\nTODO: Pay #work prio:high"),
    ("2026-03-03T09:00:00+01:00", "TODO: Send\nTODO: Still open\nTODO: Dropped"),
)


@pytest.fixture
def cfg(journal: Path, monkeypatch: pytest.MonkeyPatch) -> Config:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    for at, text in ENTRIES:
        code, _, err = invoke("add", "--at", at, text, journal=journal)
        assert code == 0, err
    return load_config(journal).with_zone("Europe/Amsterdam")


@pytest.fixture
def conn(journal: Path, cfg: Config) -> Generator[sqlite3.Connection]:
    with closing(connect(journal / "dayledger.db")) as connection:
        # 29 March 2026 is the 23-hour day in Amsterdam: 28T23:00Z to 29T22:00Z.
        mark(connection, cfg, "260302-1", "done", "2026-03-28T22:59:59")
        mark(connection, cfg, "260302-2", "done", "2026-03-28T23:00:00")
        mark(connection, cfg, "260303-1", "done", "2026-03-29T22:00:00")
        mark(connection, cfg, "260303-3", "cancelled", "2026-03-29T12:00:00")
        yield connection


def mark(conn: sqlite3.Connection, cfg: Config, todo_id: str, status: str, at: str) -> None:
    now = datetime.fromisoformat(at).replace(tzinfo=UTC)
    edit_todo(conn, cfg, todo_id, status=status, now=now)


def completed(conn: sqlite3.Connection, **filters: object) -> list[str]:
    return [row["id"] for row in list_todos(conn, completed=True, **filters)]  # ty: ignore[invalid-argument-type]


def test_newest_completion_first(conn: sqlite3.Connection) -> None:
    assert completed(conn) == ["260303-1", "260302-2", "260302-1"]
    assert completed(conn, limit=2) == ["260303-1", "260302-2"]


def test_bounds_are_half_open(conn: sqlite3.Connection, cfg: Config) -> None:
    after, before = cfg.local_day_bounds_utc(datetime(2026, 3, 29).date())
    assert completed(conn, completed_after_utc=after, completed_before_utc=before) == ["260302-2"]


def test_latest_completion_counts(conn: sqlite3.Connection, cfg: Config) -> None:
    mark(conn, cfg, "260302-1", "open", "2026-04-01T10:00:00")
    assert completed(conn) == ["260303-1", "260302-2"]
    mark(conn, cfg, "260302-1", "done", "2026-04-02T10:00:00")
    rows = list_todos(conn, completed=True)
    assert [row["id"] for row in rows] == ["260302-1", "260303-1", "260302-2"]
    assert rows[0]["completed_at"] == "2026-04-02T10:00:00Z"


def test_filters_combine_and_deleted_entries_are_hidden(conn: sqlite3.Connection) -> None:
    assert completed(conn, match=Match(tags=("car",))) == ["260302-1"]
    assert completed(conn, priority="high") == ["260302-2"]
    delete_entry(conn, 1)
    assert completed(conn) == ["260303-1"]


def get(conn: sqlite3.Connection, cfg: Config, route: str, query: str) -> tuple[int, Any]:
    response = api.handle(conn, cfg, "GET", f"/api/v1/{route}", query, now=NOW)
    return response.status, json.loads(response.body)


def test_api_lists_completed_todos(conn: sqlite3.Connection, cfg: Config) -> None:
    status, data = get(conn, cfg, "todos", "completed=true&from=2026-03-29&to=2026-03-30")
    assert status == 200
    assert [item["id"] for item in data["items"]] == ["260303-1", "260302-2"]
    first = data["items"][0]
    assert first["completed_at"] == "2026-03-29T22:00:00Z"
    assert first["completed_time"] == "00:00"
    assert first["completed_day"] == "Monday 2026-03-30"
    assert get(conn, cfg, "todos", "completed=true&status=done&limit=1")[1]["has_more"]
    assert "completed_at" not in get(conn, cfg, "todos", "status=done")[1]["items"][0]


@pytest.mark.parametrize(
    "query",
    [
        "from=2026-03-29",
        "to=2026-03-29",
        "completed=false&from=2026-03-29",
        "completed=true&status=open",
        "completed=true&from=29-03-2026",
    ],
)
def test_api_rejects(conn: sqlite3.Connection, cfg: Config, query: str) -> None:
    assert get(conn, cfg, "todos", query)[0] == 400


@pytest.mark.parametrize("day", ["2026-03-28", "2026-03-29", "2026-03-30"])
def test_list_matches_overview_count(conn: sqlite3.Connection, cfg: Config, day: str) -> None:
    listed = get(conn, cfg, "todos", f"completed=true&from={day}&to={day}")[1]["items"]
    overview = get(conn, cfg, "overview", f"period=day&date={day}")[1]
    assert overview["totals"]["completed"] == len(listed) == 1


def test_cli_lists_completed_todos(conn: sqlite3.Connection, journal: Path) -> None:
    span = ("--from", "2026-03-29", "--to", "2026-03-30")
    code, out, err = invoke("todos", "--completed", *span, journal=journal)
    assert code == 0, err
    first, second = out.splitlines()
    assert first.startswith("2026-03-30 00:00 Europe/Amsterdam  [260303-1] Send")
    assert second.startswith("2026-03-29 00:00 Europe/Amsterdam  [260302-2] Pay")
    out = invoke("todos", "--completed", "--tag", "car", "--json", journal=journal)[1]
    assert [(t["id"], t["completed_at"]) for t in json.loads(out)] == [
        ("260302-1", "2026-03-28T22:59:59Z")
    ]


def test_cli_done_status_is_unchanged(conn: sqlite3.Connection, journal: Path) -> None:
    out = invoke("todos", "--status", "done", journal=journal)[1]
    assert [line.split()[0] for line in out.splitlines()] == [
        "[260302-2]",
        "[260302-1]",
        "[260303-1]",
    ]
    assert "completed_at" not in invoke("todos", "--json", journal=journal)[1]


@pytest.mark.parametrize(
    "args",
    [("--from", "2026-03-29"), ("--to", "2026-03-29"), ("--completed", "--status", "open")],
)
def test_cli_rejects(conn: sqlite3.Connection, journal: Path, args: tuple[str, ...]) -> None:
    assert invoke("todos", *args, journal=journal)[0] == 1
