"""Dates typed in a configured format without a year take the year nearest the reference day."""

from __future__ import annotations

import json
import sqlite3
from collections.abc import Generator
from datetime import date, datetime
from pathlib import Path

import pytest

from dayledger.config import Config, has_year, load_config
from dayledger.db import connect, day_text, init_db, save_day
from dayledger.errors import ConfigError, InputError
from tests.conftest import invoke

NEW_YEARS_EVE = date(2026, 12, 31)


def _cfg(tmp_path: Path, fmt: str = "%d-%m", datetime_fmt: str = "%d-%m %H:%M") -> Config:
    (tmp_path / "config.toml").write_text(
        f'[format]\ndate = "{fmt}"\ndatetime = "{datetime_fmt}"\ntimezone = "Europe/Amsterdam"\n'
    )
    return load_config(tmp_path)


@pytest.mark.parametrize(
    ("fmt", "expected"),
    [
        ("%Y-%m-%d", True),
        ("%d-%m-%y", True),
        ("%F", True),
        ("%G-W%V", True),
        ("%x", True),
        ("%d-%m", False),
        ("%a %d %b", False),
        ("%d-%m %%Y", False),
    ],
)
def test_has_year(fmt: str, expected: bool) -> None:
    assert has_year(fmt) is expected


@pytest.mark.parametrize(
    ("text", "today", "expected"),
    [
        ("15-03", NEW_YEARS_EVE, date(2027, 3, 15)),
        ("15-11", NEW_YEARS_EVE, date(2026, 11, 15)),
        ("05-01", NEW_YEARS_EVE, date(2027, 1, 5)),
        ("31-12", NEW_YEARS_EVE, date(2026, 12, 31)),
        # 183 days back against 182 ahead, and 184 back (outside the window) against 181.
        ("01-07", NEW_YEARS_EVE, date(2027, 7, 1)),
        ("30-06", NEW_YEARS_EVE, date(2027, 6, 30)),
        ("20-12", date(2027, 1, 2), date(2026, 12, 20)),
        # 183 days either way: the later one wins.
        ("01-03", date(2027, 8, 31), date(2028, 3, 1)),
        ("29-02", date(2027, 12, 31), date(2028, 2, 29)),
        ("29-02", date(2028, 8, 30), date(2028, 2, 29)),
    ],
)
def test_nearest_year(tmp_path: Path, text: str, today: date, expected: date) -> None:
    assert _cfg(tmp_path).parse_date(text, today) == expected


@pytest.mark.parametrize("today", [NEW_YEARS_EVE, date(2028, 8, 31), date(2100, 2, 1)])
def test_leap_day_far_away_is_refused(tmp_path: Path, today: date) -> None:
    with pytest.raises(InputError, match="no 29 February within half a year; write YYYY-MM-DD"):
        _cfg(tmp_path).parse_date("29-02", today)


def test_invalid_text_names_the_format(tmp_path: Path) -> None:
    with pytest.raises(InputError, match="expected format %d-%m"):
        _cfg(tmp_path).parse_date("31-02", NEW_YEARS_EVE)


def test_reference_day_defaults_to_today(tmp_path: Path) -> None:
    cfg = _cfg(tmp_path)
    assert cfg.parse_date("01-01") == cfg.parse_date("01-01", cfg.today())


def test_format_with_a_year_ignores_the_reference_day(tmp_path: Path) -> None:
    cfg = _cfg(tmp_path, "%d-%m-%Y", "%d-%m-%Y %H:%M")
    assert cfg.parse_date("15-03-2020", NEW_YEARS_EVE) == date(2020, 3, 15)


def test_month_names_without_a_year(tmp_path: Path) -> None:
    assert _cfg(tmp_path, "%d %b").parse_date("5 Jan", NEW_YEARS_EVE) == date(2027, 1, 5)


def test_datetime_without_a_year(tmp_path: Path) -> None:
    cfg = _cfg(tmp_path)
    assert cfg.parse_datetime("05-01 09:30", NEW_YEARS_EVE) == datetime(
        2027, 1, 5, 9, 30, tzinfo=cfg.tz
    )


@pytest.mark.parametrize("fmt", ["%d-%j", "%a %U", "%W-%d-%m", "%d-%m %V"])
def test_year_dependent_directive_needs_a_year(tmp_path: Path, fmt: str) -> None:
    with pytest.raises(ConfigError, match="without a year"):
        _cfg(tmp_path, fmt)


@pytest.mark.parametrize("fmt", ["%Y %j", "%d-%m %%j"])
def test_year_dependent_directive_with_a_year_or_escaped(tmp_path: Path, fmt: str) -> None:
    assert _cfg(tmp_path, fmt).date_format == fmt


@pytest.mark.parametrize(
    ("text", "expected"),
    [
        ("2027-08-01", date(2027, 8, 1)),
        ("2028-02-29", date(2028, 2, 29)),
        ("20270801", date(2027, 8, 1)),
    ],
)
def test_iso_date_is_accepted_beside_the_configured_format(
    tmp_path: Path, text: str, expected: date
) -> None:
    assert _cfg(tmp_path).parse_date(text, NEW_YEARS_EVE) == expected


@pytest.mark.parametrize("text", ["2026-02-30", "garbage"])
def test_error_names_both_forms(tmp_path: Path, text: str) -> None:
    with pytest.raises(InputError, match="expected format %d-%m or YYYY-MM-DD"):
        _cfg(tmp_path).parse_date(text, NEW_YEARS_EVE)


def test_configured_format_wins_over_iso(tmp_path: Path) -> None:
    cfg = _cfg(tmp_path, "%Y-%d-%m")
    assert cfg.parse_date("2026-12-01", NEW_YEARS_EVE) == date(2026, 1, 12)


@pytest.fixture
def journal_cfg(journal: Path) -> Path:
    journal.mkdir()
    (journal / "config.toml").write_text(
        '[format]\ndate = "%d-%m"\ndatetime = "%d-%m %H:%M"\ntimezone = "Europe/Amsterdam"\n'
    )
    return journal


def _todos(journal: Path, *args: str) -> list[dict[str, object]]:
    code, out, err = invoke("todos", "--json", *args, journal=journal)
    assert code == 0, err
    return json.loads(out)


def test_cli_reads_dates_near_today(journal_cfg: Path) -> None:
    # The pinned today is 2026-12-28.
    code, _, err = invoke(
        "add", "--at", "27-12 09:00", "TODO: Book due:05-01 plan:04-01", journal=journal_cfg
    )
    assert code == 0, err
    [row] = _todos(journal_cfg)
    assert (row["id"], row["due"], row["scheduled"]) == ("261227-1", "2027-01-05", "2027-01-04")
    assert _todos(journal_cfg, "--due-before", "06-01") == [row]
    assert _todos(journal_cfg, "--due-before", "05-01") == []
    code, _, err = invoke("todo", "postpone", "261227-1", "--to", "05-01", journal=journal_cfg)
    assert code == 0, err
    assert _todos(journal_cfg)[0]["scheduled"] == "2027-01-05"


def test_far_leap_day_token_says_why(journal_cfg: Path) -> None:
    code, _, err = invoke("add", "TODO: Book due:29-02", journal=journal_cfg)
    assert code == 1
    assert "Invalid due:29-02: no 29 February within half a year; write YYYY-MM-DD" in err


@pytest.mark.parametrize(
    "args",
    [
        ("list", "--date", "2026-12-27"),
        ("day", "2026-12-27", "--editor-cmd", "true"),
        ("list", "--from", "2026-01-01", "--to", "05-01"),
        ("search", "Book", "--from", "2026-12-01"),
        ("todos", "--due-before", "2027-08-01"),
        ("todos", "--completed", "--from", "2026-12-01"),
    ],
)
def test_cli_date_options_take_iso(journal_cfg: Path, args: tuple[str, ...]) -> None:
    code, _, err = invoke("add", "--at", "27-12 09:00", "TODO: Book due:05-01", journal=journal_cfg)
    assert code == 0, err
    code, _, err = invoke(*args, journal=journal_cfg)
    assert code == 0, err


@pytest.fixture
def conn(tmp_path: Path) -> Generator[sqlite3.Connection]:
    connection = connect(tmp_path / "dayledger.db")
    init_db(connection)
    yield connection
    connection.close()


def test_editor_text_shows_iso_dates_so_a_resave_keeps_the_year(
    tmp_path: Path, conn: sqlite3.Connection
) -> None:
    cfg = _cfg(tmp_path)
    day = date(2026, 1, 5)
    now = datetime(2026, 1, 5, 9, tzinfo=cfg.tz)
    base = day_text(conn, cfg, day)
    save_day(conn, cfg, day, "## 09:00\nTODO: Book due:05-01\n", base=base, now=now)
    text = day_text(conn, cfg, day)
    assert "due:2026-01-05" in text
    # Saved again near the end of the year, the overdue date stays in 2026.
    later = datetime(2026, 12, 31, 9, tzinfo=cfg.tz)
    save_day(conn, cfg, day, text.replace("Book", "Book now"), base=text, now=later)
    row = conn.execute("SELECT text, due FROM todos").fetchone()
    assert tuple(row) == ("Book now", "2026-01-05")
