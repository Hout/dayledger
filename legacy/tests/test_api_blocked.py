"""The blocked state and todo mentions in the web API."""

from __future__ import annotations

import json
from typing import Any

from dayledger import api
from tests.test_api_writes import NOW, TODO_ID, cfg, conn, pytestmark, send, stored

__all__ = ["cfg", "conn", "pytestmark", "send"]


def test_patch_blocks_and_unblocks(send) -> None:
    status, todo = send("PATCH", f"/todos/{TODO_ID}", {"blocked": "ops \x1b"})
    assert status == 200
    assert (todo["blocked"], todo["blocked_display"]) == ("ops \x1b", "ops \\x1b")
    status, todo = send("PATCH", f"/todos/{TODO_ID}", {"blocked": None})
    assert status == 200 and todo["blocked"] is None and todo["blocked_display"] is None


def test_patch_rejects_bad_reasons(send, conn) -> None:
    before = stored(conn)
    for data in ({"blocked": ""}, {"blocked": "x", "status": "done"}):
        assert send("PATCH", f"/todos/{TODO_ID}", data)[0] == 400
    assert stored(conn) == before


def test_blocked_filter(send, conn, cfg) -> None:
    def listing(query: str) -> tuple[int, Any]:
        response = api.handle(conn, cfg, "GET", "/api/v1/todos", query, body=b"", now=NOW)
        return response.status, json.loads(response.body)

    assert listing("blocked=true")[1]["items"] == []
    send("PATCH", f"/todos/{TODO_ID}", {"blocked": "ops"})
    [todo] = listing("blocked=true")[1]["items"]
    assert todo["id"] == TODO_ID and todo["blocked_since"]
    assert listing("blocked=true&completed=true")[0] == 400


def test_mentions(send) -> None:
    send("POST", "/entries", {"text": f"about {TODO_ID}\x1b"})
    status, body = send("GET", f"/todos/{TODO_ID}/mentions")
    assert status == 200
    origin, line = body["items"]
    assert origin["kind"] == "origin" and "Took the #bus" in origin["text_display"]
    assert line["entry_id"] == 2 and line["text_display"] == f"about {TODO_ID}\\x1b"
    assert line["created_display"]
    assert send("GET", "/todos/261228-9/mentions")[0] == 404
