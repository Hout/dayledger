from __future__ import annotations

import json
import os
import subprocess
import sys
import threading
from concurrent.futures import ThreadPoolExecutor
from http.client import HTTPConnection
from pathlib import Path

import pytest

from dayledger.config import load_config
from dayledger.db import connect
from dayledger.server import HOST, JournalServer
from tests.conftest import invoke


def test_parallel_subprocess_adds(journal: Path) -> None:
    env = dict(os.environ, TZ="Europe/Amsterdam")
    count = 8

    def add_one(index: int) -> subprocess.CompletedProcess[str]:
        return subprocess.run(
            [
                sys.executable,
                "-m",
                "dayledger.cli",
                "--dir",
                str(journal),
                "add",
                "--at",
                "2026-12-28T09:15:00+01:00",
                f"Entry {index}\nTODO: Task {index}",
            ],
            capture_output=True,
            text=True,
            env=env,
            check=False,
        )

    with ThreadPoolExecutor(max_workers=count) as pool:
        results = list(pool.map(add_one, range(count)))

    assert all(result.returncode == 0 for result in results), [
        (r.returncode, r.stderr) for r in results
    ]
    conn = connect(journal / "dayledger.db")
    try:
        entries = conn.execute("SELECT COUNT(*) FROM entries").fetchone()[0]
        todos = conn.execute("SELECT id FROM todos ORDER BY id").fetchall()
        events = conn.execute("SELECT COUNT(*) FROM todo_events").fetchone()[0]
        assert entries == count
        assert len(todos) == count
        assert len({row[0] for row in todos}) == count
        assert events == count
        assert [row[0] for row in todos] == [f"261228-{n}" for n in range(1, count + 1)]
    finally:
        conn.close()


def test_parallel_cli_and_api_adds(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    at = "2026-12-28T09:15:00+01:00"
    assert invoke("add", "--at", at, "First", journal=journal)[0] == 0
    server = JournalServer(load_config(journal), journal / "dayledger.db", 0)
    thread = threading.Thread(target=server.serve_forever, kwargs={"poll_interval": 0.01})
    thread.start()
    count = 6

    def add_cli(index: int) -> int:
        command = [sys.executable, "-m", "dayledger.cli", "--dir", str(journal)]
        command += ["add", "--at", at, f"TODO: cli {index}"]
        return subprocess.run(command, capture_output=True, check=False).returncode

    def add_api(index: int) -> int:
        client = HTTPConnection(HOST, server.server_port, timeout=10)
        try:
            client.request(
                "POST",
                "/api/v1/entries",
                json.dumps({"text": f"TODO: api {index}", "at": at}),
                {"Authorization": f"Bearer {server.token}", "Content-Type": "application/json"},
            )
            return client.getresponse().status
        finally:
            client.close()

    try:
        with ThreadPoolExecutor(max_workers=count * 2) as pool:
            cli = [pool.submit(add_cli, i) for i in range(count)]
            web = [pool.submit(add_api, i) for i in range(count)]
            assert [f.result() for f in cli] == [0] * count
            assert [f.result() for f in web] == [201] * count
    finally:
        server.shutdown()
        server.server_close()
        thread.join()

    conn = connect(journal / "dayledger.db")
    try:
        ids = {row[0] for row in conn.execute("SELECT id FROM todos")}
    finally:
        conn.close()
    assert ids == {f"261228-{n}" for n in range(1, count * 2 + 1)}
