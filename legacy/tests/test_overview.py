"""Period bounds and the overview route."""

from __future__ import annotations

import json
import sqlite3
from collections.abc import Generator
from contextlib import closing
from datetime import UTC, date, datetime
from pathlib import Path
from typing import Any

import pytest

from dayledger import api
from dayledger.config import Config, adjacent_periods, load_config, period_bounds
from dayledger.db import connect, delete_entry, edit_todo
from tests.conftest import invoke

pytestmark = pytest.mark.usefixtures("due_defaults")

NOW = datetime(2026, 12, 30, 12, 0, tzinfo=UTC)


@pytest.mark.parametrize(
    ("period", "day", "bounds"),
    [
        ("day", date(2026, 12, 30), (date(2026, 12, 30), date(2026, 12, 30))),
        ("week", date(2027, 1, 3), (date(2026, 12, 28), date(2027, 1, 3))),
        ("month", date(2028, 2, 10), (date(2028, 2, 1), date(2028, 2, 29))),
        ("week", date(1, 1, 1), (date(1, 1, 1), date(1, 1, 7))),
        ("week", date.max, (date(9999, 12, 27), date.max)),
        ("month", date.max, (date(9999, 12, 1), date.max)),
    ],
)
def test_period_bounds(period: str, day: date, bounds: tuple[date, date]) -> None:
    assert period_bounds(period, day) == bounds


@pytest.mark.parametrize(
    ("period", "day", "adjacent"),
    [
        ("day", date(2026, 12, 31), (date(2026, 12, 30), date(2027, 1, 1))),
        ("week", date(2026, 12, 30), (date(2026, 12, 21), date(2027, 1, 4))),
        ("month", date(2027, 1, 31), (date(2026, 12, 1), date(2027, 2, 1))),
        ("month", date(1, 1, 5), (None, date(1, 2, 1))),
        ("week", date.max, (date(9999, 12, 20), None)),
    ],
)
def test_adjacent_periods(period: str, day: date, adjacent: tuple) -> None:
    assert adjacent_periods(period, day) == adjacent


def add(journal: Path, at: str, text: str) -> None:
    code, _, err = invoke("add", "--at", at, text, journal=journal)
    assert code == 0, err


@pytest.fixture
def cfg(journal: Path) -> Config:
    add(journal, "2026-12-28T09:15:00+01:00", "One #car\nTODO: Call #car")
    add(journal, "2026-12-28T23:30:00+01:00", "Late")
    add(journal, "2026-12-30T08:00:00+01:00", "Three\nTODO: Pay\nTODO: Send")
    add(journal, "2027-01-04T08:00:00+01:00", "Next week")
    return load_config(journal).with_zone("Europe/Amsterdam")


@pytest.fixture
def conn(journal: Path, cfg: Config) -> Generator[sqlite3.Connection]:
    with closing(connect(journal / "dayledger.db")) as connection:
        yield connection


def fetch(conn: sqlite3.Connection, cfg: Config, query: str) -> tuple[int, Any]:
    response = api.handle(conn, cfg, "GET", "/api/v1/overview", query, now=NOW)
    assert not conn.in_transaction
    return response.status, json.loads(response.body)


def totals(entries: int, todos: int) -> dict[str, int]:
    """Totals where every planned todo is open and none is late."""
    counts = {"entries": entries, "planned": todos, "planned_open": todos}
    return {**counts, "completed": 0, "overdue": 0, "slipped": 0}


def test_week(conn: sqlite3.Connection, cfg: Config) -> None:
    status, data = fetch(conn, cfg, "period=week")
    assert status == 200
    assert (data["start"], data["end"]) == ("2026-12-28", "2027-01-03")
    assert data["label"] == "Week 53 · 2026-12-28 – 2027-01-03"
    assert (data["prev"], data["next"]) == ("2026-12-21", "2027-01-04")
    assert data["current"] is True
    assert [day["entries"] for day in data["days"]] == [2, 0, 1, 0, 0, 0, 0]
    monday, wednesday = data["days"][0], data["days"][2]
    assert (monday["weekday"], monday["number"], monday["week"]) == (0, 28, 53)
    assert monday["short_display"] == "Mon 28"
    assert monday["label"] == "Monday 2026-12-28"
    # Due two working days after the entry.
    assert [todo["text"] for todo in wednesday["todos"]] == ["Call #car"]
    assert [todo["text"] for todo in data["days"][4]["todos"]] == ["Pay", "Send"]
    assert data["totals"] == totals(3, 3)


def test_labels(conn: sqlite3.Connection, cfg: Config) -> None:
    assert fetch(conn, cfg, "period=month")[1]["label"] == "December 2026"
    day = fetch(conn, cfg, "period=day&date=2026-12-29")[1]
    assert day["label"] == "Tuesday 2026-12-29"
    assert day["current"] is False


@pytest.mark.parametrize("tag", ["", "&tag=car"])
def test_day_lists_the_same_todos_as_its_week(
    conn: sqlite3.Connection, cfg: Config, tag: str
) -> None:
    edit_todo(conn, cfg, "261230-1", status="done", now=NOW)
    edit_todo(conn, cfg, "261230-2", status="cancelled", now=NOW)
    for day in fetch(conn, cfg, f"period=week{tag}")[1]["days"]:
        alone = fetch(conn, cfg, f"period=day&date={day['date']}{tag}")[1]
        assert alone["days"][0]["todos"] == day["todos"]


def test_tag_filters_entries_and_todos(conn: sqlite3.Connection, cfg: Config) -> None:
    data = fetch(conn, cfg, "period=week&tag=CAR")[1]
    assert data["totals"] == totals(1, 1)


def test_deleted_entries_are_left_out(conn: sqlite3.Connection, cfg: Config) -> None:
    delete_entry(conn, 3)
    data = fetch(conn, cfg, "period=week")[1]
    assert data["totals"] == totals(2, 1)


def test_completed_counts_todos_still_done(conn: sqlite3.Connection, cfg: Config) -> None:
    def mark(todo_id: str, status: str, day: int) -> None:
        edit_todo(conn, cfg, todo_id, status=status, now=datetime(2026, 12, day, 12, tzinfo=UTC))

    def completed(query: str) -> int:
        return fetch(conn, cfg, query)[1]["totals"]["completed"]

    mark("261228-1", "done", 29)
    mark("261230-1", "done", 29)
    mark("261230-1", "open", 29)
    mark("261230-2", "cancelled", 29)
    assert completed("period=day&date=2026-12-29") == 1
    # Done again later: counted once, on the later day.
    mark("261228-1", "open", 30)
    mark("261228-1", "done", 31)
    assert completed("period=day&date=2026-12-29") == 0
    assert completed("period=week") == 1
    assert fetch(conn, cfg, "period=week")[1]["totals"]["planned_open"] == 1


def test_overdue_counts_open_todos_due_before_today(conn: sqlite3.Connection, cfg: Config) -> None:
    def get(route: str, query: str, now: datetime) -> Any:
        return json.loads(api.handle(conn, cfg, "GET", f"/api/v1/{route}", query, now=now).body)

    def overdue(now: datetime, query: str = "period=week", tag: str = "") -> int:
        count = get("overview", query + tag, now)["totals"]["overdue"]
        # The count is that of the list it links to.
        assert count == len(get("todos", "overdue=true&limit=0" + tag, now)["items"])
        return count

    # 261228-1 is due 2026-12-30, the two of 261230 on 2027-01-01.
    assert overdue(NOW) == 0
    later = datetime(2027, 1, 2, 12, tzinfo=UTC)
    assert overdue(later) == 3
    # The same whatever period is shown.
    assert overdue(later, "period=day&date=2026-01-01") == 3
    assert overdue(later, tag="&tag=CAR") == 1
    edit_todo(conn, cfg, "261230-1", status="done", now=NOW)
    edit_todo(conn, cfg, "261230-2", status="cancelled", now=NOW)
    assert overdue(later) == 1
    delete_entry(conn, 1)
    assert overdue(later) == 0


def test_days_follow_the_configured_zone(conn: sqlite3.Connection, cfg: Config) -> None:
    data = fetch(conn, cfg.with_zone("Asia/Tokyo"), "period=week")[1]
    assert [day["entries"] for day in data["days"]] == [1, 1, 1, 0, 0, 0, 0]


def test_dst_day(journal: Path, conn: sqlite3.Connection, cfg: Config) -> None:
    add(journal, "2026-03-29T00:00:00+01:00", "start of the short day")
    add(journal, "2026-03-29T23:59:00+02:00", "end of it")
    add(journal, "2026-03-30T00:00:00+02:00", "next")
    data = fetch(conn, cfg, "period=day&date=2026-03-29")[1]
    assert data["totals"]["entries"] == 2


@pytest.mark.parametrize("day", ["0001-01-01", "9999-12-31"])
def test_calendar_limits(conn: sqlite3.Connection, cfg: Config, day: str) -> None:
    for period in ("day", "week", "month"):
        status, data = fetch(conn, cfg, f"period={period}&date={day}")
        assert status == 200
        assert None in (data["prev"], data["next"])


@pytest.mark.parametrize(
    "query",
    ["", "period=year", "period=week&date=nope", "period=week&nope=x"],
)
def test_invalid_parameters(conn: sqlite3.Connection, cfg: Config, query: str) -> None:
    assert fetch(conn, cfg, query)[0] == 400
