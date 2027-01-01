"""The planned day of a todo: todos.scheduled, never later than due."""

from __future__ import annotations

import json
import sqlite3
from collections.abc import Generator
from contextlib import closing
from pathlib import Path

import pytest

from dayledger import api
from dayledger.config import Config, load_config
from dayledger.db import connect
from dayledger.errors import InputError
from dayledger.parse import split_todo_fields
from tests.conftest import invoke

pytestmark = pytest.mark.usefixtures("due_defaults")

# A Monday.
AT = "2026-12-28T09:15:00+01:00"
ID = "261228-1"


def add(journal: Path, text: str) -> tuple[int, str, str]:
    return invoke("add", "--at", AT, text, journal=journal)


def edit(journal: Path, *args: str) -> tuple[int, str, str]:
    return invoke("todo", "edit", ID, *args, journal=journal)


@pytest.fixture
def cfg(journal: Path) -> Config:
    code, _, err = add(journal, "TODO: Task due:2026-12-31")
    assert code == 0, err
    return load_config(journal).with_zone("Europe/Amsterdam")


@pytest.fixture
def conn(journal: Path, cfg: Config) -> Generator[sqlite3.Connection]:
    with closing(connect(journal / "dayledger.db")) as connection:
        yield connection


def dates(conn: sqlite3.Connection, todo_id: str = ID) -> tuple[str | None, str | None]:
    row = conn.execute("SELECT due, scheduled FROM todos WHERE id = ?", (todo_id,)).fetchone()
    return tuple(row)


def events(conn: sqlite3.Connection) -> list[tuple[str, str | None, str | None]]:
    query = "SELECT action, old_value, new_value FROM todo_events ORDER BY id"
    return [tuple(row) for row in conn.execute(query)]


def test_split_reads_plan() -> None:
    assert split_todo_fields("x plan:fri due:sun #a PRIO:low") == ("x #a", "sun", "low", "fri")
    with pytest.raises(InputError, match="plan twice"):
        split_todo_fields("x plan:fri plan:mon")


def test_add_with_plan_token(journal: Path, conn: sqlite3.Connection) -> None:
    code, out, err = add(journal, "TODO: Pay plan:tue due:fri")
    assert code == 0, err
    assert "due 2027-01-01  plan 2026-12-29" in out
    assert dates(conn, "261228-2") == ("2027-01-01", "2026-12-29")
    assert events(conn)[-1] == (
        "created",
        None,
        "status=open due=2027-01-01 priority=normal scheduled=2026-12-29",
    )


@pytest.mark.parametrize("line", ["plan:soon", "plan:fri due:tue"])
def test_add_rejects_bad_plan(journal: Path, conn: sqlite3.Connection, line: str) -> None:
    code, _, err = add(journal, f"TODO: Pay {line}")
    assert code == 1
    assert "plan" in err.lower()
    assert conn.execute("SELECT COUNT(*) FROM todos").fetchone()[0] == 1


def test_edit_plan_sets_and_clears_and_keeps_due(journal: Path, conn: sqlite3.Connection) -> None:
    assert edit(journal, "--plan", "2026-12-31")[0] == 0
    assert dates(conn) == ("2026-12-31", "2026-12-31")
    assert edit(journal, "--plan", "none")[0] == 0
    assert dates(conn) == ("2026-12-31", None)
    assert events(conn)[1:] == [
        ("scheduled", None, "2026-12-31"),
        ("scheduled", "2026-12-31", None),
    ]


@pytest.mark.parametrize(
    "args",
    [("--plan", "2027-01-01"), ("--due", "2026-12-28", "--status", "done")],
)
def test_plan_after_due_is_rejected(
    journal: Path, conn: sqlite3.Connection, args: tuple[str, ...]
) -> None:
    assert edit(journal, "--plan", "2026-12-29")[0] == 0
    code, _, err = edit(journal, *args)
    assert code == 1
    assert "due" in err
    assert dates(conn) == ("2026-12-31", "2026-12-29")
    assert conn.execute("SELECT status FROM todos").fetchone()[0] == "open"


def test_due_and_plan_move_together(journal: Path, conn: sqlite3.Connection) -> None:
    assert edit(journal, "--due", "2027-01-08", "--plan", "2027-01-05")[0] == 0
    assert dates(conn) == ("2027-01-08", "2027-01-05")


def test_plan_without_due(journal: Path, conn: sqlite3.Connection) -> None:
    assert edit(journal, "--due", "none", "--plan", "2027-03-01")[0] == 0
    assert dates(conn) == (None, "2027-03-01")


def test_show_history_export_and_json(journal: Path, conn: sqlite3.Connection) -> None:
    assert edit(journal, "--plan", "2026-12-29")[0] == 0
    assert "plan:     2026-12-29" in invoke("todo", "show", ID, journal=journal)[1]
    history = invoke("todo", "history", ID, journal=journal)[1]
    assert "scheduled  - -> 2026-12-29" in history
    export = invoke("export", journal=journal)[1]
    assert "| 2026-12-31 | 2026-12-29 |" in export
    data = json.loads(invoke("todos", "--json", journal=journal)[1])
    assert data[0]["scheduled"] == "2026-12-29"


def test_api_shows_plan(journal: Path, conn: sqlite3.Connection, cfg: Config) -> None:
    (journal / "config.toml").write_text('[format]\ndate = "%d-%m-%Y"\n')
    cfg = load_config(journal).with_zone("Europe/Amsterdam")
    assert edit(journal, "--plan", "29-12-2026")[0] == 0

    def get(path: str) -> dict:
        return json.loads(api.handle(conn, cfg, "GET", f"/api/v1{path}", "").body)

    todo = get(f"/todos/{ID}")
    assert (todo["scheduled"], todo["scheduled_display"]) == ("2026-12-29", "29-12-2026")
    assert get(f"/todos/{ID}/history")["items"][-1]["new_display"] == "29-12-2026"
