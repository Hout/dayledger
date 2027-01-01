"""Control characters in stored or configured text must not reach the terminal."""

from __future__ import annotations

import contextlib
import io
import json
import re
from pathlib import Path

import pytest

from dayledger.cli import main
from dayledger.db import connect
from tests.conftest import invoke

EVIL = "\x1b[2J\x07\rover\x7f\x9b31m"
SAFE = "\\x1b[2J\\x07\\x0dover\\x7f\\x9b31m"
RAW = re.compile(r"[\x00-\x08\x0b-\x1f\x7f-\x9f]")


class TTY(io.StringIO):
    def isatty(self) -> bool:
        return True


@pytest.fixture
def evil(journal: Path, monkeypatch: pytest.MonkeyPatch) -> Path:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    code, _, err = invoke(
        "add",
        "--at",
        "2026-12-28T09:00:00+01:00",
        f"Entry {EVIL}\tcafé 🚌\nTODO: Task {EVIL}".replace("\rover", "over"),
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0, err
    # A planted database can hold anything, including a lone CR within a line.
    conn = connect(journal / "dayledger.db")
    conn.execute("UPDATE entries SET body = ?", (f"Entry {EVIL}\tcafé 🚌\r\nnext",))
    conn.execute("UPDATE todos SET text = ?", (f"Task {EVIL}",))
    conn.execute("UPDATE todo_events SET note = ?", (EVIL,))
    conn.execute("INSERT INTO entry_tags (entry_id, tag) VALUES (1, ?)", (EVIL,))
    conn.close()
    return journal


@pytest.mark.parametrize(
    "command",
    [
        ("list",),
        ("list", "--oneline"),
        ("search", "Entry"),
        ("tags",),
        ("todos",),
        ("todo", "find", "Task"),
        ("todo", "show", "261228-1"),
        ("todo", "history", "261228-1"),
        ("entry", "show", "1"),
    ],
)
def test_human_output_shows_control_characters(
    evil: Path, monkeypatch: pytest.MonkeyPatch, command: tuple[str, ...]
) -> None:
    code, out, err = invoke(*command, journal=evil, monkeypatch=monkeypatch)
    assert code == 0, err
    assert not RAW.search(out)
    # --oneline stops at the first line break, which includes a lone CR.
    assert (SAFE.split("\\x0d")[0] if "--oneline" in command else SAFE) in out


def test_newline_tab_and_unicode_survive(evil: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    _, out, _ = invoke("list", journal=evil, monkeypatch=monkeypatch)
    assert "\tcafé 🚌\nnext\n" in out


@pytest.mark.parametrize("command", [("list", "--json"), ("entry", "show", "1", "--json")])
def test_json_escapes_without_changing_data(
    evil: Path, monkeypatch: pytest.MonkeyPatch, command: tuple[str, ...]
) -> None:
    _, out, _ = invoke(*command, journal=evil, monkeypatch=monkeypatch)
    assert not RAW.search(out)
    data = json.loads(out)
    entry = data[0] if isinstance(data, list) else data
    assert entry["body"] == f"Entry {EVIL}\tcafé 🚌\r\nnext"


def test_export_is_exact_unless_on_a_terminal(
    evil: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    _, out, _ = invoke("export", journal=evil, monkeypatch=monkeypatch)
    assert EVIL in out
    target = tmp_path / "out.md"
    invoke("export", "--out", str(target), journal=evil, monkeypatch=monkeypatch)
    assert EVIL.encode() in target.read_bytes()

    terminal = TTY()
    with contextlib.redirect_stdout(terminal):
        assert main(["--dir", str(evil), "export"]) == 0
    assert SAFE in terminal.getvalue()
    assert not RAW.search(terminal.getvalue())


def test_configured_format_and_errors_are_cleaned(
    evil: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    (evil / "config.toml").write_text('[format]\ndate = "\\u001b%Y-%m-%d"\n', encoding="utf-8")
    _, out, _ = invoke("todos", journal=evil, monkeypatch=monkeypatch)
    assert "\\x1b2026-12-30" in out and not RAW.search(out)
    code, _, err = invoke("list", "--date", "bad\x1b]", journal=evil, monkeypatch=monkeypatch)
    assert code == 1
    assert not RAW.search(err)


INVISIBLE = [0x061C, 0x200B, 0x200E, 0x200F, 0x2028, 0x202E, 0x2060, 0x2066, 0x2069, 0xFEFF]


def test_invisible_characters_are_escaped(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    hidden = "".join(map(chr, INVISIBLE))
    joined = "\U0001f469\u200d\U0001f4bb a\u200cb"
    text = f"x{hidden}y {joined}"
    assert invoke("add", "plain", journal=journal, monkeypatch=monkeypatch)[0] == 0
    # Planted directly: 'add' already turns U+2028 into a newline.
    conn = connect(journal / "dayledger.db")
    conn.execute("UPDATE entries SET body = ?", (text,))
    conn.close()
    for command in (("list",), ("list", "--json")):
        _, out, _ = invoke(*command, journal=journal, monkeypatch=monkeypatch)
        assert not set(hidden) & set(out)
        assert all(f"\\u{code:04x}" in out for code in INVISIBLE)
        assert joined in out
    assert json.loads(out)[0]["body"] == text
    _, out, _ = invoke("export", journal=journal, monkeypatch=monkeypatch)
    assert text in out
