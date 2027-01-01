"""Shifting a todo's own dates: postpone and advance --by, todo edit --due +1w."""

from __future__ import annotations

from datetime import datetime
from pathlib import Path

import pytest

from tests.conftest import invoke

# Today is pinned to Monday 2026-12-28 (conftest).
AT = "2026-12-28T09:00:00+01:00"
ID = "261228-1"


@pytest.fixture(autouse=True)
def config(journal: Path) -> None:
    journal.mkdir(mode=0o700, exist_ok=True)
    (journal / "config.toml").write_text('[format]\ntimezone = "Europe/Amsterdam"\n')


def add(journal: Path, fields: str) -> None:
    code, _, err = invoke("add", "--at", AT, f"TODO: a {fields}", journal=journal)
    assert code == 0, err


def todo(journal: Path, command: str, *args: str) -> tuple[int, str]:
    code, _, err = invoke("todo", command, ID, *args, journal=journal)
    return code, err


def shown(journal: Path) -> tuple[str, str]:
    out = invoke("todo", "show", ID, journal=journal)[1]
    found = dict(line.split(":", 1) for line in out.splitlines() if ":" in line)
    return found["due"].strip(), found["plan"].strip()


@pytest.mark.parametrize(
    ("command", "args", "plan"),
    [
        ("postpone", ("--by", "1w"), "2027-01-13"),
        ("advance", ("--by", "2d"), "2027-01-04"),
        ("advance", ("--by", "one-week"), "2026-12-30"),
        ("edit", ("--plan", "+1w"), "2027-01-13"),
        ("edit", ("--plan=-1w",), "2026-12-30"),
        ("edit", ("--plan", "-1w"), "2026-12-30"),
    ],
)
def test_shifts_the_plan_from_its_own_date(
    journal: Path, command: str, args: tuple[str, ...], plan: str
) -> None:
    add(journal, "plan:2027-01-06")
    code, err = todo(journal, command, *args)
    assert code == 0, err
    assert shown(journal) == ("-", plan)


def test_workdays_shift_both_ways(journal: Path) -> None:
    add(journal, "plan:2027-01-04")
    assert todo(journal, "advance", "--by", "1-workdays")[0] == 0
    assert shown(journal)[1] == "2027-01-01"
    assert todo(journal, "postpone", "--by", "2-workdays")[0] == 0
    assert shown(journal)[1] == "2027-01-05"


def test_moving_both_dates_at_once(journal: Path) -> None:
    add(journal, "plan:2027-01-06 due:2027-01-08")
    assert todo(journal, "edit", "--plan", "+1w", "--due", "+1w")[0] == 0
    assert shown(journal) == ("2027-01-15", "2027-01-13")


def test_without_a_plan_the_deadline_is_the_start(journal: Path) -> None:
    add(journal, "due:2027-01-08 plan:none")
    assert todo(journal, "advance", "--by", "3d")[0] == 0
    assert shown(journal) == ("2027-01-08", "2027-01-05")


@pytest.mark.parametrize(
    ("fields", "command", "args", "message"),
    [
        ("plan:2027-01-06 due:2027-01-08", "postpone", ("--by", "1w"), "after due date"),
        ("plan:2026-12-29", "advance", ("--by", "1w"), "in the past"),
        ("plan:2026-12-29", "edit", ("--plan=-1w",), "in the past"),
        ("plan:none", "postpone", ("--by", "1w"), "no planned or due date"),
        ("plan:2027-01-06", "edit", ("--due", "+1w"), "no due date"),
        ("plan:2027-01-06", "postpone", ("--by", "friday"), "Invalid shift"),
        ("plan:2027-01-06", "postpone", ("--by", "+1w"), "Invalid shift"),
        ("plan:2027-01-06", "edit", ("--plan", "+soon"), "Invalid shift"),
    ],
)
def test_refused(
    journal: Path, fields: str, command: str, args: tuple[str, ...], message: str
) -> None:
    add(journal, fields)
    before = shown(journal)
    code, err = todo(journal, command, *args)
    assert code == 1 and message in err, err
    assert shown(journal) == before


def test_a_past_plan_shifted_past_today_is_fine(
    journal: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    add(journal, "plan:2026-12-29")
    later = datetime(2027, 1, 4, 12)
    monkeypatch.setattr("dayledger.cli.now_in", lambda tz: later.replace(tzinfo=tz))
    code, err = todo(journal, "postpone", "--by", "1d")
    assert code == 1 and "in the past" in err and "--to" in err
    assert todo(journal, "postpone", "--by", "1w")[0] == 0
    assert shown(journal)[1] == "2027-01-05"


def test_shift_warnings(journal: Path) -> None:
    add(journal, "plan:2027-01-31")
    code, err = todo(journal, "postpone", "--by", "1m")
    assert code == 0, err
    assert "February has no day 31, used the 28th" in err
    assert "is a Sunday" in err
    code, err = todo(journal, "edit", "--plan", "+6d")
    assert code == 0 and "is a Saturday" in err


def test_history_names_the_command(journal: Path) -> None:
    add(journal, "plan:2027-01-06")
    todo(journal, "advance", "--by", "1d")
    assert "advanced" in invoke("todo", "history", ID, journal=journal)[1]


def test_done_todo_cannot_be_advanced(journal: Path) -> None:
    add(journal, "plan:2027-01-06")
    todo(journal, "edit", "--status", "done")
    code, err = todo(journal, "advance", "--by", "1d")
    assert code == 1 and "not open" in err


@pytest.mark.parametrize(("key", "option"), [("due", "--due"), ("plan", "--plan")])
def test_text_cannot_shift(journal: Path, key: str, option: str) -> None:
    code, _, err = invoke("add", "--at", AT, f"TODO: a {key}:+1w", journal=journal)
    assert code == 1
    assert f"{option} +1w" in err
