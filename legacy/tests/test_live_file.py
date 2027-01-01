"""`day --live`: the file follows outside changes, and stale saves do not undo them."""

from __future__ import annotations

import json
import sqlite3
from collections.abc import Generator
from datetime import date, datetime
from pathlib import Path

import pytest

from dayledger.config import load_config
from dayledger.dayedit import DayEditor, LiveFile
from dayledger.db import connect, init_db
from tests.conftest import invoke

DAY = date(2026, 12, 28)
ID = "261228-1"


@pytest.fixture(autouse=True)
def pinned_clock(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(
        "dayledger.dayedit.now_in", lambda tz: datetime(2026, 12, 29, 12, tzinfo=tz)
    )


def _run(journal: Path, *args: str) -> None:
    code, _, err = invoke(*args, journal=journal)
    assert code == 0, err


class Session:
    def __init__(self, journal: Path, conn: sqlite3.Connection) -> None:
        self.said: list[str] = []
        self.editor = DayEditor(
            conn,
            load_config(journal),
            DAY,
            report=lambda result: None,
            say=self.said.append,
            confirm=pytest.fail,
        )
        self.live = LiveFile(self.editor)
        self.live.open()

    def read(self) -> str:
        return self.live.path.read_text(encoding="utf-8")

    def save(self, text: str) -> str:
        self.live.path.write_text(text, encoding="utf-8")
        self.live.sync()
        return self.read()


@pytest.fixture
def session(journal: Path) -> Generator[Session]:
    _run(journal, "add", "--at", "2026-12-28T09:00", "TODO: Book MOT plan:2026-12-30")
    conn = connect(journal / "dayledger.db")
    init_db(conn)
    current = Session(journal, conn)
    yield current
    current.live.close()
    conn.close()


def _one(journal: Path, query: str) -> tuple[object, ...]:
    conn = connect(journal / "dayledger.db")
    try:
        return tuple(conn.execute(query).fetchone())
    finally:
        conn.close()


def test_file_starts_with_a_version_line(session: Session) -> None:
    assert session.read().startswith("<!-- journal rev 1: keep this line -->\n# 2026-12-28\n")


def test_outside_change_shows_without_a_save(journal: Path, session: Session) -> None:
    before = session.read()
    session.live.sync()
    assert session.read() == before and session.said == []
    _run(journal, "todo", "edit", ID, "--plan", "2026-12-31")
    session.live.sync()
    assert session.read() == before.replace("rev 1", "rev 2").replace("12-30", "12-31")
    assert "changed elsewhere" in session.said[0]


def test_stale_save_keeps_the_outside_change(journal: Path, session: Session) -> None:
    stale = session.read()
    _run(journal, "todo", "edit", ID, "--plan", "2026-12-31")
    _run(journal, "add", "--at", "2026-12-28T10:00", "outside")
    session.live.sync()
    shown = session.save(stale.replace("Book MOT", "Book the MOT"))
    assert _one(journal, "SELECT text, scheduled FROM todos") == ("Book the MOT", "2026-12-31")
    assert _one(journal, "SELECT count(*) FROM entries WHERE deleted_at IS NULL") == (2,)
    assert "Book the MOT plan:2026-12-31" in shown and "outside" in shown


def test_second_stale_save_does_not_duplicate(journal: Path, session: Session) -> None:
    stale = session.read()
    _run(journal, "add", "--at", "2026-12-28T10:00", "outside")
    session.live.sync()
    first = stale + "\n## 11:00\nmine\n"
    session.save(first)
    session.save(first + "more\n")
    assert _one(journal, "SELECT count(*) FROM entries") == (3,)
    assert _one(journal, "SELECT body FROM entries WHERE id = 3") == ("mine\nmore",)


def test_save_that_meets_an_outside_change_gets_a_new_version(
    journal: Path, session: Session
) -> None:
    before = session.read()
    _run(journal, "add", "--at", "2026-12-28T10:00", "outside")
    shown = session.save(before + "\n## 11:00\nTODO: new\n")
    assert "rev 2" in shown and "outside" in shown
    # The tab did not reload and the user typed on.
    session.save(before + "\n## 11:00\nTODO: new\nbelow\n")
    assert _one(journal, "SELECT count(*) FROM todos") == (2,)
    assert _one(journal, "SELECT count(*) FROM entries") == (3,)


def test_unsaved_text_on_disk_is_not_overwritten(journal: Path, session: Session) -> None:
    rejected = session.save(session.read() + "\n## 10:00 #7\nx\n")
    assert "not saved" in session.said[0]
    _run(journal, "add", "--at", "2026-12-28T10:00", "outside")
    session.live.sync()
    assert session.read() == rejected


@pytest.mark.parametrize("line", ["", "<!-- journal rev 9 -->\n"], ids=["missing", "unknown"])
def test_save_with_no_usable_version_line_is_refused(
    journal: Path, session: Session, line: str
) -> None:
    stale = session.read()
    _run(journal, "todo", "edit", ID, "--plan", "2026-12-31")
    session.live.sync()
    session.save(line + stale.split("\n", 1)[1])
    assert "not saved" in session.said[-1] and "Press undo" in session.said[-1]
    assert "<!-- journal rev 2: keep this line -->" in session.said[-1]
    assert _one(journal, "SELECT scheduled FROM todos") == ("2026-12-31",)


def test_error_line_numbers_count_the_version_line(session: Session) -> None:
    session.save(session.read() + "\n## 10:00 #7\nx\n")
    assert "Line 7:" in session.said[0]


def test_versions_are_kept_for_a_leftover_file(journal: Path, session: Session) -> None:
    _run(journal, "todo", "edit", ID, "--plan", "2026-12-31")
    session.live.sync()
    kept = json.loads(session.live.base_path.read_text(encoding="utf-8"))
    assert kept["rev"] == 2 and set(kept["versions"]) == {"1", "2"}


def test_leftover_from_an_older_version_merges(journal: Path, session: Session) -> None:
    stale = session.read()
    _run(journal, "todo", "edit", ID, "--plan", "2026-12-31")
    session.live.sync()
    session.live.path.write_text(stale.replace("Book", "Plan"), encoding="utf-8")
    again = DayEditor(
        session.editor.conn,
        session.editor.cfg,
        DAY,
        report=lambda result: None,
        say=session.said.append,
        confirm=lambda question: True,
    )
    live = LiveFile(again)
    live.open()
    assert live.close()
    assert _one(journal, "SELECT text, scheduled FROM todos") == ("Plan MOT", "2026-12-31")


def test_follows_a_replaced_database(journal: Path, session: Session, tmp_path: Path) -> None:
    other = tmp_path / "other"
    _run(other, "add", "--at", "2026-12-28T09:00", "restored")
    for file in journal.glob("dayledger.db*"):
        file.unlink()
    (other / "dayledger.db").rename(journal / "dayledger.db")
    session.live.sync()
    assert "restored" in session.read()
