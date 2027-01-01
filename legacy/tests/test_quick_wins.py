"""Indented-line warnings, truncation notes, weekday words and the live-session todo list."""

from __future__ import annotations

from datetime import datetime
from pathlib import Path

import pytest

from tests.conftest import invoke

# Wednesday.
NOW = datetime(2026, 12, 30, 12)


@pytest.fixture(autouse=True)
def pinned_clock(monkeypatch: pytest.MonkeyPatch) -> None:
    for module in ("cli", "dayedit"):
        monkeypatch.setattr(f"dayledger.{module}.now_in", lambda tz: NOW.replace(tzinfo=tz))


def _add(journal: Path, text: str, at: str = "2026-12-21T09:00") -> str:
    code, _, err = invoke("add", "--at", at, "--text", text, journal=journal)
    assert code == 0, err
    return err


def test_add_warns_about_indented_lines(journal: Path) -> None:
    err = _add(journal, "note\n  TODO: child\n\tDONE[261221-1]\n- TODO: bullet\n  * TODO: ok")
    assert "warning: indented line" in err
    assert "TODO: child" in err and "DONE[261221-1]" in err
    assert "bullet" not in err and "ok" not in err


def test_add_without_indented_lines_is_quiet(journal: Path) -> None:
    assert "warning:" not in _add(journal, "TODO: a\n    code: TODO later\nmore")


def test_day_warns_only_about_new_indented_lines(
    journal: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    _add(journal, "x\n  TODO: old")
    monkeypatch.setattr(
        "dayledger.cli.edit_text_in_editor", lambda initial, cmd: initial + "  TODO: new\n"
    )
    code, _, err = invoke("day", "2026-12-21", "--editor-cmd", "true", journal=journal)
    assert code == 0, err
    assert "TODO: new" in err and "TODO: old" not in err


def test_entry_edit_warns_about_new_indented_lines(journal: Path) -> None:
    _add(journal, "x\n  TODO: old")
    code, _, err = invoke(
        "entry", "edit", "1", "--text", "x\n  TODO: old\n  CANCEL[261221-1]", journal=journal
    )
    assert code == 0, err
    assert "CANCEL[261221-1]" in err and "TODO: old" not in err


@pytest.mark.parametrize(
    "command", [("list",), ("search", "entry"), ("entry", "deleted")], ids=lambda c: c[-1]
)
def test_truncated_listing_says_so(journal: Path, command: tuple[str, ...]) -> None:
    for number in range(1, 4):
        _add(journal, f"entry {number}")
        if command == ("entry", "deleted"):
            assert invoke("entry", "delete", str(number), journal=journal)[0] == 0
    code, out, err = invoke(*command, "--limit", "2", "--oneline", journal=journal)
    assert code == 0, err
    assert len(out.splitlines()) == 2
    assert "newest 2" in err and "--limit 0" in err
    for limit in ("3", "0"):
        code, out, err = invoke(*command, "--limit", limit, "--oneline", journal=journal)
        assert code == 0 and len(out.splitlines()) == 3 and not err


@pytest.mark.parametrize(
    ("option", "word", "expected"),
    [
        ("--due", "mon", "2027-01-04"),
        ("--due", "tomorrow", "2026-12-31"),
        ("--plan", "Fri", "2027-01-01"),
        ("--plan", "today", "2026-12-30"),
    ],
)
def test_todo_edit_takes_day_words(journal: Path, option: str, word: str, expected: str) -> None:
    _add(journal, "TODO: a plan:none")
    code, _, err = invoke("todo", "edit", "261221-1", option, word, journal=journal)
    assert code == 0, err
    out = invoke("todo", "show", "261221-1", journal=journal)[1]
    name = "due" if option == "--due" else "plan"
    assert f"{name}:      {expected}"[: len(name) + 1] in out and expected in out


def test_postpone_takes_day_words(journal: Path) -> None:
    _add(journal, "TODO: a")
    code, out, err = invoke("todo", "postpone", "261221-1", "--to", "mon", journal=journal)
    assert code == 0, err
    assert "planned 2027-01-04" in out


def test_day_options_still_reject_other_words(journal: Path) -> None:
    _add(journal, "TODO: a")
    code, _, err = invoke("todo", "postpone", "261221-1", "--to", "none", journal=journal)
    assert code == 1 and "Invalid date" in err


def _live(journal: Path, *args: str) -> tuple[int, str, str]:
    return invoke("day", *args, "--live", "--editor-cmd", "true", journal=journal)


def test_live_session_lists_overdue_and_todays_todos(journal: Path) -> None:
    _add(
        journal,
        "TODO: late due:2026-12-23\nTODO: slipped plan:2026-12-28\n"
        "TODO: now plan:2026-12-30\nTODO: later plan:2027-01-04\nTODO: finished plan:2026-12-30",
    )
    _add(journal, "DONE[261221-5]")
    code, out, err = _live(journal)
    assert code == 0, err
    overdue, _, today = out.partition("today:")
    assert "overdue:" in overdue and "late" in overdue
    assert "slipped" in today and "now" in today
    assert "later" not in out and "finished" not in out


def test_live_session_without_due_todos_lists_nothing(journal: Path) -> None:
    _add(journal, "TODO: later plan:2027-01-04")
    code, out, _ = _live(journal)
    assert code == 0 and "today:" not in out and "overdue:" not in out


def test_live_session_of_another_day_lists_nothing(journal: Path) -> None:
    _add(journal, "TODO: late due:2026-12-23")
    code, out, _ = _live(journal, "2026-12-21")
    assert code == 0 and "overdue:" not in out
