"""Behaviour shared by the CLI and the web API: serializers and edit conflicts."""

from __future__ import annotations

import sqlite3
from collections.abc import Generator
from contextlib import closing
from datetime import date
from pathlib import Path
from typing import Literal

import pytest

from dayledger.config import Config, load_config
from dayledger.db import connect, edit_entry, edit_todo, entry_todos, get_entry, get_todo
from dayledger.errors import ConflictError, InputError
from dayledger.views import clean, entry_to_dict, escape_json, todo_to_dict
from tests.conftest import invoke

pytestmark = pytest.mark.usefixtures("due_defaults")

TODO_ID = "261228-1"


@pytest.fixture
def conn(journal: Path, monkeypatch: pytest.MonkeyPatch) -> Generator[sqlite3.Connection]:
    text = "Took the #bus\nTODO: Call #car"
    code, _, err = invoke(
        "add", "--at", "2026-12-28T09:15:00+01:00", text, journal=journal, monkeypatch=monkeypatch
    )
    assert code == 0, err
    with closing(connect(journal / "dayledger.db")) as connection:
        yield connection


@pytest.fixture
def cfg(journal: Path) -> Config:
    return load_config(journal).with_zone("Europe/Amsterdam")


def test_clean_and_escape_json_make_hidden_characters_visible() -> None:
    assert clean("a\x1bb\u202ec\r\nd") == "a\\x1bb\\u202ec\nd"
    assert escape_json('"\u202e"') == '"\\u202e"'


def test_serializers(conn: sqlite3.Connection) -> None:
    entry = entry_to_dict(conn, get_entry(conn, 1))
    assert entry["tags"] == ["bus", "car"]
    assert entry["todos"] == [todo_to_dict(row) for row in entry_todos(conn, 1)]


@pytest.mark.parametrize(
    ("due", "expected"), [(date(2027, 1, 4), "2027-01-04"), ("none", None), (None, "2026-12-30")]
)
def test_edit_todo_takes_parsed_due(
    conn: sqlite3.Connection,
    cfg: Config,
    due: date | Literal["auto", "none"] | None,
    expected: str | None,
) -> None:
    edit_todo(conn, cfg, TODO_ID, due=due)
    assert get_todo(conn, TODO_ID)["due"] == expected


def test_edit_todo_with_current_base_text(conn: sqlite3.Connection, cfg: Config) -> None:
    assert edit_todo(conn, cfg, TODO_ID, text="Call garage", base_text="Call #car")
    assert get_todo(conn, TODO_ID)["text"] == "Call garage"


def test_edit_todo_rejects_stale_base_text(conn: sqlite3.Connection, cfg: Config) -> None:
    with pytest.raises(ConflictError):
        edit_todo(conn, cfg, TODO_ID, status="done", text="Mine", base_text="Old")
    row = get_todo(conn, TODO_ID)
    assert (row["text"], row["status"]) == ("Call #car", "open")


def test_edit_entry_rejects_stale_editor_base(conn: sqlite3.Connection, cfg: Config) -> None:
    with pytest.raises(ConflictError) as info:
        edit_entry(conn, cfg, 1, text="Mine", editor_base="Old body")
    assert isinstance(info.value, InputError)
    assert info.value.exit_code == 1
