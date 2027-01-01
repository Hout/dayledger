"""`todo show` lists the creating entry and everything that names the todo's ID."""

from __future__ import annotations

import json
from pathlib import Path

from tests.conftest import invoke

FIRST = "261221-1"


def _run(journal: Path, *args: str) -> str:
    code, out, err = invoke(*args, journal=journal)
    assert code == 0, err
    return out


def _add(journal: Path, text: str, day: str = "2026-12-21") -> None:
    _run(journal, "add", "--at", f"{day}T09:00", "--text", text)


def test_show_prints_the_creating_entry(journal: Path) -> None:
    _add(journal, "TODO: ship\nwaiting on the certificate")
    out = _run(journal, "todo", "show", FIRST)
    assert "waiting on the certificate" in out
    assert "mentioned in:" not in out


def test_show_lists_later_lines_and_todos(journal: Path) -> None:
    _add(journal, "TODO: ship")
    _add(journal, f"Sam called about {FIRST}\nunrelated\nTODO: ask ops re {FIRST}", "2026-12-22")
    out = _run(journal, "todo", "show", FIRST)
    mentioned = out.split("mentioned in:\n")[1]
    assert f"#2  Sam called about {FIRST}" in mentioned
    assert f"todo 261222-1 (open)  ask ops re {FIRST}" in mentioned
    assert "unrelated" not in out
    # The todo line is listed once, as the todo.
    assert mentioned.count("ask ops") == 1


def test_id_is_matched_exactly(journal: Path) -> None:
    _add(journal, "\n".join(f"TODO: item {n}" for n in range(1, 11)))
    _add(journal, "see 261221-10 and 1261221-1", "2026-12-22")
    assert "mentioned in:" not in _run(journal, "todo", "show", FIRST)


def test_deleted_entries_are_left_out(journal: Path) -> None:
    _add(journal, "TODO: ship")
    _add(journal, f"note on {FIRST}\nTODO: follow {FIRST}", "2026-12-22")
    _run(journal, "entry", "delete", "2")
    assert "mentioned in:" not in _run(journal, "todo", "show", FIRST)


def test_json_has_mentions(journal: Path) -> None:
    _add(journal, "TODO: ship")
    _add(journal, f"DONE[{FIRST}]: sent\x1b", "2026-12-22")
    data = json.loads(_run(journal, "todo", "show", FIRST, "--json"))
    origin, line = data["mentions"]
    assert origin["kind"] == "origin" and origin["entry_id"] == 1
    assert origin["text"] == f"TODO[{FIRST}]: ship"
    assert line["kind"] == "entry" and line["text"] == f"DONE[{FIRST}]: sent\x1b"


def test_show_escapes_control_characters(journal: Path) -> None:
    _add(journal, "TODO: ship\nred \x1b[31m")
    out = _run(journal, "todo", "show", FIRST)
    assert "\x1b" not in out and "\\x1b" in out
