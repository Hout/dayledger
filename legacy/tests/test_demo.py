"""Demo mode: seeded throwaway journal and the demo command."""

from __future__ import annotations

import os
import signal
import sqlite3
import tempfile
from collections.abc import Generator
from datetime import datetime, timedelta
from pathlib import Path
from zoneinfo import ZoneInfo

import pytest

from dayledger.cli import main
from dayledger.config import Config, load_config, parse_utc
from dayledger.db import (
    connect,
    delete_entry,
    edit_entry,
    edit_todo,
    init_db,
    list_deleted_entries,
    list_entries,
    list_todos,
    overloaded_days,
)
from dayledger.demo import seed
from dayledger.server import HOST, JournalServer

from .conftest import invoke

AMSTERDAM = ZoneInfo("Europe/Amsterdam")
NOW = datetime(2026, 6, 17, 14, 30, tzinfo=AMSTERDAM)


@pytest.fixture
def cfg(journal: Path) -> Config:
    return load_config(journal).with_zone("Europe/Amsterdam")


@pytest.fixture
def conn(tmp_path: Path) -> Generator[sqlite3.Connection]:
    connection = connect(tmp_path / "demo.db")
    init_db(connection)
    yield connection
    connection.close()


def test_entry_and_todo_counts(conn: sqlite3.Connection, cfg: Config) -> None:
    seed(conn, cfg, NOW)
    today = NOW.date().isoformat()
    todos = list_todos(conn)
    opened = [t for t in todos if t["status"] == "open"]

    assert len(list_entries(conn, limit=100)) == 25
    assert list_deleted_entries(conn) == []
    assert len(todos) == 16
    assert sum(t["due"] is not None and t["due"] < today for t in opened) == 3
    assert sum(t["due"] == today for t in opened) == 2
    assert sum(t["due"] is not None and t["due"] > today for t in opened) == 4
    assert sum(t["due"] is None for t in opened) == 3
    assert sum(t["status"] == "done" for t in todos) == 3
    assert sum(t["status"] == "cancelled" for t in todos) == 1
    assert {t["priority"] for t in opened} == {"low", "normal", "high"}


def test_shows_something_to_reschedule(conn: sqlite3.Connection, cfg: Config) -> None:
    seed(conn, cfg, NOW)
    today = NOW.date()
    assert [day for day, _ in overloaded_days(conn, cfg, today)] == [today]
    assert len(list_todos(conn, slipped=True, today=today)) == 1


@pytest.mark.parametrize(
    "now",
    [
        NOW,
        datetime(2026, 6, 17, 0, 0, 5, tzinfo=AMSTERDAM),
        datetime(2026, 3, 30, 0, 1, tzinfo=AMSTERDAM),
        datetime(2026, 10, 26, 0, 1, tzinfo=AMSTERDAM),
    ],
)
def test_times_are_in_the_past_weeks(conn: sqlite3.Connection, cfg: Config, now: datetime) -> None:
    seed(conn, cfg, now)
    entries = list_entries(conn, limit=100)
    times = [parse_utc(e["created_at"]) for e in entries]

    assert max(times) == now
    assert now - min(times) > timedelta(days=21)
    assert now - min(times) < timedelta(days=29)
    events = conn.execute("SELECT todo_id, at, action FROM todo_events").fetchall()
    created = {e["todo_id"]: e["at"] for e in events if e["action"] == "created"}
    for event in events:
        assert created[event["todo_id"]] <= event["at"]
        assert parse_utc(event["at"]) <= now


def test_seeded_data_can_be_changed(conn: sqlite3.Connection, cfg: Config) -> None:
    seed(conn, cfg, NOW)
    first, second = [t["id"] for t in list_todos(conn, status="open")][:2]
    entry = list_entries(conn, limit=100)[-1]

    assert edit_todo(conn, cfg, first, status="done")
    assert edit_todo(conn, cfg, second, status="cancelled")
    assert edit_entry(conn, cfg, entry["id"], text="Rewritten")[0]
    delete_entry(conn, entry["id"])
    assert len(list_entries(conn, limit=100)) == 25  # one deleted, one DONE entry added


@pytest.fixture
def temp_root(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Path:
    root = tmp_path / "tmp"
    root.mkdir()
    monkeypatch.setattr(tempfile, "tempdir", str(root))
    return root


@pytest.mark.parametrize("signum", [signal.SIGINT, signal.SIGTERM, signal.SIGHUP])
def test_demo_serves_seeded_journal_and_removes_it(
    temp_root: Path,
    tmp_path: Path,
    trust_state: Path,
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
    signum: signal.Signals,
) -> None:
    project = tmp_path / "project"
    project.mkdir()
    monkeypatch.chdir(project)
    monkeypatch.setenv("DAYLEDGER_DIR", str(tmp_path / "mine"))
    seen: list[int] = []

    def stop(self: JournalServer, poll_interval: float = 0.5) -> None:
        assert self.db_path.is_relative_to(temp_root)
        check = connect(self.db_path)
        seen.append(len(list_entries(check, limit=100)))
        check.close()
        os.kill(os.getpid(), signum)

    monkeypatch.setattr(JournalServer, "serve_forever", stop)
    before = signal.getsignal(signum)
    assert main(["demo"]) == 0
    out, err = capsys.readouterr()

    assert seen == [25]
    assert out.startswith(f"http://{HOST}:")
    assert "demo" in err
    assert signal.getsignal(signum) == before
    assert list(temp_root.iterdir()) == []
    assert list(project.iterdir()) == []
    assert not (tmp_path / "mine").exists()
    assert not trust_state.exists()


def test_demo_rejects_dir(journal: Path, temp_root: Path) -> None:
    code, out, err = invoke("demo", journal=journal)
    assert (code, out) == (1, "")
    assert "--dir" in err
    assert not journal.exists()
    assert list(temp_root.iterdir()) == []
