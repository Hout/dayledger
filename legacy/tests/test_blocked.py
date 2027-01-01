"""BLOCKED[id] / UNBLOCKED[id] lines, the blocked reason and schema v4."""

from __future__ import annotations

import sqlite3
from contextlib import closing
from datetime import datetime
from pathlib import Path

import pytest

from dayledger.config import load_config
from dayledger.db import connect, day_text, init_db, save_day
from tests.conftest import invoke

FIRST = "261221-1"
SECOND = "261221-2"
# Wednesday.
NOW = datetime(2026, 12, 30, 12)


@pytest.fixture(autouse=True)
def pinned_clock(monkeypatch: pytest.MonkeyPatch) -> None:
    for module in ("cli", "dayedit"):
        monkeypatch.setattr(f"dayledger.{module}.now_in", lambda tz: NOW.replace(tzinfo=tz))


def _run(journal: Path, *args: str) -> str:
    code, out, err = invoke(*args, journal=journal)
    assert code == 0, err
    return out


def _fail(journal: Path, *args: str) -> str:
    code, _, err = invoke(*args, journal=journal)
    assert code != 0
    return err


def _add(journal: Path, text: str, day: str = "2026-12-22") -> str:
    return _run(journal, "add", "--at", f"{day}T09:00", "--text", text)


def _todos(journal: Path) -> None:
    _add(journal, "TODO: ship\nTODO: other", "2026-12-21")


def _sql(journal: Path, query: str) -> list[tuple[object, ...]]:
    with closing(sqlite3.connect(journal / "dayledger.db")) as conn:
        return conn.execute(query).fetchall()


def _reason(journal: Path, todo_id: str = FIRST) -> object:
    [(value,)] = _sql(journal, f"SELECT blocked FROM todos WHERE id = '{todo_id}'")
    return value


def _events(journal: Path, todo_id: str = FIRST) -> list[tuple[object, ...]]:
    return _sql(
        journal,
        "SELECT action, old_value, new_value FROM todo_events "
        f"WHERE todo_id = '{todo_id}' AND action IN ('blocked','unblocked') ORDER BY id",
    )


def test_lines_block_and_unblock(journal: Path) -> None:
    _todos(journal)
    out = _add(journal, f"- BLOCKED[{FIRST}]: waiting for #ops")
    assert "blocked: waiting for #ops" in out
    assert _reason(journal) == "waiting for #ops"
    _add(journal, f"UNBLOCKED[{FIRST}]: arrived")
    assert _reason(journal) is None
    assert _events(journal) == [
        ("blocked", None, "waiting for #ops"),
        ("unblocked", "waiting for #ops", None),
    ]
    assert "(arrived)" in _run(journal, "todo", "history", FIRST)


@pytest.mark.parametrize(
    "text",
    [
        f"BLOCKED[{FIRST}]",
        f"BLOCKED[{FIRST}]:   ",
        "BLOCKED[261221-9]: x",
        f"BLOCKED[{FIRST}]: a\nBLOCKED[{FIRST}]: b",
        f"BLOCKED[{FIRST}]: a\nDONE[{FIRST}]",
        f"BLOCKED[{FIRST}]: a\nUNBLOCKED[{FIRST}]",
    ],
)
def test_bad_lines_save_nothing(journal: Path, text: str) -> None:
    _todos(journal)
    _fail(journal, "add", "--text", f"note\n{text}")
    assert _sql(journal, "SELECT COUNT(*) FROM entries") == [(1,)]
    assert _reason(journal) is None


def test_closed_todo_cannot_be_blocked(journal: Path) -> None:
    _todos(journal)
    _add(journal, f"DONE[{FIRST}]")
    assert "not open" in _fail(journal, "add", "--text", f"BLOCKED[{FIRST}]: x")


@pytest.mark.parametrize("keyword", ["DONE", "CANCELLED"])
def test_closing_clears_and_reopening_keeps_it_clear(journal: Path, keyword: str) -> None:
    _todos(journal)
    _add(journal, f"BLOCKED[{FIRST}]: x")
    _add(journal, f"{keyword}[{FIRST}]")
    assert _reason(journal) is None
    assert _events(journal)[-1] == ("unblocked", "x", None)
    _run(journal, "todo", "edit", FIRST, "--status", "open")
    assert _reason(journal) is None


def test_new_reason_replaces_and_keeps_the_start(journal: Path) -> None:
    _todos(journal)
    _add(journal, f"BLOCKED[{FIRST}]: a")
    _sql_update(
        journal, "UPDATE todo_events SET at = '2026-12-22T08:00:00Z' WHERE action = 'blocked'"
    )
    _add(journal, f"BLOCKED[{FIRST}]: b")
    assert _reason(journal) == "b"
    out = _run(journal, "todos", "--blocked")
    assert "blocked 8d: b" in out


def _sql_update(journal: Path, query: str) -> None:
    with closing(sqlite3.connect(journal / "dayledger.db")) as conn, conn:
        conn.execute(query)


def test_blocked_list_is_longest_first(journal: Path) -> None:
    _todos(journal)
    _add(journal, f"BLOCKED[{SECOND}]: newer")
    _add(journal, f"BLOCKED[{FIRST}]: older")
    _sql_update(
        journal,
        "UPDATE todo_events SET at = '2026-12-01T08:00:00Z' "
        f"WHERE action = 'blocked' AND todo_id = '{FIRST}'",
    )
    out = _run(journal, "todos", "--blocked")
    assert out.index("older") < out.index("newer")
    _fail(journal, "todos", "--blocked", "--completed")


def test_removing_the_line_or_entry_keeps_it_blocked(journal: Path) -> None:
    _todos(journal)
    _add(journal, f"BLOCKED[{FIRST}]: x\nnote")
    _run(journal, "entry", "edit", "2", "--text", "note")
    _run(journal, "entry", "delete", "2")
    assert _reason(journal) == "x"


def _edit(journal: Path, text: str) -> None:
    _run(journal, "entry", "edit", "2", "--text", text)


def test_rewording_updates_only_the_current_reason(journal: Path) -> None:
    _todos(journal)
    _add(journal, f"BLOCKED[{FIRST}]: wating")
    _edit(journal, f"BLOCKED[{FIRST}]: waiting")
    assert _reason(journal) == "waiting"
    _add(journal, f"UNBLOCKED[{FIRST}]")
    _edit(journal, f"BLOCKED[{FIRST}]: waiting for ops")
    assert _reason(journal) is None


def test_same_line_again_in_one_entry_blocks_again(journal: Path) -> None:
    _todos(journal)
    _add(journal, f"BLOCKED[{FIRST}]: x")
    _edit(journal, f"BLOCKED[{FIRST}]: x\nUNBLOCKED[{FIRST}]")
    assert _reason(journal) is None
    _edit(journal, f"BLOCKED[{FIRST}]: x\nUNBLOCKED[{FIRST}]\nBLOCKED[{FIRST}]: x")
    assert _reason(journal) == "x"
    # Unchanged lines do not act again.
    _run(journal, "todo", "edit", FIRST, "--unblock")
    _edit(journal, f"more\nBLOCKED[{FIRST}]: x\nUNBLOCKED[{FIRST}]\nBLOCKED[{FIRST}]: x")
    assert _reason(journal) is None


def test_unblocking_an_unblocked_todo_records_the_note(journal: Path) -> None:
    _todos(journal)
    _add(journal, f"UNBLOCKED[{FIRST}]: fine")
    assert _events(journal) == []
    assert "(fine)" in _run(journal, "todo", "history", FIRST)


def test_day_save_blocks_from_a_later_day(journal: Path) -> None:
    _todos(journal)
    journal.mkdir(exist_ok=True)
    cfg = load_config(journal, None)
    with closing(connect(journal / "dayledger.db")) as conn:
        init_db(conn)
        day = NOW.date()
        base = day_text(conn, cfg, day)
        now = NOW.replace(tzinfo=cfg.tz)
        text = f"{base}\n## 10:00\nBLOCKED[{FIRST}]: ops\nTODO: ask ops re {FIRST}\n"
        result = save_day(conn, cfg, day, text, base=base, now=now)
    assert [row["id"] for row in result.closed] == [FIRST]
    assert [row["id"] for row in result.todos] == ["261230-1"]
    assert _reason(journal) == "ops"


def test_cli_edit_blocks_and_unblocks(journal: Path) -> None:
    _todos(journal)
    _run(journal, "todo", "edit", FIRST, "--blocked", "vendor")
    assert "blocked:  since " in _run(journal, "todo", "show", FIRST)
    _run(journal, "todo", "edit", FIRST, "--unblock")
    assert _reason(journal) is None
    _fail(journal, "todo", "edit", FIRST, "--blocked", "  ")
    _fail(journal, "todo", "edit", FIRST, "--blocked", "a\nb")
    with pytest.raises(SystemExit):
        invoke("todo", "edit", FIRST, "--blocked", "x", "--unblock", journal=journal)
    _fail(journal, "todo", "edit", FIRST, "--blocked", "x", "--status", "done")


def test_export_and_json_carry_the_reason(journal: Path) -> None:
    _todos(journal)
    _add(journal, f"BLOCKED[{FIRST}]: a|b")
    assert "open (blocked: a\\|b)" in _run(journal, "export")
    assert '"blocked": "a|b"' in _run(journal, "todo", "show", FIRST, "--json")


def test_tag_rename_rewrites_the_reason(journal: Path) -> None:
    _todos(journal)
    _add(journal, f"BLOCKED[{FIRST}]: ask #sam")
    _run(journal, "tag", "rename", "sam", "samira")
    assert _reason(journal) == "ask #samira"
    _edit(journal, f"BLOCKED[{FIRST}]: ask #samira today")
    assert _reason(journal) == "ask #samira today"


def test_live_start_lists_each_todo_once(journal: Path) -> None:
    _add(
        journal,
        "TODO: late due:2026-12-23\nTODO: stuck plan:2026-12-30\nTODO: waiting plan:2027-01-08\n"
        "TODO: now plan:2026-12-30",
        "2026-12-21",
    )
    _add(journal, f"BLOCKED[{FIRST}]: a\nBLOCKED[{SECOND}]: b\nBLOCKED[261221-3]: c")
    out = _run(journal, "day", "--live", "--editor-cmd", "true")
    overdue, rest = out.split("blocked:\n", 1)
    blocked, today = rest.split("today:\n")
    assert "late" in overdue and "blocked: a" in overdue
    assert "stuck" in blocked and "waiting" in blocked and "late" not in blocked
    assert "now" in today and "stuck" not in today


def test_indented_blocker_lines_warn(journal: Path) -> None:
    _todos(journal)
    code, _, err = invoke("add", "--text", f"x\n  BLOCKED[{FIRST}]: y", journal=journal)
    assert code == 0 and "warning: indented line" in err


def test_blocked_on_a_closed_todo_fails_in_the_database(journal: Path) -> None:
    _todos(journal)
    with pytest.raises(sqlite3.IntegrityError):
        _sql_update(journal, "UPDATE todos SET status = 'done', blocked = 'x'")


def test_edit_rejects_empty_reason(journal: Path) -> None:
    _todos(journal)
    _add(journal, "note")
    assert "reason" in _fail(journal, "entry", "edit", "2", "--text", f"BLOCKED[{FIRST}]")
