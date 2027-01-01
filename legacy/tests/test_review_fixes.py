"""Regressions: empty TODO lines, broken pipes and NUL characters."""

from __future__ import annotations

import os
import sqlite3
import subprocess
import sys
from contextlib import closing
from pathlib import Path

import pytest

from dayledger.db import connect
from tests.conftest import invoke

AT = "2026-12-28T09:00:00Z"


def query(journal: Path, sql: str) -> list[tuple[object, ...]]:
    with closing(connect(journal / "dayledger.db")) as conn:
        return [tuple(row) for row in conn.execute(sql)]


@pytest.mark.parametrize("line", ["TODO:  ", "TODO:    \t", "- TODO:  ", "TODO[261228-1]:  "])
def test_blank_todo_line_is_prose(journal: Path, line: str) -> None:
    assert invoke("add", "--at", AT, f"Prose\n{line}", journal=journal)[0] == 0
    assert query(journal, "SELECT * FROM todos") == []
    assert query(journal, "SELECT body FROM entries") == [(f"Prose\n{line}",)]


@pytest.fixture
def blank_todo(journal: Path) -> Path:
    """An entry as stored before blank TODO lines were rejected."""
    invoke("add", "--at", AT, "Prose\nTODO: x", journal=journal)
    with closing(connect(journal / "dayledger.db")) as conn:
        conn.execute("UPDATE todos SET text = ''")
        conn.execute("UPDATE entries SET body = 'Prose\nTODO[261228-1]:  '")
        conn.commit()
    return journal


@pytest.mark.parametrize("strip", [False, True])
def test_stored_blank_todo_allows_edits(
    blank_todo: Path, monkeypatch: pytest.MonkeyPatch, strip: bool
) -> None:
    def editor(initial: str = "") -> str:
        text = initial.replace("Prose", "Better")
        return "\n".join(line.rstrip() for line in text.splitlines()) if strip else text

    monkeypatch.setattr("dayledger.cli.edit_text_in_editor", editor)
    code, _, err = invoke("entry", "edit", "1", "--editor", journal=blank_todo)
    assert code == 0, err
    code, _, err = invoke("entry", "edit", "1", "--text", "Best", journal=blank_todo)
    assert code == 0, err
    code, _, err = invoke("todo", "edit", "261228-1", "--text", "Filled", journal=blank_todo)
    assert code == 0, err
    assert query(blank_todo, "SELECT body FROM entries") == [("Best\nTODO[261228-1]: Filled",)]


@pytest.mark.parametrize("command", [("list",), ("export",)])
def test_broken_pipe_is_quiet(journal: Path, command: tuple[str, ...]) -> None:
    invoke("add", "--at", AT, "Line", journal=journal)
    read, write = os.pipe()
    os.close(read)
    try:
        result = subprocess.run(
            [sys.executable, "-m", "dayledger.cli", "--dir", str(journal), *command],
            stdout=write,
            stderr=subprocess.PIPE,
            check=False,
        )
    finally:
        os.close(write)
    assert result.stderr == b""
    assert result.returncode == 1


@pytest.mark.parametrize("text", ["\0lead", "mid\0dle"])
def test_nul_is_rejected(journal: Path, text: str) -> None:
    for args, stdin in ((("add",), text), (("add", "--text", text), "")):
        code, _, err = invoke(*args, journal=journal, stdin=stdin)
        assert code == 1 and "NUL" in err
    assert query(journal, "SELECT * FROM entries") == []


def saved_path(err: str) -> Path:
    return Path(err.rstrip().rsplit(" ", 1)[1])


def test_nul_from_editor_keeps_text(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    def run_editor(cmd: list[str], path: Path) -> None:
        path.write_text("\0typed", encoding="utf-8")

    monkeypatch.setattr("dayledger.cli._run_editor", run_editor)
    code, _, err = invoke("add", "--editor", journal=journal)
    assert code == 1 and "NUL" in err
    saved = saved_path(err)
    assert saved.read_text(encoding="utf-8") == "\0typed"
    saved.unlink()


def test_database_error_keeps_editor_text(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    def fail(*args: object, **kwargs: object) -> None:
        raise sqlite3.OperationalError("database is locked")

    monkeypatch.setattr("dayledger.cli.edit_text_in_editor", lambda initial="": "typed")
    monkeypatch.setattr("dayledger.cli.add_entry", fail)
    code, _, err = invoke("add", "--editor", journal=journal)
    assert code == 3 and "database is locked" in err
    saved = saved_path(err)
    assert saved.read_text(encoding="utf-8") == "typed"
    saved.unlink()
