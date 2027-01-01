"""GET /api/v1/changes: the long poll that tells the page to reload."""

from __future__ import annotations

import json
import shutil
import threading
import time
from collections.abc import Callable
from pathlib import Path

import pytest

from dayledger.server import JournalServer
from tests.conftest import invoke
from tests.test_server import request, server

__all__ = ["server"]

CHANGES = "/api/v1/changes"


def _run(journal: Path, *args: str) -> None:
    code, _, err = invoke(*args, journal=journal)
    assert code == 0, err


def _stamp(server: JournalServer, since: str = "") -> str:
    response, data = request(server, path=f"{CHANGES}?since={since}")
    assert response.status == 200
    return json.loads(data)["stamp"]


def _waiting(server: JournalServer, since: str) -> tuple[threading.Thread, list[str]]:
    got: list[str] = []
    thread = threading.Thread(target=lambda: got.append(_stamp(server, since)))
    thread.start()
    time.sleep(0.2)
    assert not got, "answered before anything changed"
    return thread, got


def _woken_by(server: JournalServer, change: Callable[[], None]) -> None:
    before = _stamp(server)
    thread, got = _waiting(server, before)
    change()
    thread.join(3)
    assert got and got[0] != before


def test_a_commit_by_another_process_answers_the_poll(server: JournalServer, journal: Path) -> None:
    _woken_by(server, lambda: _run(journal, "add", "--text", "more"))


def test_a_note_only_edit_answers_the_poll(server: JournalServer, journal: Path) -> None:
    _run(journal, "add", "--at", "2026-12-21T09:00", "--text", "TODO: a")
    _woken_by(server, lambda: _run(journal, "todo", "edit", "261221-1", "--note", "why"))


def test_a_replaced_database_answers_the_poll(
    server: JournalServer, journal: Path, tmp_path: Path
) -> None:
    other = tmp_path / "other"
    _run(other, "add", "--text", "restored")

    def replace() -> None:
        for file in journal.glob("dayledger.db*"):
            file.unlink()
        shutil.copy(other / "dayledger.db", journal / "dayledger.db")

    _woken_by(server, replace)


def test_the_wait_ends_with_the_same_stamp(server: JournalServer) -> None:
    server.poll_wait = 0.1
    before = _stamp(server)
    assert _stamp(server, before) == before


def test_closing_the_server_releases_a_waiting_poll(server: JournalServer) -> None:
    thread, got = _waiting(server, _stamp(server))
    server.hub.close()
    thread.join(3)
    assert got


def test_needs_the_token(server: JournalServer) -> None:
    response, _ = request(server, path=CHANGES, token="wrong")
    assert response.status == 401


def test_is_read_only(server: JournalServer) -> None:
    response, _ = request(server, "POST", CHANGES, body=b"")
    assert response.status == 405
    assert response.headers["Allow"] == "GET"


@pytest.mark.parametrize("query", ["other=1", "since=a&since=b"])
def test_bad_query_is_400(server: JournalServer, query: str) -> None:
    response, _ = request(server, path=f"{CHANGES}?{query}")
    assert response.status == 400
