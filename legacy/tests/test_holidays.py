"""Configured holidays count as days off."""

from __future__ import annotations

import json
import sqlite3
from contextlib import closing
from datetime import UTC, date, datetime
from pathlib import Path

import pytest

from dayledger import api
from dayledger.config import Config, load_config
from dayledger.db import connect, overloaded_days
from dayledger.errors import ConfigError
from dayledger.todos import Item, default_due, default_plan, make_plan, parse_line_date
from tests.conftest import invoke

THU = date(2026, 12, 31)


def configure(journal: Path, todos: str) -> Config:
    journal.mkdir(mode=0o700, exist_ok=True)
    (journal / "config.toml").write_text(
        f'[format]\ntimezone = "Europe/Amsterdam"\n[todos]\n{todos}\n'
    )
    return load_config(journal)


@pytest.mark.parametrize(
    ("holidays", "expected"),
    [
        ("[]", date(2027, 1, 4)),
        ('["01-01"]', date(2027, 1, 5)),
        ("[2027-01-01]", date(2027, 1, 5)),
        ('["2027-01-01"]', date(2027, 1, 5)),
        ('["01-01", 2027-01-04]', date(2027, 1, 6)),
        ('["01-02"]', date(2027, 1, 4)),  # a Saturday
        ("[2028-01-01]", date(2027, 1, 4)),  # another year
    ],
)
def test_default_due_and_plan_skip_holidays(journal: Path, holidays: str, expected: date) -> None:
    cfg = configure(journal, f"default_due_working_days = 2\nholidays = {holidays}")
    assert default_due(THU, cfg) == expected
    assert default_plan(THU, cfg, None) == expected


def test_leap_day_holiday(journal: Path) -> None:
    cfg = configure(journal, 'holidays = ["02-29"]')
    assert not cfg.is_working_day(date(2028, 2, 29))
    assert cfg.is_working_day(date(2028, 2, 28))


@pytest.mark.parametrize(
    "value",
    [
        '"01-01"',
        "[1]",
        '["13-01"]',
        '["02-30"]',
        '["2027-02-29"]',
        '["20270101"]',
        '["1-1"]',
        "[2027-01-01T00:00:00]",
    ],
)
def test_config_rejects(journal: Path, value: str) -> None:
    with pytest.raises(ConfigError, match="todos.holidays"):
        configure(journal, f"holidays = {value}")


def test_explicit_words_stay_literal(journal: Path) -> None:
    cfg = configure(journal, 'holidays = ["01-01"]')
    for word in ("tomorrow", "fri", "2027-01-01"):
        assert parse_line_date("due", word, THU, cfg) == date(2027, 1, 1)


def test_planner_skips_holidays_and_does_not_limit_them(journal: Path) -> None:
    cfg = configure(journal, 'max_per_workday = 1\nholidays = ["01-01"]')
    items = [Item(name, THU, None, "normal") for name in "ab"]
    assert [(m.id, m.new) for m in make_plan(items, THU, cfg).moves] == [("b", date(2027, 1, 4))]
    holiday = [Item(name, date(2027, 1, 1), None, "normal") for name in "ab"]
    assert make_plan(holiday, THU, cfg).moves == ()


def test_holiday_is_never_overloaded(journal: Path) -> None:
    cfg = configure(journal, 'max_per_workday = 1\nholidays = ["2099-01-07"]')
    text = "TODO: A plan:2099-01-07\nTODO: B plan:2099-01-07"
    code, _, err = invoke("add", "--at", "2099-01-05T09:00:00+01:00", text, journal=journal)
    assert code == 0, err
    assert "open todos" not in err
    with closing(connect(journal / "dayledger.db")) as conn:
        assert overloaded_days(conn, cfg, date(2099, 1, 5)) == []
        response = overview(conn, cfg)
    days = {day["date"]: day["limit"] for day in response["days"]}
    assert (days["2099-01-06"], days["2099-01-07"]) == (1, None)


def overview(conn: sqlite3.Connection, cfg: Config) -> dict:
    now = datetime(2099, 1, 5, 12, tzinfo=UTC)
    query = "period=week&date=2099-01-05"
    response = api.handle(conn, cfg, "GET", "/api/v1/overview", query, body=b"", now=now)
    return json.loads(response.body)


def test_meta_lists_holidays(journal: Path) -> None:
    cfg = configure(journal, 'holidays = [2027-03-29, "12-25"]')
    assert invoke("add", "Start", journal=journal)[0] == 0
    with closing(connect(journal / "dayledger.db")) as conn:
        now = datetime(2027, 1, 1, tzinfo=UTC)
        response = api.handle(conn, cfg, "GET", "/api/v1/meta", "", body=b"", now=now)
    assert json.loads(response.body)["holidays"] == ["12-25", "2027-03-29"]
