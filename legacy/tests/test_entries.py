from __future__ import annotations

import sqlite3
from contextlib import closing
from pathlib import Path

import pytest

from dayledger.db import connect
from tests.conftest import invoke


def test_entry_show_edit_text_preserves_todos(
    journal: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    code, out, err = invoke(
        "add",
        "--at",
        "2026-12-28T09:15:00+01:00",
        "Took the #bus.\nTODO: Call the garage #car",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0, err
    assert out.startswith("#1 2026-12-28 09:15 Europe/Amsterdam")

    code, out, _ = invoke("entry", "show", "1", journal=journal, monkeypatch=monkeypatch)
    assert code == 0
    assert "Took the #bus." in out and "[261228-1]" in out

    code, _, err = invoke(
        "todo",
        "edit",
        "261228-1",
        "--text",
        "Call the garage about the #car",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0, err

    code, out, err = invoke(
        "entry", "edit", "1", "--text", "Took the #train.", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 0, err
    assert "#1 updated" in out

    conn = connect(journal / "dayledger.db")
    body = conn.execute("SELECT body FROM entries WHERE id = 1").fetchone()[0]
    assert body == "Took the #train.\nTODO[261228-1]: Call the garage about the #car"
    entry_tags = [r[0] for r in conn.execute("SELECT tag FROM entry_tags ORDER BY tag")]
    assert entry_tags == ["car", "train"]
    assert [r[0] for r in conn.execute("SELECT tag FROM todo_tags ORDER BY tag")] == ["car"]
    assert conn.execute("SELECT text FROM todos WHERE id = '261228-1'").fetchone()[0] == (
        "Call the garage about the #car"
    )
    conn.close()

    code, out, _ = invoke(
        "entry", "edit", "1", "--text", "Took the #train.", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 0 and "no changes" in out

    code, _, err = invoke(
        "entry", "edit", "1", "--text", "TODO: New task", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 1 and "TODO lines" in err

    code, _, err = invoke(
        "entry", "edit", "1", "--text", "   ", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 1 and "required" in err

    code, _, err = invoke("entry", "edit", "1", journal=journal, monkeypatch=monkeypatch)
    assert code == 1 and "Give" in err

    code, out, err = invoke(
        "entry",
        "edit",
        "1",
        "--text",
        "-",
        stdin="Edited via stdin\n",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0, err
    assert "#1 updated" in out
    conn = connect(journal / "dayledger.db")
    body = conn.execute("SELECT body FROM entries WHERE id = 1").fetchone()[0]
    assert "Edited via stdin" in body and "TODO[261228-1]:" in body
    conn.close()


def test_entry_edit_at_tz_and_date_guard(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    journal.mkdir()
    (journal / "config.toml").write_text(
        '[format]\ntimezone = "Europe/Amsterdam"\n', encoding="utf-8"
    )
    code, _, err = invoke(
        "add",
        "--at",
        "2026-12-28T09:15:00+01:00",
        "Plain #a",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0, err

    code, _, err = invoke(
        "entry", "edit", "1", "--at", "2026-12-28 10:30", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 0, err
    conn = connect(journal / "dayledger.db")
    assert conn.execute("SELECT created_at FROM entries WHERE id = 1").fetchone()[0] == (
        "2026-12-28T09:30:00Z"
    )
    conn.close()

    code, _, err = invoke(
        "entry", "edit", "1", "--tz", "UTC", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 0, err
    conn = connect(journal / "dayledger.db")
    assert conn.execute("SELECT tz, created_at FROM entries WHERE id = 1").fetchone()[:] == (
        "UTC",
        "2026-12-28T09:30:00Z",
    )
    conn.close()

    code, _, err = invoke(
        "add",
        "--at",
        "2026-12-28T09:15:00+01:00",
        "TODO: Has task",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0, err
    code, _, err = invoke(
        "entry", "edit", "2", "--at", "2026-12-29 09:15", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 1 and "local date" in err

    code, _, err = invoke(
        "entry", "edit", "2", "--at", "2026-03-29 02:30", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 1 and "Nonexistent local time" in err


def test_entry_delete_hides_data_and_preserves_history(
    journal: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    invoke(
        "add",
        "--at",
        "2026-12-28T09:15:00+01:00",
        "First #gone\nTODO: Call #car",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    invoke(
        "add",
        "--at",
        "2026-12-28T10:15:00+01:00",
        "Second #kept",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    invoke("todo", "edit", "261228-1", "--status", "done", journal=journal, monkeypatch=monkeypatch)

    code, out, err = invoke("entry", "delete", "1", journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err
    assert "#1 deleted (1 todo hidden)" in out

    code, out, _ = invoke("list", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and "Second #kept" in out and "First #gone" not in out
    code, out, _ = invoke("search", "Call", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and out == ""
    code, out, _ = invoke("tags", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and "kept" in out and "gone" not in out and "car" not in out
    code, out, _ = invoke("todos", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and out == ""
    code, out, _ = invoke("todo", "find", "Call", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and out == ""
    code, out, _ = invoke("export", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and "First #gone" not in out and "TODO[261228-1]" not in out
    # The completion was written that day, so it stays.
    assert "DONE[261228-1]" in out
    assert "Second #kept" in out

    for cmd in (
        ("entry", "show", "1"),
        ("entry", "edit", "1", "--text", "x"),
        ("todo", "show", "261228-1"),
        ("todo", "history", "261228-1"),
        ("todo", "edit", "261228-1", "--status", "open"),
    ):
        code, _, err = invoke(*cmd, journal=journal, monkeypatch=monkeypatch)
        assert code == 2 and "No " in err, (cmd, code, err)

    conn = connect(journal / "dayledger.db")
    assert conn.execute("SELECT deleted_at FROM entries WHERE id = 1").fetchone()[0].endswith("Z")
    assert (
        conn.execute("SELECT COUNT(*) FROM todo_events WHERE todo_id = '261228-1'").fetchone()[0]
        == 2
    )
    conn.close()

    code, _, err = invoke("entry", "delete", "1", journal=journal, monkeypatch=monkeypatch)
    assert code == 2 and "No entry #1" in err

    code, out, err = invoke(
        "add",
        "--at",
        "2026-12-28T11:15:00+01:00",
        "Third",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0, err
    assert out.startswith("#4 ")  # #3 is the DONE entry
    code, _, err = invoke(
        "add",
        "--at",
        "2026-12-28T11:16:00+01:00",
        "TODO[261228-1]: Reuse",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 1 and "already exists" in err


def test_v1_to_v2_migration(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    journal.mkdir()
    db_path = journal / "dayledger.db"
    with closing(sqlite3.connect(db_path)) as conn, conn:
        conn.executescript(
            """CREATE TABLE entries (
                   id INTEGER PRIMARY KEY,
                   created_at TEXT NOT NULL,
                   tz TEXT NOT NULL,
                   local_date TEXT NOT NULL,
                   body TEXT NOT NULL CHECK (length(trim(body)) > 0)
               );
               CREATE TABLE entry_tags (
                   entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
                   tag TEXT NOT NULL,
                   PRIMARY KEY (entry_id, tag)
               );
               CREATE TABLE todos (
                   id TEXT PRIMARY KEY,
                   entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
                   ordinal INTEGER NOT NULL CHECK (ordinal > 0),
                   text TEXT NOT NULL,
                   status TEXT NOT NULL CHECK (status IN ('open','done','cancelled')),
                   due TEXT,
                   priority TEXT NOT NULL CHECK (priority IN ('low','normal','high')),
                   created_at TEXT NOT NULL,
                   UNIQUE (entry_id, ordinal)
               );
               CREATE TABLE todo_tags (
                   todo_id TEXT NOT NULL REFERENCES todos(id) ON DELETE CASCADE,
                   tag TEXT NOT NULL,
                   PRIMARY KEY (todo_id, tag)
               );
               CREATE TABLE todo_events (
                   id INTEGER PRIMARY KEY,
                   todo_id TEXT NOT NULL REFERENCES todos(id) ON DELETE RESTRICT,
                   at TEXT NOT NULL,
                   action TEXT NOT NULL CHECK (
                       action IN ('created','status','due','priority','note','text')
                   ),
                   old_value TEXT,
                   new_value TEXT,
                   note TEXT
               );
               INSERT INTO entries VALUES (1, '2026-12-28T08:15:00Z', 'Europe/Amsterdam',
                                          '2026-12-28', 'Legacy #old\nTODO[261228-1]: Legacy todo');
               INSERT INTO entry_tags VALUES (1, 'old');
               INSERT INTO todos VALUES ('261228-1', 1, 1, 'Legacy todo', 'open',
                                         '2026-12-30', 'normal', '2026-12-28T08:15:00Z');
               INSERT INTO todo_tags VALUES ('261228-1', 'legacy');
               INSERT INTO todo_events VALUES (1, '261228-1', '2026-12-28T08:15:00Z',
                   'created', NULL, 'status=open due=2026-12-30 priority=normal', NULL);
               PRAGMA user_version = 1;"""
        )

    code, out, err = invoke("list", journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err
    assert "#1 2026-12-28 09:15 Europe/Amsterdam" in out and "Legacy #old" in out
    conn = connect(db_path)
    assert conn.execute("PRAGMA user_version").fetchone()[0] == 5
    assert conn.execute("SELECT deleted_at FROM entries WHERE id = 1").fetchone()[0] is None
    conn.close()

    code, _, err = invoke("entry", "delete", "1", journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err
    code, out, _ = invoke("todos", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and out == ""


def test_entry_show_uses_configured_date_format(
    journal: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    journal.mkdir()
    (journal / "config.toml").write_text(
        '[format]\ndate = "%d-%m-%Y"\ndatetime = "%d-%m-%Y %H:%M"\ntimezone = "Europe/Amsterdam"\n',
        encoding="utf-8",
    )
    invoke(
        "add",
        "--at",
        "2026-12-28T09:15:00+01:00",
        "Formatted #date",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    code, out, err = invoke("entry", "show", "1", journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err
    assert "created:    28-12-2026 09:15 Europe/Amsterdam" in out
    assert "local_date: 28-12-2026" in out


def test_entry_not_found_and_ids_in_output(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    invoke("add", "One", journal=journal, monkeypatch=monkeypatch)
    invoke("add", "Two", journal=journal, monkeypatch=monkeypatch)

    code, out, _ = invoke("list", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and "#1 " in out and "#2 " in out
    code, out, _ = invoke("search", "One", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and "#1 " in out

    for cmd in (
        ("entry", "show", "99"),
        ("entry", "edit", "99", "--text", "x"),
        ("entry", "delete", "99"),
    ):
        code, _, err = invoke(*cmd, journal=journal, monkeypatch=monkeypatch)
        assert code == 2 and "No entry #99" in err


def test_todo_text_edit_refreshes_entry_body_and_tags(
    journal: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    code, _, err = invoke(
        "add",
        "--at",
        "2026-12-28T09:15:00+01:00",
        "--tz",
        "Europe/Amsterdam",
        "Before #keep\n- TODO: fix #old\nAfter",
        journal=journal,
        monkeypatch=monkeypatch,
    )
    assert code == 0, err
    code, _, err = invoke(
        "todo", "edit", "261228-1", "--text", "fix #new", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 0, err

    for tag in ("new", "keep"):
        code, out, _ = invoke("list", "--tag", tag, journal=journal, monkeypatch=monkeypatch)
        assert code == 0 and "Before #keep\n- TODO[261228-1]: fix #new\nAfter" in out
    code, out, _ = invoke("list", "--tag", "old", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and out == ""
    code, out, _ = invoke("tags", journal=journal, monkeypatch=monkeypatch)
    assert code == 0 and "new  (1)" in out and "old" not in out


def test_entry_deleted_listing_and_restore(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    add = ("add", "--at", "2026-12-28T09:15:00+01:00", "Gone\nTODO: Task")
    code, _, err = invoke(*add, journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err
    invoke("entry", "delete", "1", journal=journal, monkeypatch=monkeypatch)
    conn = connect(journal / "dayledger.db")
    conn.execute("UPDATE entries SET deleted_at = '2026-12-28T10:00:00Z'")
    conn.close()

    code, out, err = invoke("entry", "deleted", journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err
    assert "(deleted 2026-12-28 11:00 Europe/Amsterdam)" in out
    code, out, _ = invoke("entry", "deleted", "--json", journal=journal, monkeypatch=monkeypatch)
    assert '"deleted_at": "2026-12-28T10:00:00Z"' in out

    code, out, err = invoke("entry", "restore", "1", journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err
    assert "#1 restored (1 todo visible)" in out
    code, out, _ = invoke("todos", journal=journal, monkeypatch=monkeypatch)
    assert "[261228-1] Task" in out
    code, _, err = invoke("entry", "restore", "1", journal=journal, monkeypatch=monkeypatch)
    assert code == 1 and "not deleted" in err
