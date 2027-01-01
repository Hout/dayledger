"""Relative due: and plan: values count from the day of saving."""

from __future__ import annotations

from datetime import datetime
from pathlib import Path

import pytest

from dayledger.db import connect
from tests.conftest import invoke

# Wednesday.
NOW = "2026-12-30T12:00:00+01:00"


class Clock:
    def __init__(self, monkeypatch: pytest.MonkeyPatch) -> None:
        self.now = datetime.fromisoformat(NOW)
        for module in ("cli", "dayedit"):
            monkeypatch.setattr(f"dayledger.{module}.now_in", lambda tz: self.now.astimezone(tz))

    def set(self, value: str) -> None:
        self.now = datetime.fromisoformat(value)


@pytest.fixture(autouse=True)
def clock(monkeypatch: pytest.MonkeyPatch) -> Clock:
    return Clock(monkeypatch)


@pytest.fixture(autouse=True)
def config(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    for name in ("VISUAL", "EDITOR"):
        monkeypatch.delenv(name, raising=False)
    journal.mkdir(mode=0o700, exist_ok=True)
    (journal / "config.toml").write_text('[format]\ntimezone = "Europe/Amsterdam"\n')


def dates(journal: Path) -> list[tuple[str | None, str | None]]:
    conn = connect(journal / "dayledger.db")
    try:
        return [tuple(r) for r in conn.execute("SELECT due, scheduled FROM todos ORDER BY id")]
    finally:
        conn.close()


def run(journal: Path, *args: str) -> None:
    code, _, err = invoke(*args, journal=journal)
    assert code == 0, err


@pytest.mark.parametrize("at", ["2026-12-01T09:00", "2027-02-01T09:00"])
def test_add_counts_from_today_not_entry_date(journal: Path, at: str) -> None:
    run(journal, "add", "--at", at, "TODO: a due:tomorrow plan:today")
    assert dates(journal) == [("2026-12-31", "2026-12-30")]


def test_backdated_add_takes_default_plan_from_today(journal: Path) -> None:
    run(journal, "add", "--at", "2026-12-01T09:00", "TODO: a due:tomorrow")
    assert dates(journal) == [("2026-12-31", "2026-12-31")]


def test_future_entry_takes_default_plan_from_its_date(journal: Path) -> None:
    run(journal, "add", "--at", "2027-02-01T09:00", "TODO: a")
    assert dates(journal) == [(None, "2027-02-03")]


def test_entry_edit_counts_from_today(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    run(journal, "add", "--at", "2026-12-01T09:00", "note")
    monkeypatch.setattr(
        "dayledger.cli.edit_text_in_editor", lambda initial: initial + "TODO: b due:tomorrow\n"
    )
    run(journal, "entry", "edit", "1", "--editor")
    monkeypatch.setattr(
        "dayledger.cli.edit_text_in_editor",
        lambda initial: initial.replace("due:2026-12-31 plan:2026-12-31", "due:today plan:today"),
    )
    run(journal, "entry", "edit", "1", "--editor")
    assert dates(journal)[0][0] == "2026-12-30"


def test_auto_counts_from_today(journal: Path) -> None:
    run(journal, "add", "--at", "2026-12-01T09:00", "TODO: a plan:none")
    run(journal, "todo", "edit", "261201-1", "--plan", "auto")
    assert dates(journal) == [(None, "2027-01-01")]


@pytest.mark.parametrize(
    "first",
    ["TODO: Book due:tomorrow", "TODO[{id}]: Old due:tomorrow"],
    ids=["new", "edited"],
)
def test_stale_editor_text_saved_after_midnight_keeps_its_date(
    journal: Path, clock: Clock, monkeypatch: pytest.MonkeyPatch, first: str
) -> None:
    """An editor that does not reload sends the same relative token again."""
    from dayledger.config import load_config
    from dayledger.dayedit import DayEditor

    clock.set("2026-12-30T23:50:00+01:00")
    edit = "{id}" in first
    if edit:
        run(journal, "add", "--at", "2026-12-30T09:00", "TODO: Old")
    else:
        run(journal, "add", "--at", "2026-12-30T08:00", "other")
    conn = connect(journal / "dayledger.db")
    try:
        cfg = load_config(journal)
        editor = DayEditor(
            conn,
            cfg,
            datetime(2026, 12, 30).date(),
            report=lambda result: None,
            say=lambda message: None,
            confirm=lambda question: False,
        )
        base = editor.text()
        line = first.format(id="261230-1")
        if edit:
            stale = base.replace("TODO[261230-1]: Old plan:2027-01-01", line)
        else:
            stale = base + f"\n## 23:50\n{line}\n"
        base = editor.apply(stale, base)
        clock.set("2026-12-31T00:01:00+01:00")
        editor.apply(stale + "more\n", base)
    finally:
        conn.close()
    assert dates(journal)[0][0] == "2026-12-31"
