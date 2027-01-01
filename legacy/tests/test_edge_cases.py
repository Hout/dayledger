from __future__ import annotations

import contextlib
import io
import sys
from datetime import datetime
from pathlib import Path

import pytest

from dayledger.cli import main
from dayledger.db import connect
from tests.conftest import invoke


def run_main(args: list[str]) -> tuple[int, str, str]:
    out, err = io.StringIO(), io.StringIO()
    original_stdin = sys.stdin
    sys.stdin = io.StringIO("")
    try:
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            return main(args), out.getvalue(), err.getvalue()
    finally:
        sys.stdin = original_stdin


def test_journal_dir_env_and_new_db_warning(tmp_path: Path) -> None:
    data_dir = tmp_path / "custom"
    with pytest.MonkeyPatch.context() as mp:
        mp.setenv("TZ", "Europe/Amsterdam")
        mp.setenv("DAYLEDGER_DIR", str(data_dir))
        code, out, err = run_main(["add", "--at", "2026-12-28T09:00:00+01:00", "From env"])
        assert code == 0
        assert "note: creating new journal" in err
        assert (data_dir / "dayledger.db").is_file()
        code, out, err = run_main(["list"])
        assert code == 0 and "From env" in out
        assert err == ""


def test_parent_data_dir_is_not_used(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    repo = tmp_path / "repo"
    nested = repo / "a" / "b"
    nested.mkdir(parents=True)
    (repo / ".git").mkdir()
    (repo / "data").mkdir()
    monkeypatch.chdir(nested)
    code, _, err = run_main(["add", "--at", "2026-12-28T09:00:00+01:00", "Own journal"])
    assert code == 0 and "note: creating new journal" in err
    assert (nested / "data" / "dayledger.db").is_file()
    assert not (repo / "data" / "dayledger.db").exists()


def test_entry_tz_override_and_id_date(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    code, out, err = invoke(
        "add",
        "--tz",
        "Pacific/Auckland",
        "--at",
        "2026-12-28T09:00:00+13:00",
        "TODO: Task in NZ",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0, err
    assert "Pacific/Auckland" in out
    assert "[261228-1]" in out
    conn = connect(journal / "dayledger.db")
    entry = conn.execute("SELECT * FROM entries").fetchone()
    assert entry["tz"] == "Pacific/Auckland"
    assert entry["local_date"] == "2026-12-28"
    assert entry["created_at"] == "2026-12-27T20:00:00Z"
    conn.close()


def test_parse_configured_datetime_with_zone_suffix(
    journal: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    code, out, err = invoke(
        "add",
        "--at",
        "2026-12-28 09:15 Europe/Amsterdam",
        "Roundtrip",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0, err
    assert "2026-12-28 09:15 Europe/Amsterdam" in out


def test_empty_stdin_rejected(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    code, _, err = invoke("add", stdin="   \n\t", journal=journal, monkeypatch=monkeypatch)
    assert code == 1 and "required" in err


def test_text_edit_updates_tags_and_history_note(
    journal: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    invoke(
        "add",
        "--at",
        "2026-12-28T09:00:00+01:00",
        "TODO: Fix #old",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    code, _, err = invoke(
        "todo",
        "edit",
        "261228-1",
        "--text",
        "Fix #new #OLD",
        "--note",
        "reworded",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0, err
    conn = connect(journal / "dayledger.db")
    tags = [row[0] for row in conn.execute("SELECT tag FROM todo_tags ORDER BY tag")]
    assert tags == ["new", "old"]
    conn.close()
    code, out, _ = invoke("todo", "history", "261228-1", journal=journal, monkeypatch=monkeypatch)
    assert "text" in out and "(reworded)" in out


@pytest.mark.usefixtures("due_defaults")
def test_due_auto_history_note(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    invoke(
        "add",
        "--at",
        "2026-12-28T09:00:00+01:00",
        "TODO: Recompute #x",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    invoke(
        "todo",
        "edit",
        "261228-1",
        "--due",
        "none",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    code, _, _ = invoke(
        "todo", "edit", "261228-1", "--due", "auto", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 0
    code, out, _ = invoke("todo", "history", "261228-1", journal=journal, monkeypatch=monkeypatch)
    assert "(auto)" in out


def test_dst_day_range_filter(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    journal.mkdir()
    (journal / "config.toml").write_text(
        '[format]\ntimezone = "Europe/Amsterdam"\n', encoding="utf-8"
    )
    for at, label in (
        ("2026-03-28T23:30:00+01:00", "before"),
        ("2026-03-29T12:00:00+02:00", "during"),
        ("2026-03-30T00:30:00+02:00", "after"),
    ):
        code, _, err = invoke("add", "--at", at, label, journal=journal, monkeypatch=monkeypatch)
        assert code == 0, err
    code, out, _ = invoke(
        "list",
        "--from",
        "2026-03-29",
        "--to",
        "2026-03-29",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0 and "during" in out and "before" not in out and "after" not in out


def test_default_backup_force_and_unicode_export(
    journal: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    invoke(
        "add",
        "--at",
        "2026-12-28T09:00:00+01:00",
        "Café ☕\nTODO: Boek | tandarts #zorg",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    code, out, _ = invoke("export", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and "Café ☕" in out and "Boek \\| tandarts" in out

    class FixedDatetime:
        @staticmethod
        def now(tz):
            return datetime(2026, 12, 28, 9, 0, tzinfo=tz)

    monkeypatch.setattr("dayledger.cli.datetime", FixedDatetime)
    code, _, _ = invoke("backup", journal=journal, monkeypatch=monkeypatch)
    assert code == 0
    code, _, err = invoke("backup", journal=journal, monkeypatch=monkeypatch)
    assert code == 1 and "exists" in err
    code, _, _ = invoke("backup", "--force", journal=journal, monkeypatch=monkeypatch)
    assert code == 0
    assert len(list((journal / "backups").glob("*.db"))) == 1


@pytest.mark.usefixtures("due_defaults")
def test_export_escapes_multiline_todo_text(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    invoke(
        "add",
        "--at",
        "2026-12-28T09:00:00+01:00",
        "TODO: First line",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    # Multiline text is rejected on input, but older databases may contain it.
    conn = connect(journal / "dayledger.db")
    conn.execute("UPDATE todos SET text = ?", ("Line one\nLine two | pipe",))
    conn.close()
    code, out, err = invoke("export", journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err
    assert "| 261228-1 | open | 2026-12-30 | - | normal | Line one\\nLine two \\| pipe |" in out


@pytest.mark.parametrize("text", ["one\ntwo", "one\r\ntwo", "one\u2028two"])
def test_multiline_todo_text_rejected(
    journal: Path, monkeypatch: pytest.MonkeyPatch, text: str
) -> None:
    add = ("add", "--at", "2026-12-28T09:00:00+01:00", "--tz", "Europe/Amsterdam", "TODO: one")
    code, _, err = invoke(*add, journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err
    code, _, err = invoke(
        "todo", "edit", "261228-1", "--text", text, journal=journal, monkeypatch=monkeypatch
    )
    assert code == 1 and "single line" in err
    code, out, _ = invoke("todo", "show", "261228-1", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and "text:     one\n" in out
