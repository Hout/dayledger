"""POST /tags/rename: preview, rename or merge, with a backup."""

from __future__ import annotations

import sqlite3
from pathlib import Path

from tests.test_api_writes import cfg, conn, send, stored

__all__ = ["cfg", "conn", "send"]

PATH = "/tags/rename"


def backups(journal: Path) -> list[Path]:
    return list((journal / "backups").glob("*.db"))


def test_preview_writes_nothing(send, conn: sqlite3.Connection, journal: Path) -> None:
    before = stored(conn)
    body = {"old": "#BUS", "new": "car", "merge": "true", "dry_run": "true"}
    status, data = send("POST", PATH, body)
    assert status == 200
    assert data == {
        "old": "bus",
        "new": "car",
        "entries": 1,
        "todos": 0,
        "deleted_entries": 0,
        "merges": True,
        "backup": None,
    }
    assert stored(conn) == before
    assert backups(journal) == []


def test_rename(send, conn: sqlite3.Connection, journal: Path) -> None:
    status, data = send("POST", PATH, {"old": "car", "new": "Auto"})
    assert status == 200
    assert (data["new"], data["entries"], data["todos"], data["merges"]) == ("auto", 1, 1, False)
    assert [Path(data["backup"])] == [path.absolute() for path in backups(journal)]
    assert [row[0] for row in conn.execute("SELECT text FROM todos")] == ["Call #auto"]


def test_rejected(send, conn: sqlite3.Connection, journal: Path) -> None:
    before = stored(conn)
    for data, status in (
        ({"old": "bus", "new": "car"}, 400),
        ({"old": "nope", "new": "car"}, 404),
        ({"old": "bus"}, 400),
        ({"old": "bus", "new": "two words"}, 400),
        ({"old": "bus", "new": "tram", "merge": "yes"}, 400),
        ({"old": "bus", "new": "tram", "dry_run": None}, 400),
    ):
        assert send("POST", PATH, data)[0] == status, data
    assert stored(conn) == before
    assert backups(journal) == []
