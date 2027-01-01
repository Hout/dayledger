"""Web API for planned days: plan preview and apply, postpone, overview load."""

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
from dayledger.db import connect, edit_todo
from tests.conftest import invoke

# Monday and Wednesday of the same week.
NOW = datetime(2026, 12, 28, 12, 0, tzinfo=UTC)
WEDNESDAY = datetime(2026, 12, 30, 12, 0, tzinfo=UTC)
A, B, C = "261228-1", "261228-2", "261228-3"


@pytest.fixture
def cfg(journal: Path) -> Config:
    journal.mkdir(mode=0o700)
    (journal / "config.toml").write_text(
        '[format]\ndate = "%d-%m-%Y"\ntimezone = "Europe/Amsterdam"\n[todos]\nmax_per_workday = 1\n'
    )
    day = "plan:2026-12-28"
    text = f"TODO: A {day}\nTODO: B #x {day}\nTODO: C {day} due:2026-12-31"
    code, _, err = invoke("add", "--at", "2026-12-28T09:00:00+01:00", text, journal=journal)
    assert code == 0, err
    return load_config(journal)


@pytest.fixture
def conn(journal: Path, cfg: Config) -> Generator[sqlite3.Connection]:
    with closing(connect(journal / "dayledger.db")) as connection:
        yield connection


@pytest.fixture
def send(conn: sqlite3.Connection, cfg: Config):
    def call(
        method: str, path: str, data: object = None, query: str = "", now: datetime = NOW
    ) -> tuple[int, Any]:
        body = b"" if data is None else json.dumps(data).encode()
        url = f"/api/v1{path}"
        response = api.handle(conn, cfg, method, url, query, body=body, now=now)
        assert not conn.in_transaction
        return response.status, json.loads(response.body)

    return call


def planned(conn: sqlite3.Connection) -> list[str | None]:
    return [row[0] for row in conn.execute("SELECT scheduled FROM todos ORDER BY id")]


def test_meta(send) -> None:
    assert send("GET", "/meta")[1]["max_per_workday"] == 1


def test_preview_writes_nothing(send, conn: sqlite3.Connection) -> None:
    status, plan = send("GET", "/plan")
    assert status == 200
    assert [(m["id"], m["new"], m["new_display"]) for m in plan["moves"]] == [
        (C, "2026-12-29", "29-12-2026"),
        (B, "2026-12-30", "30-12-2026"),
    ]
    assert plan["moves"][1]["text_display"] == "B #x"
    assert plan["conflicts"] == []
    first = plan["days"][0]
    assert (first["date"], first["before"], first["after"], first["limit"]) == (
        "2026-12-28",
        3,
        1,
        1,
    )
    assert planned(conn) == ["2026-12-28"] * 3


def test_apply_needs_the_previewed_version(send, conn: sqlite3.Connection) -> None:
    version = send("GET", "/plan", query=f"keep={B}")[1]["version"]
    assert send("POST", "/plan", {})[0] == 400
    assert send("POST", "/plan", {"version": version})[0] == 409
    assert planned(conn) == ["2026-12-28"] * 3
    status, plan = send("POST", "/plan", {"version": version, "keep": B})
    assert status == 200
    assert [m["id"] for m in plan["moves"]] == [C, A]
    assert planned(conn) == ["2026-12-30", "2026-12-28", "2026-12-29"]


def test_apply_refuses_after_a_change(send, conn: sqlite3.Connection, cfg: Config) -> None:
    version = send("GET", "/plan")[1]["version"]
    edit_todo(conn, cfg, C, status="done", now=NOW)
    assert send("POST", "/plan", {"version": version})[0] == 409
    assert planned(conn) == ["2026-12-28"] * 3


def test_unfinished(send) -> None:
    plan = send("GET", "/plan", query="unfinished=true")[1]
    assert [m["id"] for m in plan["moves"]] == [C, A, B]


def test_patch_and_postpone(send, conn: sqlite3.Connection) -> None:
    status, todo = send("PATCH", f"/todos/{A}", {"scheduled": "2027-01-04"})
    assert (status, todo["scheduled"]) == (200, "2027-01-04")
    assert send("PATCH", f"/todos/{A}", {"scheduled": None})[1]["scheduled"] is None
    assert send("PATCH", f"/todos/{C}", {"scheduled": "2027-01-04"})[0] == 400
    status, todo = send("POST", f"/todos/{B}/postpone")
    assert (status, todo["scheduled"]) == (200, "2026-12-29")
    status, todo = send("POST", f"/todos/{B}/postpone", {"to": "2027-01-05"})
    assert (status, todo["scheduled"]) == (200, "2027-01-05")
    assert send("POST", f"/todos/{B}/postpone", {"to": "2026-01-01"})[0] == 400
    assert send("POST", "/todos/261228-9/postpone")[0] == 404


def test_overview_groups_by_plan_day_and_shows_load(send, conn: sqlite3.Connection) -> None:
    assert send("PATCH", f"/todos/{C}", {"scheduled": "2026-12-31"})[0] == 200
    data = send("GET", "/overview", query="period=week&tag=x")[1]
    monday = data["days"][0]
    assert [todo["id"] for todo in monday["todos"]] == [B]
    # The load ignores the tag filter.
    assert (monday["load"], monday["limit"]) == (2, 1)
    assert (data["days"][3]["load"], data["days"][5]["limit"]) == (1, None)
    assert data["totals"]["planned"] == 1

    later = send("GET", "/overview", query="period=week", now=WEDNESDAY)[1]
    assert later["days"][0]["load"] is None
    assert later["days"][2]["load"] == 2
    assert (later["totals"]["slipped"], later["totals"]["overdue"]) == (2, 0)


def test_slipped_filter(send) -> None:
    items = send("GET", "/todos", query="slipped=true", now=WEDNESDAY)[1]["items"]
    assert [todo["id"] for todo in items] == [C, A, B]
    assert send("GET", "/todos", query="slipped=true")[1]["items"] == []
    late = datetime(2027, 1, 2, 12, tzinfo=UTC)
    # Past its deadline, a todo counts as overdue instead.
    items = send("GET", "/todos", query="slipped=true", now=late)[1]["items"]
    assert [todo["id"] for todo in items] == [A, B]
