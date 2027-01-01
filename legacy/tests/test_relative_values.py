"""Colloquial due: and plan: values, and the warnings they can raise."""

from __future__ import annotations

import json
from contextlib import closing
from datetime import date, datetime, tzinfo
from pathlib import Path

import pytest

from dayledger import api
from dayledger.config import Config, load_config
from dayledger.db import connect
from dayledger.errors import InputError
from dayledger.todos import parse_line_date, resolve_day
from tests.conftest import invoke

# Wednesday.
TODAY = date(2026, 12, 30)
CFG = Config(data_dir=Path("."))


@pytest.mark.parametrize(
    ("value", "expected"),
    [
        ("day-after-tomorrow", date(2027, 1, 1)),
        ("3d", date(2027, 1, 2)),
        ("three-days", date(2027, 1, 2)),
        ("1-day", date(2026, 12, 31)),
        ("2w", date(2027, 1, 13)),
        ("Two-Weeks", date(2027, 1, 13)),
        ("in-2-weeks", date(2027, 1, 13)),
        ("in-one-week", date(2027, 1, 6)),
        ("2m", date(2027, 2, 28)),
        ("two-months", date(2027, 2, 28)),
        ("1y", date(2027, 12, 30)),
        ("a-year", date(2027, 12, 30)),
        ("an-week", date(2027, 1, 6)),
        ("3-workdays", date(2027, 1, 4)),
        ("friday", date(2027, 1, 1)),
        ("Wednesday", date(2027, 1, 6)),
    ],
)
def test_values(value: str, expected: date) -> None:
    assert parse_line_date("due", value, TODAY, CFG) == expected


@pytest.mark.parametrize(
    "value",
    ["+2w", "-2w", "0d", "2", "w", "two", "twomonths", "2-fortnights", "next-week", "99999999d"],
)
def test_rejected_values(value: str) -> None:
    with pytest.raises(InputError, match="due:"):
        parse_line_date("due", value, TODAY, CFG)


@pytest.mark.parametrize("value", ["9999y", "9999m", "9999w", "9999-workdays"])
def test_past_the_calendar(value: str) -> None:
    with pytest.raises(InputError):
        parse_line_date("due", value, date(9990, 1, 1), CFG)


def test_leap_day_plus_a_year_is_clamped() -> None:
    day, notes = resolve_day("due", "1y", date(2028, 2, 29), CFG)
    assert day == date(2029, 2, 28)
    assert "February has no day 29, used the 28th" in notes[0]


def test_both_warnings() -> None:
    day, notes = resolve_day("due", "two-months", TODAY, CFG)
    assert day == date(2027, 2, 28)
    assert notes == [
        "due 2027-02-28: February has no day 30, used the 28th",
        "due 2027-02-28 is a Sunday, not a workday; nearest: 2027-02-26, 2027-03-01",
    ]


def test_holiday_warning() -> None:
    cfg = Config(data_dir=Path("."), holidays=frozenset({date(2026, 12, 31)}))
    _, notes = resolve_day("plan", "tomorrow", TODAY, cfg)
    assert notes == ["plan 2026-12-31 is a holiday, not a workday; nearest: 2026-12-30, 2027-01-01"]


@pytest.mark.parametrize("value", ["sat", "saturday", "2027-01-02", "today", "3-workdays", "none"])
def test_chosen_days_do_not_warn(value: str) -> None:
    assert resolve_day("due", value, date(2027, 1, 2), CFG)[1] == []


def test_sunday_to_thursday_week() -> None:
    cfg = Config(data_dir=Path("."), working_days=frozenset({6, 0, 1, 2, 3}))
    assert resolve_day("due", "3d", TODAY, cfg)[1] == [
        "due 2027-01-02 is a Saturday, not a workday; nearest: 2026-12-31, 2027-01-03"
    ]


# The tests below run with today pinned to Monday 2026-12-28 (conftest).
AT = "2026-12-28T09:00:00+01:00"


@pytest.fixture(autouse=True)
def config(journal: Path) -> None:
    journal.mkdir(mode=0o700, exist_ok=True)
    (journal / "config.toml").write_text('[format]\ntimezone = "Europe/Amsterdam"\n')


def run(journal: Path, *args: str) -> tuple[str, str]:
    code, out, err = invoke(*args, journal=journal)
    assert code == 0, err
    return out, err


def test_add_warns(journal: Path) -> None:
    out, err = run(journal, "add", "--at", AT, "TODO: a due:5d plan:none")
    assert "warning: 261228-1 due 2027-01-02 is a Saturday" in err
    assert "due 2027-01-02" in out


@pytest.mark.parametrize(
    ("line", "hint"),
    [
        ("TODO: a due: two months", "due:two-months"),
        ("TODO: a due:two months prio:high", "due:two-months"),
        ("TODO: a scheduled: day after tomorrow #x", "plan:day-after-tomorrow"),
        ("TODO: a plan: fri", "plan:fri"),
    ],
)
def test_spaced_value_warns_that_no_date_is_set(journal: Path, line: str, hint: str) -> None:
    _, err = run(journal, "add", "--at", AT, line)
    assert "warning: 261228-1 got no date from" in err and f"write {hint}" in err


@pytest.mark.parametrize("line", ["TODO: Explain due: and plan:", "TODO: Move due:fri to the doc"])
def test_prose_does_not_warn(journal: Path, line: str) -> None:
    assert "warning:" not in run(journal, "add", "--at", AT, line)[1]


def test_day_and_entry_edit_warn(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    run(journal, "add", "--at", AT, "TODO: a")
    monkeypatch.setattr(
        "dayledger.cli.edit_text_in_editor", lambda initial: initial + "TODO: b due:5d\n"
    )
    assert "261228-2 due 2027-01-02" in run(journal, "entry", "edit", "1", "--editor")[1]
    monkeypatch.setattr(
        "dayledger.cli.edit_text_in_editor",
        lambda initial: initial.replace("due:2027-01-02", "due:6d"),
    )
    assert "261228-2 due 2027-01-03" in run(journal, "entry", "edit", "1", "--editor")[1]
    monkeypatch.delenv("VISUAL", raising=False)
    monkeypatch.setattr(
        "dayledger.cli.edit_text_in_editor", lambda initial, cmd: initial + "TODO: c due:5d\n"
    )
    monkeypatch.setattr("dayledger.dayedit.now_in", lambda tz: date_time(tz))
    _, err = run(journal, "day", "2026-12-28", "--editor-cmd", "true")
    assert "261228-3 due 2027-01-02" in err


def date_time(tz: tzinfo) -> datetime:
    return datetime(2026, 12, 28, 12, tzinfo=tz)


@pytest.mark.parametrize(
    ("command", "expected"),
    [
        (("edit", "261228-1", "--due", "two months"), "due:      2027-02-28"),
        (("edit", "261228-1", "--plan", "2w"), "plan:     2027-01-11"),
        (("postpone", "261228-1", "--to", "day after tomorrow"), "plan:     2026-12-30"),
    ],
)
def test_commands_take_values_with_spaces(
    journal: Path, command: tuple[str, ...], expected: str
) -> None:
    run(journal, "add", "--at", AT, "TODO: a plan:none")
    run(journal, "todo", *command)
    assert expected in run(journal, "todo", "show", "261228-1")[0]


def test_command_warns(journal: Path) -> None:
    run(journal, "add", "--at", AT, "TODO: a")
    _, err = run(journal, "todo", "edit", "261228-1", "--due", "two months")
    assert "warning: 261228-1 due 2027-02-28 is a Sunday" in err
    _, err = run(journal, "todo", "postpone", "261228-1", "--to", "5d")
    assert "warning: 261228-1 plan 2027-01-02 is a Saturday" in err


def test_api_returns_warnings(journal: Path) -> None:
    run(journal, "add", "--at", AT, "start")
    cfg = load_config(journal)
    with closing(connect(journal / "dayledger.db")) as conn:

        def send(method: str, path: str, data: dict[str, str]) -> dict:
            body = json.dumps(data).encode()
            response = api.handle(conn, cfg, method, path, "", body=body)
            assert response.status in (200, 201), response.body
            return json.loads(response.body)

        entry = send("POST", "/api/v1/entries", {"text": "TODO: a due:400-days", "at": AT})
        assert "warnings" in entry
        changed = send(
            "PATCH",
            f"/api/v1/entries/{entry['id']}",
            {
                "text": entry["editable_body"] + "\nTODO: b due: two days",
                "base_body": entry["editable_body"],
            },
        )
        assert any("write due:two-days" in line for line in changed["warnings"])
