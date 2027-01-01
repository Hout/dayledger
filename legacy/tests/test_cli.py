from __future__ import annotations

import io
import sqlite3
import sys
from contextlib import closing
from pathlib import Path

import pytest

from dayledger.cli import main
from dayledger.db import connect
from tests.conftest import invoke


@pytest.mark.usefixtures("due_defaults")
def test_add_and_query(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    code, out, _ = invoke(
        "add",
        "--at",
        "2026-12-28T09:15:00+01:00",
        "Took the #Bus to work.\nTODO: Call the garage about the #car",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0
    assert "2026-12-28 09:15 Europe/Amsterdam" in out
    assert "[261228-1] Call the garage about the #car  due 2026-12-30  normal  open" in out

    conn = connect(journal / "dayledger.db")
    entry = conn.execute("SELECT * FROM entries").fetchone()
    todo = conn.execute("SELECT * FROM todos").fetchone()
    event = conn.execute("SELECT * FROM todo_events").fetchone()
    assert entry["created_at"] == "2026-12-28T08:15:00Z"
    assert entry["tz"] == "Europe/Amsterdam"
    assert entry["local_date"] == "2026-12-28"
    assert "TODO[261228-1]: Call the garage about the #car" in entry["body"]
    assert todo["due"] == "2026-12-30"
    assert todo["status"] == "open"
    assert "status=open due=2026-12-30 priority=normal" in event["new_value"]
    assert conn.execute("SELECT tag FROM entry_tags").fetchall()[0][0] == "bus"
    conn.close()

    code, out, _ = invoke(
        "list", "--date", "2026-12-28", "--tag", "bus", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 0 and "Took the #Bus" in out
    code, out, _ = invoke("list", "--date", "2026-12-27", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and out == ""
    code, out, _ = invoke("search", "garage", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and "TODO[261228-1]" in out
    code, out, _ = invoke("tags", journal=journal, monkeypatch=monkeypatch)
    assert "bus" in out and "car" in out


def test_stdin_and_error_cases(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    code, out, _ = invoke(
        "add",
        "--at",
        "2026-12-28T09:15:00",
        stdin="From stdin\nTODO: Buy milk",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0 and "[261228-1] Buy milk" in out
    code, out, _ = invoke("list", journal=journal, monkeypatch=monkeypatch)
    assert "From stdin" in out

    code, _, err = invoke("add", "   ", journal=journal, monkeypatch=monkeypatch)
    assert code == 1 and "required" in err


def test_custom_date_format_and_config_change(
    journal: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    journal.mkdir()
    (journal / "config.toml").write_text(
        '[format]\ndate = "%d-%m-%Y"\ndatetime = "%d-%m-%Y %H:%M"\ntimezone = "Europe/Amsterdam"\n'
        "[todos]\ndefault_due_working_days = 2\n",
        encoding="utf-8",
    )
    code, out, _ = invoke(
        "add",
        "--at",
        "2026-12-25T10:00:00+01:00",
        "Holiday #train\nTODO: Visit family",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0
    assert "25-12-2026 10:00 Europe/Amsterdam" in out
    assert "due 30-12-2026" in out  # two workdays after today

    code, out, _ = invoke("list", "--date", "25-12-2026", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and "Holiday #train" in out
    code, out, _ = invoke(
        "list",
        "--from",
        "24-12-2026",
        "--to",
        "26-12-2026",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0 and "Holiday #train" in out

    # Change config to another format and zone; old entries remain readable.
    (journal / "config.toml").write_text(
        '[format]\ndate = "%Y/%m/%d"\ndatetime = "%Y/%m/%d %H:%M"\ntimezone = "UTC"\n',
        encoding="utf-8",
    )
    code, out, _ = invoke("list", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and "2026/12/25 09:00 UTC" in out


@pytest.mark.usefixtures("due_defaults")
def test_todo_edit_history_and_find(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    invoke(
        "add",
        "--at",
        "2026-12-28T09:15:00+01:00",
        "TODO: Call the garage #car",
        journal=journal,
        monkeypatch=monkeypatch,
    )

    code, out, _ = invoke("todo", "find", "garage", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and "[261228-1]" in out
    code, out, _ = invoke("todo", "show", "261228-1", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and "status:   open" in out

    code, _, _ = invoke(
        "todo",
        "edit",
        "261228-1",
        "--status",
        "done",
        "--priority",
        "high",
        "--due",
        "2027-01-02",
        "--note",
        "Called",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0
    code, out, _ = invoke(
        "todo",
        "edit",
        "261228-1",
        "--text",
        "Call the garage #car #phone",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0
    code, out, _ = invoke("todo", "history", "261228-1", journal=journal, monkeypatch=monkeypatch)
    assert code == 0
    assert "created" in out and "status" in out and "priority" in out and "due" in out
    assert "(Called)" in out and "text" in out

    code, out, _ = invoke(
        "todos",
        "--status",
        "done",
        "--priority",
        "high",
        "--tag",
        "phone",
        "--due-before",
        "2027-01-03",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0 and "[261228-1]" in out
    code, out, _ = invoke("todos", "--overdue", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and out == ""

    code, _, _ = invoke(
        "todo", "edit", "261228-1", "--due", "auto", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 0
    conn = connect(journal / "dayledger.db")
    assert conn.execute("SELECT due FROM todos WHERE id = '261228-1'").fetchone()[0] == "2026-12-30"
    conn.close()
    code, _, _ = invoke(
        "todo", "edit", "261228-1", "--due", "none", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 0
    code, out, _ = invoke("todos", "--no-due", journal=journal, monkeypatch=monkeypatch)
    assert "[261228-1]" in out


def test_explicit_ids_prefix_ambiguity_and_collisions(
    journal: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    code, out, err = invoke(
        "add",
        "--at",
        "2026-12-28T09:15:00+01:00",
        "TODO[261228-9]: Explicit",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0 and "[261228-9] Explicit" in out
    code, _, err = invoke(
        "add",
        "--at",
        "2026-12-28T09:16:00+01:00",
        "TODO[261228-9]: Duplicate",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 1 and "already exists" in err
    code, _, err = invoke(
        "add",
        "--at",
        "2026-12-28T09:17:00+01:00",
        "TODO[261229-1]: Wrong date",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 1 and "does not match" in err

    # Auto allocation skips the reserved 9 and continues at 10.
    code, out, _ = invoke(
        "add",
        "--at",
        "2026-12-28T09:18:00+01:00",
        "TODO: Auto ten",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0 and "[261228-10]" in out

    # Exact ID wins over longer prefix; ambiguous prefix reports error.
    code, out, _ = invoke("todo", "show", "261228-1", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and "Auto ten" in out
    code, _, err = invoke("todo", "show", "261228-", journal=journal, monkeypatch=monkeypatch)
    assert code == 2 and "Ambiguous" in err
    code, _, err = invoke("todo", "show", "991231-1", journal=journal, monkeypatch=monkeypatch)
    assert code == 2 and "No todo" in err


@pytest.mark.parametrize(
    "command",
    [("show",), ("history",), ("edit", "--status", "done")],
    ids=["show", "history", "edit"],
)
def test_deleted_exact_id_does_not_resolve_as_prefix(
    journal: Path, command: tuple[str, ...]
) -> None:
    at = "2026-12-28T09:00:00Z"
    invoke("add", "--at", at, "TODO: First", journal=journal)
    invoke("add", "--at", at, "TODO[261228-10]: Tenth", journal=journal)
    invoke("entry", "delete", "1", journal=journal)

    sub, *options = command
    code, out, err = invoke("todo", sub, "261228-1", *options, journal=journal)
    assert code == 2 and "No todo" in err
    assert out == ""
    code, out, _ = invoke("todo", "show", "261228-10", journal=journal)
    assert code == 0 and "status:   open" in out


def test_working_days_config(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    journal.mkdir()
    (journal / "config.toml").write_text(
        '[todos]\ndefault_due_working_days = 2\nworking_days = ["sat", "sun"]\n',
        encoding="utf-8",
    )
    code, out, _ = invoke(
        "add",
        "--at",
        "2026-12-28T09:00:00Z",
        "TODO: Weekend task",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0 and "due 2027-01-03" in out


def test_dst_at_and_timezone_change(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    journal.mkdir()
    (journal / "config.toml").write_text(
        '[format]\ntimezone = "Europe/Amsterdam"\n', encoding="utf-8"
    )
    code, _, err = invoke(
        "add", "--at", "2026-03-29 02:30", "Gap", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 1 and "Nonexistent local time" in err
    code, out, _ = invoke(
        "add", "--at", "2026-10-25 02:30", "Fold", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 0 and "2026-10-25 02:30 Europe/Amsterdam" in out
    conn = connect(journal / "dayledger.db")
    assert conn.execute("SELECT created_at FROM entries").fetchone()[0] == "2026-10-25T00:30:00Z"
    conn.close()


@pytest.mark.usefixtures("due_defaults")
def test_export_and_backup(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    invoke(
        "add",
        "--at",
        "2026-12-28T09:15:00+01:00",
        "Note #bus\nTODO: Ride | bus",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    code, out, _ = invoke("export", journal=journal, monkeypatch=monkeypatch)
    assert code == 0
    assert "# 2026-12-28" in out
    assert "TODO[261228-1]: Ride | bus" in out
    assert "| 261228-1 | open | 2026-12-30 | - | normal | Ride \\| bus |" in out

    out_path = journal / "backup.md"
    code, _, _ = invoke("export", "--out", str(out_path), journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and "Ride" in out_path.read_text(encoding="utf-8")

    target = journal / "backups" / "copy.db"
    code, out, _ = invoke("backup", str(target), journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and str(target) in out
    code, _, err = invoke("backup", str(target), journal=journal, monkeypatch=monkeypatch)
    assert code == 1 and "exists" in err
    code, _, _ = invoke("backup", str(target), "--force", journal=journal, monkeypatch=monkeypatch)
    assert code == 0
    with closing(sqlite3.connect(target)) as restored:
        assert restored.execute("PRAGMA integrity_check").fetchone()[0] == "ok"
        assert restored.execute("SELECT COUNT(*) FROM todos").fetchone()[0] == 1


def test_schema_version_mismatch(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    invoke(
        "add",
        "--at",
        "2026-12-28T09:15:00+01:00",
        "First",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    conn = connect(journal / "dayledger.db")
    conn.execute("PRAGMA user_version = 99")
    conn.close()
    code, _, err = invoke("list", journal=journal, monkeypatch=monkeypatch)
    assert code == 3 and "newer than supported" in err


@pytest.mark.parametrize("source", [("Arg text",), ("--text", "Arg text")], ids=["arg", "opt"])
def test_add_leaves_stdin_unread_when_text_given(
    journal: Path, monkeypatch: pytest.MonkeyPatch, source: tuple[str, ...]
) -> None:
    stdin = io.StringIO("next line\n")
    monkeypatch.setattr(sys, "stdin", stdin)
    assert main(["--dir", str(journal), "add", *source]) == 0
    assert stdin.read() == "next line\n"


def test_new_journal_is_ignored_by_git(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    assert invoke("add", "private", journal=journal, monkeypatch=monkeypatch)[0] == 0
    assert (journal / ".gitignore").read_text(encoding="utf-8") == "*\n"


def test_existing_journal_gets_no_gitignore(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    journal.mkdir()
    assert invoke("add", "private", journal=journal, monkeypatch=monkeypatch)[0] == 0
    assert not (journal / ".gitignore").exists()
