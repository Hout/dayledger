"""due: and prio: tokens at the end of a new TODO line."""

from __future__ import annotations

import json
import sqlite3
from collections.abc import Generator
from contextlib import closing
from datetime import date
from pathlib import Path

import pytest

from dayledger import api
from dayledger.config import Config, load_config
from dayledger.db import connect, edit_entry, editable_entry_body, entry_todos
from dayledger.errors import InputError
from dayledger.parse import annotate_body, split_todo_fields
from dayledger.todos import parse_line_date
from tests.conftest import invoke

pytestmark = pytest.mark.usefixtures("due_defaults")

# A Monday.
AT = "2026-12-28T09:15:00+01:00"
MONDAY = date(2026, 12, 28)


@pytest.mark.parametrize(
    ("text", "expected"),
    [
        ("Call due:fri", ("Call", "fri", None, None)),
        ("Call prio:high", ("Call", None, "high", None)),
        ("Call #car due:fri prio:high", ("Call #car", "fri", "high", None)),
        ("Call due:fri #car Priority:HIGH #x", ("Call #car #x", "fri", "HIGH", None)),
        ("Call  the   garage DUE:none", ("Call  the   garage", "none", None, None)),
        ("due:fri", ("", "fri", None, None)),
        ("Explain due: and prio:", ("Explain due: and prio:", None, None, None)),
        ("Move due:fri to the doc", ("Move due:fri to the doc", None, None, None)),
        ("Keep due:fri. ", ("Keep", "fri.", None, None)),
        ("Overdue:fri", ("Overdue:fri", None, None, None)),
        ("Plain #car ", ("Plain #car ", None, None, None)),
    ],
)
def test_split_todo_fields(
    text: str, expected: tuple[str, str | None, str | None, str | None]
) -> None:
    assert split_todo_fields(text) == expected


@pytest.mark.parametrize(
    "text", ["x due:fri due:mon", "x prio:high priority:low", "x prio:low #a prio:low"]
)
def test_split_rejects_duplicate_key(text: str) -> None:
    with pytest.raises(InputError, match="twice"):
        split_todo_fields(text)


def test_annotate_body_replaces_texts_and_keeps_prefixes() -> None:
    text = "- todo: A due:fri\n* TODO[261228-9]: B prio:low\nTODO: C\n"
    annotated = annotate_body(text, {0: "261228-1", 2: "261228-10"}, {0: "A", 1: "B"})
    assert annotated == "- TODO[261228-1]: A\n* TODO[261228-9]: B\nTODO[261228-10]: C\n"


@pytest.mark.parametrize(
    ("value", "expected"),
    [
        ("today", MONDAY),
        ("Tomorrow", date(2026, 12, 29)),
        ("tue", date(2026, 12, 29)),
        ("FRI", date(2027, 1, 1)),
        ("Monday", date(2027, 1, 4)),
        ("sun", date(2027, 1, 3)),
        ("mon", date(2027, 1, 4)),
        ("31-12-2026", date(2026, 12, 31)),
        ("2026-12-31", date(2026, 12, 31)),
        ("none", None),
    ],
)
def test_parse_line_date(value: str, expected: date | None) -> None:
    cfg = Config(data_dir=Path("."), date_format="%d-%m-%Y")
    assert parse_line_date("due", value, MONDAY, cfg) == expected


@pytest.mark.parametrize("value", ["soon", "31-12-2026", "2026-02-30"])
def test_parse_line_date_rejects(value: str) -> None:
    with pytest.raises(InputError, match="due:"):
        parse_line_date("due", value, MONDAY, Config(data_dir=Path(".")))


def test_parse_line_date_past_date_range() -> None:
    with pytest.raises(InputError):
        parse_line_date("due", "tomorrow", date.max, Config(data_dir=Path(".")))


def add(journal: Path, text: str, at: str = AT) -> tuple[int, str, str]:
    return invoke("add", "--at", at, text, journal=journal)


@pytest.fixture
def cfg(journal: Path) -> Config:
    code, _, err = add(journal, "Start")
    assert code == 0, err
    return load_config(journal).with_zone("Europe/Amsterdam")


@pytest.fixture
def conn(journal: Path, cfg: Config) -> Generator[sqlite3.Connection]:
    with closing(connect(journal / "dayledger.db")) as connection:
        yield connection


def todos(conn: sqlite3.Connection) -> list[tuple[str, str, str | None, str]]:
    rows = conn.execute("SELECT id, text, due, priority FROM todos ORDER BY id")
    return [tuple(row) for row in rows]


def last_body(conn: sqlite3.Connection) -> str:
    return conn.execute("SELECT body FROM entries ORDER BY id DESC LIMIT 1").fetchone()[0]


def test_add_applies_and_strips_tokens(journal: Path, conn: sqlite3.Connection) -> None:
    text = (
        "Notes #x\n"
        "- TODO: Call #car due:fri prio:high\n"
        "TODO[261228-7]: Book due:none\n"
        "TODO: Default"
    )
    code, _, err = add(journal, text)
    assert code == 0, err
    assert todos(conn) == [
        ("261228-7", "Book", None, "normal"),
        ("261228-8", "Call #car", "2027-01-01", "high"),
        ("261228-9", "Default", "2026-12-30", "normal"),
    ]
    assert last_body(conn) == (
        "Notes #x\n- TODO[261228-8]: Call #car\nTODO[261228-7]: Book\nTODO[261228-9]: Default"
    )
    created = conn.execute(
        "SELECT new_value FROM todo_events WHERE todo_id = '261228-8'"
    ).fetchone()[0]
    assert created == "status=open due=2027-01-01 priority=high"


def test_relative_due_counts_from_today(journal: Path, conn: sqlite3.Connection) -> None:
    code, _, err = add(journal, "TODO: Old due:tomorrow", at="2026-01-05T09:00:00+01:00")
    assert code == 0, err
    assert todos(conn)[0][2] == "2026-12-29"


def test_explicit_due_skips_computing_the_default(journal: Path, conn: sqlite3.Connection) -> None:
    """On the last day of the calendar no default due date exists."""
    last = "9999-12-31 10:00"
    assert add(journal, "TODO: No due given", at=last)[0] == 1
    code, _, err = add(journal, "TODO: Due given due:today", at=last)
    assert code == 0, err
    assert todos(conn)[0][1:3] == ("Due given", "2026-12-28")


def test_due_with_spaced_date_format_accepts_iso(journal: Path, conn: sqlite3.Connection) -> None:
    (journal / "config.toml").write_text('[format]\ndate = "%d %b %Y"\n')
    code, _, err = add(journal, "TODO: Pay due:2026-12-31")
    assert code == 0, err
    assert todos(conn)[0][1:3] == ("Pay", "2026-12-31")


@pytest.mark.parametrize(
    "line",
    [
        "TODO: x due:soon",
        "TODO: x prio:urgent",
        "TODO: x due:fri due:mon",
        "TODO: due:fri",
        "TODO[261228-5]: prio:high",
    ],
)
def test_bad_token_rejects_whole_entry(journal: Path, conn: sqlite3.Connection, line: str) -> None:
    code, _, err = add(journal, f"TODO: Fine\n{line}")
    assert code == 1
    assert "Traceback" not in err
    assert todos(conn) == []
    assert conn.execute("SELECT COUNT(*) FROM entries").fetchone()[0] == 1


def test_editor_save_keeps_old_literal_token(
    journal: Path, conn: sqlite3.Connection, cfg: Config
) -> None:
    """A todo stored before tokens existed may end in one; it stays literal."""
    assert add(journal, "Prose\nTODO: Old")[0] == 0
    assert invoke("todo", "edit", "261228-1", "--text", "Old due:fri", journal=journal)[0] == 0
    row = conn.execute("SELECT * FROM entries ORDER BY id DESC LIMIT 1").fetchone()
    edited = editable_entry_body(row["body"], entry_todos(conn, row["id"])).replace(
        "Prose", "Changed"
    )
    assert edit_entry(conn, cfg, row["id"], text=edited, editor_base=row["body"])[0]
    assert todos(conn)[0][1] == "Old due:fri"


def test_api_add(conn: sqlite3.Connection, cfg: Config) -> None:
    def post(text: str) -> tuple[int, dict]:
        body = json.dumps({"text": text, "at": AT}).encode()
        response = api.handle(conn, cfg, "POST", "/api/v1/entries", "", body=body)
        return response.status, json.loads(response.body)

    status, entry = post("TODO: Api due:fri prio:low")
    assert status == 201
    todo = entry["todos"][0]
    assert (todo["text"], todo["due"], todo["priority"]) == ("Api", "2027-01-01", "low")
    assert post("TODO: Api due:soon")[0] == 400
