"""Expected failures must produce a clean message and the documented exit code."""

from __future__ import annotations

import contextlib
import io
import sqlite3
import sys
from pathlib import Path

import pytest

from dayledger.cli import main
from dayledger.db import connect
from dayledger.errors import DatabaseError
from tests.conftest import invoke


def test_corrupt_database(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    journal.mkdir()
    (journal / "dayledger.db").write_bytes(b"not a database " * 600)
    code, _, err = invoke("list", journal=journal, monkeypatch=monkeypatch)
    assert code == 3 and "error:" in err and "not a database" in err


def test_failed_connect_closes_connection(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    path = tmp_path / "dayledger.db"
    path.write_bytes(b"not a database " * 600)
    opened: list[sqlite3.Connection] = []
    real_connect = sqlite3.connect

    def spy(*args, **kwargs) -> sqlite3.Connection:
        opened.append(real_connect(*args, **kwargs))
        return opened[-1]

    monkeypatch.setattr(sqlite3, "connect", spy)
    with pytest.raises((DatabaseError, sqlite3.DatabaseError)):
        connect(path)
    with pytest.raises(sqlite3.ProgrammingError, match="closed"):
        opened[0].execute("SELECT 1")


def test_backup_onto_non_database(
    journal: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    target = tmp_path / "notes.txt"
    target.write_text("keep me, not a database " * 100, encoding="utf-8")
    before = target.read_bytes()
    code, _, err = invoke(
        "backup", str(target), "--force", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 3 and "Backup failed" in err
    assert target.read_bytes() == before


@pytest.mark.parametrize("command", [("backup",), ("export", "--out")], ids=["backup", "export"])
def test_unwritable_target(
    journal: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, command: tuple[str, ...]
) -> None:
    blocker = tmp_path / "file"
    blocker.write_text("", encoding="utf-8")
    code, _, err = invoke(*command, str(blocker / "out"), journal=journal, monkeypatch=monkeypatch)
    assert code == 1 and "Cannot write" in err


@pytest.mark.parametrize("action", ["show", "delete", "restore"])
def test_huge_entry_id(journal: Path, monkeypatch: pytest.MonkeyPatch, action: str) -> None:
    code, _, err = invoke(
        "entry", action, "99999999999999999999", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 2 and "No entry" in err


@pytest.mark.parametrize(
    "command",
    [("list",), ("search", "x"), ("entry", "deleted")],
    ids=["list", "search", "deleted"],
)
def test_huge_limit(
    journal: Path, monkeypatch: pytest.MonkeyPatch, command: tuple[str, ...]
) -> None:
    code, _, err = invoke(
        *command, "--limit", "99999999999999999999", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 0, err


@pytest.mark.parametrize("parts", [("file",), ("file", "sub")], ids=["is-file", "below-file"])
def test_unusable_journal_dir(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch, parts: tuple[str, ...]
) -> None:
    (tmp_path / "file").write_text("", encoding="utf-8")
    code, _, err = invoke("list", journal=tmp_path.joinpath(*parts), monkeypatch=monkeypatch)
    assert code == 1 and "Cannot create journal directory" in err


def test_unopenable_database(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    (journal / "dayledger.db").mkdir(parents=True)
    code, _, err = invoke("list", journal=journal, monkeypatch=monkeypatch)
    assert code == 3 and "error:" in err


def test_due_date_past_date_range(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    add = ("add", "--at", "9999-12-31 10:00")
    code, _, err = invoke(*add, "TODO: x", journal=journal, monkeypatch=monkeypatch)
    assert code == 1
    assert "due date" in err.lower()
    code, out, _ = invoke("list", journal=journal, monkeypatch=monkeypatch)
    assert out == ""

    code, _, err = invoke(*add, "no todos", journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err


@pytest.mark.parametrize(
    "at",
    ["0001-01-01 00:00", "0001-01-01T00:00:00+14:00", "9999-12-31T23:00:00-12:00"],
)
@pytest.mark.parametrize("command", [("add", "new"), ("entry", "edit", "1")])
def test_at_outside_date_range(
    journal: Path, monkeypatch: pytest.MonkeyPatch, command: tuple[str, ...], at: str
) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    invoke("add", "first", journal=journal, monkeypatch=monkeypatch)
    code, _, err = invoke(*command, "--at", at, journal=journal, monkeypatch=monkeypatch)
    assert code == 1
    assert "out of range" in err


@pytest.mark.parametrize("at", ["0001-01-01T23:59:59Z", "9999-12-31T09:00:01Z"])
def test_at_too_close_to_date_limits(
    journal: Path, monkeypatch: pytest.MonkeyPatch, at: str
) -> None:
    monkeypatch.setenv("TZ", "UTC")
    code, _, err = invoke("add", "--at", at, "x", journal=journal, monkeypatch=monkeypatch)
    assert code == 1
    assert "out of range" in err


@pytest.mark.parametrize("at", ["0001-01-02T00:00:00Z", "9999-12-31T09:00:00Z"])
@pytest.mark.parametrize("zone", ["Pacific/Kiritimati", "Asia/Manila"])
def test_at_date_limits_display_in_any_zone(
    journal: Path, monkeypatch: pytest.MonkeyPatch, at: str, zone: str
) -> None:
    monkeypatch.setenv("TZ", "UTC")
    code, _, err = invoke("add", "--at", at, "x", journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err
    monkeypatch.setenv("TZ", zone)
    for command in (("list",), ("entry", "show", "1"), ("export",)):
        code, _, err = invoke(*command, journal=journal, monkeypatch=monkeypatch)
        assert code == 0, err


def _fails_cleanly(
    command: tuple[str, ...], message: str, journal: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    code, _, err = invoke(*command, journal=journal, monkeypatch=monkeypatch)
    assert code == 1 and err.splitlines()[-1].startswith("error: ") and message in err


def test_non_utf8_config(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    journal.mkdir()
    (journal / "config.toml").write_bytes(b'a = "\xe9"')
    _fails_cleanly(("list",), "Cannot read config", journal, monkeypatch)


@pytest.mark.parametrize(
    "command",
    [("add", "bad \udcff"), ("search", "\udcff"), ("todo", "find", "\udcff")],
    ids=["add", "search", "find"],
)
def test_non_utf8_argument(
    journal: Path, monkeypatch: pytest.MonkeyPatch, command: tuple[str, ...]
) -> None:
    _fails_cleanly(command, "not valid UTF-8", journal, monkeypatch)


@pytest.mark.parametrize("errors", ["strict", "surrogateescape"])
def test_non_utf8_stdin(journal: Path, monkeypatch: pytest.MonkeyPatch, errors: str) -> None:
    stdin = io.TextIOWrapper(io.BytesIO(b"caf\xe9"), encoding="utf-8", errors=errors)
    monkeypatch.setattr(sys, "stdin", stdin)
    err = io.StringIO()
    with contextlib.redirect_stderr(err):
        code = main(["--dir", str(journal), "add", "--text", "-"])
    assert code == 1 and "Stdin is not valid UTF-8" in err.getvalue()


@pytest.mark.parametrize(
    ("editor", "message"),
    [("vi 'x", "Invalid editor command"), ("{tmp}/plain", "Cannot run editor")],
    ids=["quoting", "not-executable"],
)
def test_unusable_editor(
    journal: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, editor: str, message: str
) -> None:
    (tmp_path / "plain").write_text("", encoding="utf-8")
    monkeypatch.delenv("VISUAL", raising=False)
    monkeypatch.setenv("EDITOR", editor.format(tmp=tmp_path))
    _fails_cleanly(("add", "-e"), message, journal, monkeypatch)
