from __future__ import annotations

import sqlite3
from collections.abc import Generator
from dataclasses import replace
from datetime import date, datetime
from pathlib import Path

import pytest

from dayledger.config import Config, load_config
from dayledger.db import DeletionsNeeded, connect, day_text, edit_todo, init_db, save_day
from dayledger.errors import ConflictError, InputError

DAY = date(2026, 12, 28)


@pytest.fixture
def cfg(tmp_path: Path) -> Config:
    (tmp_path / "config.toml").write_text('[format]\ntimezone = "Europe/Amsterdam"\n')
    return load_config(tmp_path)


@pytest.fixture
def conn(tmp_path: Path) -> Generator[sqlite3.Connection]:
    connection = connect(tmp_path / "dayledger.db")
    init_db(connection)
    yield connection
    connection.close()


def _save(conn: sqlite3.Connection, cfg: Config, text: str, base: str | None = None, **kwargs):
    now = datetime(2026, 12, 28, 16, 45, 30, tzinfo=cfg.tz)
    base = day_text(conn, cfg, DAY) if base is None else base
    return save_day(conn, cfg, DAY, text, base=base, now=now, **kwargs)


def _rows(conn: sqlite3.Connection, query: str) -> list[tuple[object, ...]]:
    return [tuple(row) for row in conn.execute(query)]


def test_save_creates_entries_and_todos(conn: sqlite3.Connection, cfg: Config) -> None:
    result = _save(conn, cfg, "Morning\n## 14:30\nTODO: Book MOT due:fri\n")
    assert result.added == [1, 2]
    assert [todo["id"] for todo in result.todos] == ["261228-1"]
    assert day_text(conn, cfg, DAY) == (
        "# 2026-12-28\n\n## 14:30 #2\nTODO[261228-1]: Book MOT due:2027-01-01 plan:2026-12-30\n"
        "\n## 16:45 #1\nMorning\n"
    )
    assert _rows(conn, "SELECT due FROM todos") == [("2027-01-01",)]


def test_save_updates_changed_sections_only(conn: sqlite3.Connection, cfg: Config) -> None:
    _save(conn, cfg, "## 09:00\none\n## 10:00\nTODO: Call\n")
    conn.execute("UPDATE entries SET created_at = '2026-12-28T08:00:42Z' WHERE id = 1")
    text = day_text(conn, cfg, DAY).replace("Call", "Call Bob") + "DONE[261228-1]: ok\n"
    result = _save(conn, cfg, text)
    assert (result.added, result.updated) == ([], [2])
    assert [todo["status"] for todo in result.closed] == ["done"]
    assert _rows(conn, "SELECT text, status FROM todos") == [("Call Bob", "done")]
    assert _rows(conn, "SELECT created_at FROM entries WHERE id = 1") == [("2026-12-28T08:00:42Z",)]
    assert _save(conn, cfg, day_text(conn, cfg, DAY)).updated == []


def test_save_changes_time(conn: sqlite3.Connection, cfg: Config) -> None:
    _save(conn, cfg, "## 09:00\nTODO: Call\n")
    result = _save(conn, cfg, day_text(conn, cfg, DAY).replace("09:00", "09:30"))
    assert result.updated == [1]
    assert _rows(conn, "SELECT created_at FROM entries") == [("2026-12-28T08:30:00Z",)]


@pytest.mark.parametrize("emptied", [True, False], ids=["emptied", "removed"])
def test_deletion_needs_confirmation(conn: sqlite3.Connection, cfg: Config, emptied: bool) -> None:
    _save(conn, cfg, "## 09:00\nTODO: Call\n## 10:00\ntwo\n")
    text = ("## 09:00 #1\n\n" if emptied else "") + "## 10:00 #2\ntwo changed\n"
    with pytest.raises(DeletionsNeeded) as raised:
        _save(conn, cfg, text)
    assert raised.value.entry_ids == (1,)
    assert _rows(conn, "SELECT body FROM entries WHERE id = 2") == [("two",)]
    result = _save(conn, cfg, text, delete=frozenset({1}))
    assert (result.deleted, result.updated) == ([1], [2])
    assert _rows(conn, "SELECT id FROM entries WHERE deleted_at IS NOT NULL") == [(1,)]
    assert day_text(conn, cfg, DAY) == "# 2026-12-28\n\n## 10:00 #2\ntwo changed\n"


@pytest.mark.parametrize(
    ("extra", "message"),
    [
        ("## 11:00 #9\nx\n", "no entry #9"),
        ("## 11:00\nTODO[261228-1]: Call\n", "261228-1"),
        ("## 25:00\nx\n", "25:00"),
        ("## 11:00\nDONE[261228-9]\n", "261228-9"),
    ],
)
def test_bad_text_writes_nothing(
    conn: sqlite3.Connection, cfg: Config, extra: str, message: str
) -> None:
    _save(conn, cfg, "## 09:00\nTODO: Call\n")
    before = day_text(conn, cfg, DAY)
    text = before.replace("Call", "Call Bob") + "## 10:00\nTODO: New\n" + extra
    with pytest.raises(Exception, match=message):
        _save(conn, cfg, text)
    assert day_text(conn, cfg, DAY) == before


def test_day_changed_elsewhere_is_a_conflict(conn: sqlite3.Connection, cfg: Config) -> None:
    _save(conn, cfg, "## 09:00\none\n")
    base = day_text(conn, cfg, DAY)
    _save(conn, cfg, base + "## 10:00\ntwo\n")
    with pytest.raises(ConflictError):
        _save(conn, cfg, base.replace("one", "mine"), base=base)


def test_text_without_header_is_for_today_only(conn: sqlite3.Connection, cfg: Config) -> None:
    with pytest.raises(InputError, match="## HH:MM"):
        save_day(
            conn,
            cfg,
            date(2026, 12, 27),
            "x\n",
            base=day_text(conn, cfg, date(2026, 12, 27)),
            now=datetime(2026, 12, 28, 9, tzinfo=cfg.tz),
        )


@pytest.mark.parametrize(
    ("first", "again"),
    [
        ("## 14:30\nTODO: Book MOT due:fri\n", "## 14:30\nTODO: Book MOT due:fri\nmore\n"),
        ("Morning\nTODO: Book MOT\n", "Morning\nTODO: Book MOT\nmore\n"),
    ],
    ids=["header", "no header"],
)
def test_stale_text_without_ids_is_relinked(
    conn: sqlite3.Connection, cfg: Config, first: str, again: str
) -> None:
    _save(conn, cfg, first)
    result = _save(conn, cfg, again, adoptable=frozenset({1}))
    assert (result.added, result.updated, result.deleted) == ([], [1], [])
    assert _rows(conn, "SELECT id, text FROM todos") == [("261228-1", "Book MOT")]
    assert _rows(conn, "SELECT count(*) FROM entries") == [(1,)]


def test_entry_from_before_is_not_taken_over(conn: sqlite3.Connection, cfg: Config) -> None:
    _save(conn, cfg, "## 09:00\nold\n")
    with pytest.raises(DeletionsNeeded):
        _save(conn, cfg, "## 09:00\nsomething else\n")
    assert _rows(conn, "SELECT body FROM entries") == [("old",)]


@pytest.mark.parametrize(
    ("day", "due", "scheduled"),
    [
        # A past day counts from today (Tue 29th), a later day from itself.
        (date(2026, 12, 21), "2027-01-01", "2026-12-31"),
        (date(2027, 1, 4), "2027-01-07", "2027-01-06"),
    ],
    ids=["past", "future"],
)
@pytest.mark.parametrize("existing", [False, True], ids=["new entry", "edited entry"])
def test_default_dates_count_from_the_day_of_adding(
    conn: sqlite3.Connection, cfg: Config, day: date, due: str, scheduled: str, existing: bool
) -> None:
    cfg = replace(cfg, default_due_working_days=3, default_plan_working_days=2)
    now = datetime(2026, 12, 29, 9, tzinfo=cfg.tz)
    text = "## 09:00\nnote\n"
    if existing:
        save_day(conn, cfg, day, text, base=day_text(conn, cfg, day), now=now)
        text = day_text(conn, cfg, day)
    text += "TODO: Call\n"
    save_day(conn, cfg, day, text, base=day_text(conn, cfg, day), now=now)
    assert _rows(conn, "SELECT due, scheduled FROM todos") == [(due, scheduled)]
    assert _rows(conn, "SELECT substr(id, 1, 6) FROM todos") == [(f"{day:%y%m%d}",)]


def test_token_added_before_reload_is_applied(conn: sqlite3.Connection, cfg: Config) -> None:
    _save(conn, cfg, "## 09:00\nTODO: Book\n")
    result = _save(conn, cfg, "## 09:00\nTODO: Book due:fri prio:high\n", adoptable=frozenset({1}))
    assert (result.added, result.updated) == ([], [1])
    assert _rows(conn, "SELECT text, due, priority FROM todos") == [("Book", "2027-01-01", "high")]


def test_day_text_shows_field_tokens(conn: sqlite3.Connection, cfg: Config) -> None:
    _save(conn, cfg, "## 09:00\nTODO: Book due:fri plan:tomorrow prio:high #car\n")
    assert day_text(conn, cfg, DAY) == (
        "# 2026-12-28\n\n## 09:00 #1\n"
        "TODO[261228-1]: Book #car due:2027-01-01 plan:2026-12-29 prio:high\n"
    )
    assert _rows(conn, "SELECT body FROM entries") == [("TODO[261228-1]: Book #car",)]
    assert _save(conn, cfg, day_text(conn, cfg, DAY)).updated == []


def test_removed_token_clears_the_field(conn: sqlite3.Connection, cfg: Config) -> None:
    _save(conn, cfg, "## 09:00\nTODO: Book due:fri plan:tomorrow prio:high\n")
    result = _save(conn, cfg, "## 09:00 #1\nTODO[261228-1]: Book plan:2026-12-29\n")
    assert result.updated == [1]
    assert _rows(conn, "SELECT due, scheduled, priority FROM todos") == [
        (None, "2026-12-29", "normal")
    ]
    assert _rows(conn, "SELECT body FROM entries") == [("TODO[261228-1]: Book",)]


def test_line_that_lost_its_id_clears_nothing(conn: sqlite3.Connection, cfg: Config) -> None:
    _save(conn, cfg, "## 09:00\nTODO: Book due:fri\n")
    _save(conn, cfg, "## 09:00\nTODO: Book\nmore\n", adoptable=frozenset({1}))
    assert _rows(conn, "SELECT due FROM todos") == [("2027-01-01",)]


def test_literal_tokens_in_todo_text_stay_text(conn: sqlite3.Connection, cfg: Config) -> None:
    _save(conn, cfg, "## 09:00\nTODO: Book due:fri\n")
    edit_todo(conn, cfg, "261228-1", text="Explain due:x")
    text = day_text(conn, cfg, DAY)
    assert text == "# 2026-12-28\n\n## 09:00 #1\nTODO[261228-1]: Explain due:x\n"
    _save(conn, cfg, text + "more\n")
    assert _rows(conn, "SELECT text, due FROM todos") == [("Explain due:x", "2027-01-01")]


def test_repeated_tokens_in_todo_text_stay_text(conn: sqlite3.Connection, cfg: Config) -> None:
    _save(conn, cfg, "## 09:00\nTODO: Call\n")
    edit_todo(conn, cfg, "261228-1", text="Call due:fri due:mon")
    text = day_text(conn, cfg, DAY)
    assert "TODO[261228-1]: Call due:fri due:mon\n" in text
    _save(conn, cfg, text + "more\n")
    assert _rows(conn, "SELECT text FROM todos") == [("Call due:fri due:mon",)]


@pytest.mark.parametrize("date_format", ["%d-%m-%Y", "%d %b %Y", "%d-%m"])
def test_field_tokens_read_back_in_any_date_format(
    conn: sqlite3.Connection, cfg: Config, date_format: str
) -> None:
    cfg = replace(cfg, date_format=date_format)
    _save(conn, cfg, "## 09:00\nTODO: Book due:fri\n")
    assert _save(conn, cfg, day_text(conn, cfg, DAY) + "more\n").updated == [1]
    assert _rows(conn, "SELECT due FROM todos") == [("2027-01-01",)]


def test_field_changed_elsewhere_is_a_conflict(conn: sqlite3.Connection, cfg: Config) -> None:
    _save(conn, cfg, "## 09:00\nTODO: Book due:fri\n")
    base = day_text(conn, cfg, DAY)
    edit_todo(conn, cfg, "261228-1", due=date(2027, 1, 4))
    with pytest.raises(ConflictError):
        _save(conn, cfg, base + "more\n", base=base)


NEXT = date(2026, 12, 29)


def _night(conn: sqlite3.Connection, cfg: Config, text: str, **kwargs):
    """Save shortly after midnight in a file opened on DAY."""
    now = datetime(2026, 12, 29, 0, 1, tzinfo=cfg.tz)
    base = day_text(conn, cfg, DAY, NEXT)
    return save_day(conn, cfg, DAY, text, base=base, now=now, last=NEXT, **kwargs)


def test_text_without_header_after_midnight_goes_to_the_new_day(
    conn: sqlite3.Connection, cfg: Config
) -> None:
    _save(conn, cfg, "## 23:50\nlate\n")
    text = day_text(conn, cfg, DAY).replace("\n\n", "\n\nTODO: Sleep\n\n", 1)
    result = _night(conn, cfg, text)
    assert result.added == [2]
    assert [todo["id"] for todo in result.todos] == ["261229-1"]
    assert day_text(conn, cfg, DAY, NEXT) == (
        "# 2026-12-28\n\n## 23:50 #1\nlate\n"
        "\n# 2026-12-29\n\n## 00:01 #2\nTODO[261229-1]: Sleep plan:2026-12-31\n"
    )


def test_date_heading_places_a_timed_entry(conn: sqlite3.Connection, cfg: Config) -> None:
    _night(conn, cfg, "## 23:55\nbefore\n# 2026-12-29\n## 00:10\nafter\n")
    assert _rows(conn, "SELECT local_date, body FROM entries ORDER BY id") == [
        ("2026-12-28", "before"),
        ("2026-12-29", "after"),
    ]


@pytest.mark.parametrize("day", ["2026-12-27", "2026-12-30"])
def test_date_outside_the_file_is_refused(conn: sqlite3.Connection, cfg: Config, day: str) -> None:
    with pytest.raises(InputError, match="not in this file"):
        _night(conn, cfg, f"# {day}\n## 10:00\nx\n")
    assert _rows(conn, "SELECT count(*) FROM entries") == [(0,)]


def test_entry_cannot_move_to_another_day(conn: sqlite3.Connection, cfg: Config) -> None:
    _save(conn, cfg, "## 09:00\none\n")
    with pytest.raises(InputError, match="another date"):
        _night(conn, cfg, "# 2026-12-29\n## 09:00 #1\none\n")
    assert _rows(conn, "SELECT local_date FROM entries") == [("2026-12-28",)]


@pytest.mark.parametrize(
    "again",
    ["night\nmore\n", "# 2026-12-28\nnight\nmore\n"],
    ids=["no heading", "old heading"],
)
def test_stale_text_after_midnight_is_not_added_twice(
    conn: sqlite3.Connection, cfg: Config, again: str
) -> None:
    _night(conn, cfg, "night\n")
    result = _night(conn, cfg, again, adoptable=frozenset({1}))
    assert (result.added, result.updated, result.deleted) == ([], [1], [])
    assert _rows(conn, "SELECT local_date, body FROM entries") == [("2026-12-29", "night\nmore")]
