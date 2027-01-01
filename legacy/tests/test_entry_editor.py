from __future__ import annotations

import tempfile
from collections.abc import Callable
from pathlib import Path

import pytest

from dayledger.db import connect
from tests.conftest import invoke

BODY = "Before\n- TODO: Order batteries plan:none\nAfter"
STORED = "Before\n- TODO[261228-1]: Order batteries\nAfter"


@pytest.fixture
def entry(journal: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Path:
    monkeypatch.setattr(tempfile, "tempdir", str(tmp_path))
    code, _, err = invoke(
        "add", "--at", "2026-12-28T09:15:00+01:00", BODY, journal=journal, monkeypatch=monkeypatch
    )
    assert code == 0, err
    return journal


def _edit(
    journal: Path, monkeypatch: pytest.MonkeyPatch, change: Callable[[str], str]
) -> tuple[int, str, str, str]:
    seen: list[str] = []

    def fake_editor(initial: str = "") -> str:
        seen.append(initial)
        return change(initial)

    monkeypatch.setattr("dayledger.cli.edit_text_in_editor", fake_editor)
    code, out, err = invoke(
        "entry", "edit", "1", "--editor", journal=journal, monkeypatch=monkeypatch
    )
    return code, out, err, seen[0]


def _rows(journal: Path, query: str) -> list[tuple[object, ...]]:
    conn = connect(journal / "dayledger.db")
    try:
        return [tuple(row) for row in conn.execute(query)]
    finally:
        conn.close()


def _body(journal: Path) -> str:
    conn = connect(journal / "dayledger.db")
    try:
        return conn.execute("SELECT body FROM entries WHERE id = 1").fetchone()[0]
    finally:
        conn.close()


def test_editor_shows_todo_in_place_and_unchanged_save_is_noop(
    entry: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    code, out, err, initial = _edit(entry, monkeypatch, lambda text: text)
    assert code == 0, err
    assert initial == STORED + "\n"
    assert "no changes" in out
    assert _body(entry) == STORED


def test_editor_shows_current_todo_text(entry: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    code, _, err = invoke(
        "todo", "edit", "261228-1", "--text", "Buy AA", journal=entry, monkeypatch=monkeypatch
    )
    assert code == 0, err
    code, _, err, initial = _edit(entry, monkeypatch, lambda text: text)
    assert code == 0, err
    assert "- TODO[261228-1]: Buy AA" in initial
    assert "- TODO[261228-1]: Buy AA" in _body(entry)


def test_editor_keeps_todo_position(entry: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    code, _, err, _ = _edit(entry, monkeypatch, lambda text: text.replace("After", "Later #home"))
    assert code == 0, err
    assert _body(entry) == STORED.replace("After", "Later #home")


@pytest.mark.parametrize(
    ("change", "message"),
    [
        (lambda t: t.replace("- TODO[261228-1]: Order batteries\n", ""), "261228-1 is missing"),
        (lambda t: t.replace("Order batteries", ""), "261228-1 is missing"),
        (lambda t: t.replace("TODO[261228-1]", "TODO[261228-1"), "261228-1 is missing"),
        (lambda t: t + "TODO[261228-1]: Order batteries\n", "Line 4: duplicate todo ID"),
        (lambda t: t + "TODO[261228-9]: Stranger\n", "Line 4: todo 261228-9 is not"),
        (lambda t: t + "TODO: Bad due:never\n", "never"),
        (lambda t: "  \n", "cannot be empty"),
    ],
    ids=["removed", "blanked", "damaged", "duplicated", "unknown", "token", "emptied"],
)
def test_editor_rejects_and_keeps_text(
    entry: Path, monkeypatch: pytest.MonkeyPatch, change: Callable[[str], str], message: str
) -> None:
    code, _, err, initial = _edit(entry, monkeypatch, change)
    assert code == 1
    assert message in err
    saved = Path(err.strip().split("your text was saved to ")[1])
    assert saved.read_text(encoding="utf-8") == change(initial)
    assert _body(entry) == STORED
    assert _rows(entry, "SELECT id, text FROM todos") == [("261228-1", "Order batteries")]
    assert len(_rows(entry, "SELECT id FROM todo_events")) == 1


def test_editor_adds_todo(entry: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    code, out, err, _ = _edit(
        entry, monkeypatch, lambda t: t + "* TODO: Book MOT #car due:2027-01-08 prio:high\n"
    )
    assert code == 0, err
    assert "[261228-2] Book MOT #car" in out
    assert _body(entry) == STORED + "\n* TODO[261228-2]: Book MOT #car"
    assert _rows(entry, "SELECT ordinal, text, due, priority FROM todos ORDER BY id")[1] == (
        2,
        "Book MOT #car",
        "2027-01-08",
        "high",
    )
    assert _rows(entry, "SELECT tag FROM todo_tags") == [("car",)]
    assert _rows(entry, "SELECT tag FROM entry_tags") == [("car",)]
    assert _rows(entry, "SELECT action FROM todo_events WHERE todo_id = '261228-2'") == [
        ("created",)
    ]


def test_editor_changes_todo_text_and_fields(entry: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    code, _, err, _ = _edit(
        entry, monkeypatch, lambda t: t.replace("Order batteries", "Order AA due:2027-01-08")
    )
    assert code == 0, err
    assert _body(entry) == STORED.replace("Order batteries", "Order AA")
    assert _rows(entry, "SELECT text, due FROM todos") == [("Order AA", "2027-01-08")]
    actions = _rows(entry, "SELECT action FROM todo_events ORDER BY id")
    assert actions == [("created",), ("text",), ("due",)]


def test_editor_adds_field_to_unchanged_todo(entry: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    code, _, err, _ = _edit(
        entry, monkeypatch, lambda t: t.replace("batteries", "batteries prio:high")
    )
    assert code == 0, err
    assert _body(entry) == STORED
    assert _rows(entry, "SELECT priority FROM todos") == [("high",)]


def test_editor_keeps_literal_tokens(entry: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    code, _, err = invoke(
        "todo",
        "edit",
        "261228-1",
        "--text",
        "Explain due:x",
        journal=entry,
        monkeypatch=monkeypatch,
    )
    assert code == 0, err
    code, _, err, _ = _edit(entry, monkeypatch, lambda t: t.replace("Explain", "Document"))
    assert code == 0, err
    assert _rows(entry, "SELECT text, due FROM todos") == [("Document due:x", None)]


def test_editor_relinks_todo_that_lost_its_id(entry: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    code, _, err, _ = _edit(entry, monkeypatch, lambda t: t.replace("TODO[261228-1]", "TODO"))
    assert code == 0, err
    assert _body(entry) == STORED
    assert _rows(entry, "SELECT id FROM todos") == [("261228-1",)]


@pytest.mark.parametrize(("keyword", "status"), [("DONE", "done"), ("CANCELLED", "cancelled")])
def test_editor_replaces_todo_line_with_closing_line(
    entry: Path, monkeypatch: pytest.MonkeyPatch, keyword: str, status: str
) -> None:
    line = "- TODO[261228-1]: Order batteries"
    code, _, err, _ = _edit(entry, monkeypatch, lambda t: t.replace(line, f"{keyword}[261228-1]"))
    assert code == 0, err
    assert _rows(entry, "SELECT status FROM todos") == [(status,)]
    code, _, err, _ = _edit(entry, monkeypatch, lambda t: t + "More\n")
    assert code == 0, err


def test_editor_handles_legacy_multiline_todo_text(
    entry: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    conn = connect(entry / "dayledger.db")
    conn.execute("UPDATE todos SET text = ?", ("one\ntwo",))
    conn.close()
    code, _, err, initial = _edit(entry, monkeypatch, lambda text: text)
    assert code == 0, err
    assert initial == "Before\n- TODO[261228-1]: one two\nAfter\n"
    assert _body(entry) == initial.removesuffix("\n")
    code, _, err = invoke(
        "entry", "edit", "1", "--text", "Prose", journal=entry, monkeypatch=monkeypatch
    )
    assert code == 0, err
    assert _body(entry) == "Prose\nTODO[261228-1]: one two"


@pytest.mark.parametrize("bad", [("--at", "garbage"), ("--tz", "Nope/Zone")], ids=["at", "tz"])
def test_add_editor_validates_options_before_opening(
    entry: Path, monkeypatch: pytest.MonkeyPatch, bad: tuple[str, str]
) -> None:
    def unexpected(initial: str = "") -> str:
        raise AssertionError("editor opened")

    monkeypatch.setattr("dayledger.cli.edit_text_in_editor", unexpected)
    code, _, err = invoke("add", "--editor", *bad, journal=entry, monkeypatch=monkeypatch)
    assert code == 1 and bad[1] in err


def test_add_editor_keeps_rejected_text(entry: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    text = "Long prose\nTODO[261228-1]: Taken\n"
    monkeypatch.setattr("dayledger.cli.edit_text_in_editor", lambda: text)
    code, _, err = invoke(
        "add",
        "--editor",
        "--at",
        "2026-12-28T10:00:00+01:00",
        "--tz",
        "Europe/Amsterdam",
        journal=entry,
        monkeypatch=monkeypatch,
    )
    assert code == 1 and "already exists" in err
    saved = Path(err.strip().split("your text was saved to ")[1])
    assert saved.read_text(encoding="utf-8") == text


@pytest.mark.parametrize(
    ("command", "expected"),
    [
        (("entry", "edit", "1", "--text", "Other"), "Other\nTODO[261228-1]: Order batteries"),
        (("todo", "edit", "261228-1", "--text", "AA"), "Before\n- TODO[261228-1]: AA\nAfter"),
    ],
    ids=["prose", "todo"],
)
def test_editor_rejects_concurrent_change(
    entry: Path, monkeypatch: pytest.MonkeyPatch, command: tuple[str, ...], expected: str
) -> None:
    def change(text: str) -> str:
        code, _, err = invoke(*command, journal=entry, monkeypatch=monkeypatch)
        assert code == 0, err
        return text + "Mine\n"

    code, _, err, initial = _edit(entry, monkeypatch, change)
    assert code == 1 and "changed while the editor was open" in err
    saved = Path(err.strip().split("your text was saved to ")[1])
    assert saved.read_text(encoding="utf-8") == initial + "Mine\n"
    assert _body(entry) == expected


@pytest.mark.parametrize("command", [("add", "-e"), ("entry", "edit", "1", "-e")])
def test_non_utf8_editor_text_is_kept(
    entry: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, command: tuple[str, ...]
) -> None:
    script = tmp_path / "editor.sh"
    script.write_text("#!/bin/sh\nprintf 'caf\\351' > \"$1\"\n", encoding="utf-8")
    script.chmod(0o700)
    monkeypatch.delenv("VISUAL", raising=False)
    monkeypatch.setenv("EDITOR", str(script))
    code, _, err = invoke(*command, journal=entry, monkeypatch=monkeypatch)
    assert code == 1 and "not valid UTF-8" in err
    saved = Path(err.strip().split("your text was kept in ")[1])
    assert saved.read_bytes() == b"caf\xe9"
    assert _body(entry) == STORED
