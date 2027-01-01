"""Combined text and tag filters."""

from __future__ import annotations

import json
from contextlib import closing
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

import pytest

from dayledger import api
from dayledger.config import load_config
from dayledger.db import connect
from tests.conftest import invoke

pytestmark = pytest.mark.usefixtures("due_defaults")

ENTRIES = (
    ("2026-12-01T09:00:00+01:00", "Invoice from the #Garage about the #car"),
    ("2026-12-02T09:00:00+01:00", "#car #work invoice\nTODO: File invoice #work"),
    ("2026-12-03T09:00:00+01:00", "Walked in the park\nTODO: Buy shoes"),
    ("2026-12-04T09:00:00+01:00", "#car wash\nTODO: Wax the #car #garage"),
    ("2026-12-05T09:00:00+01:00", "Trip to #İstanbul"),
)


@pytest.fixture(autouse=True)
def today(monkeypatch: pytest.MonkeyPatch) -> None:
    """Before every entry, so default dates follow the entry dates."""
    first = datetime(2026, 12, 1, 12)
    monkeypatch.setattr("dayledger.cli.now_in", lambda tz: first.replace(tzinfo=tz))


@pytest.fixture
def filled(journal: Path, monkeypatch: pytest.MonkeyPatch) -> Path:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    for at, text in ENTRIES:
        assert invoke("add", "--at", at, text, journal=journal)[0] == 0
    return journal


def entry_ids(journal: Path, *args: str) -> list[int]:
    code, out, err = invoke(*args, "--json", journal=journal)
    assert code == 0, err
    return [entry["id"] for entry in json.loads(out)]


def todo_texts(journal: Path, *args: str) -> list[str]:
    code, out, err = invoke("todos", *args, "--json", journal=journal)
    assert code == 0, err
    return sorted(todo["text"] for todo in json.loads(out))


@pytest.mark.parametrize(
    ("args", "ids"),
    [
        (("--tag", "car", "--tag", "garage"), [4, 1]),
        (("--tag", "#CAR"), [4, 2, 1]),
        (("--tag", "car", "--not-tag", "work"), [4, 1]),
        (("--not-tag", "car", "--not-tag", "i̇stanbul"), [3]),
        (("--tag", "İstanbul"), [5]),
        (("--untagged",), [3]),
        (("--untagged", "--not-tag", "car"), [3]),
        (("--tag", "car", "--from", "2026-12-02", "--to", "2026-12-03"), [2]),
    ],
)
def test_list_filters(filled: Path, args: tuple[str, ...], ids: list[int]) -> None:
    assert entry_ids(filled, "list", *args) == ids


@pytest.mark.parametrize(
    ("args", "ids"),
    [
        (("invoice",), [2, 1]),
        (("invoice", "--not-tag", "work"), [1]),
        (("invoice", "--tag", "car", "--from", "2026-12-02"), [2]),
        (("invoice", "--date", "2026-12-01"), [1]),
        (("shoes", "--untagged"), [3]),
    ],
)
def test_search_filters(filled: Path, args: tuple[str, ...], ids: list[int]) -> None:
    assert entry_ids(filled, "search", *args) == ids


@pytest.mark.parametrize(
    ("args", "texts"),
    [
        (("--search", "invoice"), ["File invoice #work"]),
        (("--search", "gara"), ["Wax the #car #garage"]),
        (("--tag", "car", "--tag", "garage"), ["Wax the #car #garage"]),
        (("--not-tag", "work"), ["Buy shoes", "Wax the #car #garage"]),
        (("--untagged",), ["Buy shoes"]),
        (("--search", "a", "--not-tag", "car", "--status", "open"), []),
    ],
)
def test_todo_filters(filled: Path, args: tuple[str, ...], texts: list[str]) -> None:
    assert todo_texts(filled, *args) == texts


@pytest.mark.parametrize(
    "args",
    [("list",), ("search", "x"), ("todos",)],
)
def test_untagged_with_a_tag_is_rejected(filled: Path, args: tuple[str, ...]) -> None:
    code, _, err = invoke(*args, "--untagged", "--tag", "car", journal=filled)
    assert code == 1
    assert "untagged" in err


def test_todo_find_sorts_by_priority(filled: Path) -> None:
    assert invoke("todo", "edit", "261204-1", "--priority", "high", journal=filled)[0] == 0
    code, out, _ = invoke("todo", "find", "", journal=filled)
    assert code == 0
    assert out.index("261204-1") < out.index("261202-1")


def api_get(journal: Path, path: str, query: str) -> tuple[int, Any]:
    cfg = load_config(journal).with_zone("Europe/Amsterdam")
    now = datetime(2026, 12, 10, 12, tzinfo=UTC)
    with closing(connect(journal / "dayledger.db")) as conn:
        response = api.handle(conn, cfg, "GET", f"/api/v1{path}", query, now=now)
    return response.status, json.loads(response.body)


@pytest.mark.parametrize(
    ("query", "ids"),
    [
        ("tag=car,garage", [4, 1]),
        ("tag=car&not_tag=work,garage", []),
        ("tag=car&not_tag=work", [4, 1]),
        ("untagged=true", [3]),
        ("q=invoice&tag=car&from=2026-12-02", [2]),
        ("q=invoice&date=2026-12-01", [1]),
    ],
)
def test_api_entry_filters(filled: Path, query: str, ids: list[int]) -> None:
    status, data = api_get(filled, "/entries", query)
    assert status == 200, data
    assert [entry["id"] for entry in data["items"]] == ids


@pytest.mark.parametrize(
    ("query", "ids"),
    [
        ("q=invoice&status=open", ["261202-1"]),
        ("q=invoice&status=done", []),
        ("not_tag=work&tag=car", ["261204-1"]),
        ("untagged=1", ["261203-1"]),
    ],
)
def test_api_todo_filters(filled: Path, query: str, ids: list[str]) -> None:
    status, data = api_get(filled, "/todos", query)
    assert status == 200, data
    assert [todo["id"] for todo in data["items"]] == ids


@pytest.mark.parametrize(
    ("query", "entries", "due", "overdue"),
    [
        ("", 5, 3, 3),
        ("&q=invoice", 2, 1, 1),
        ("&not_tag=work", 4, 2, 2),
        ("&tag=car,garage", 2, 1, 1),
        ("&untagged=true", 1, 1, 1),
    ],
)
def test_api_overview_filters(
    filled: Path, query: str, entries: int, due: int, overdue: int
) -> None:
    status, data = api_get(filled, "/overview", f"period=month&date=2026-12-01{query}")
    assert status == 200, data
    totals = data["totals"]
    assert (totals["entries"], totals["planned"]) == (entries, due)
    status, week = api_get(filled, "/overview", f"period=week&date=2026-12-10{query}")
    assert week["totals"]["overdue"] == overdue


@pytest.mark.parametrize("path", ["/entries", "/todos", "/overview"])
def test_api_rejects_untagged_with_a_tag(filled: Path, path: str) -> None:
    period = "period=week&" if path == "/overview" else ""
    status, data = api_get(filled, path, f"{period}untagged=true&tag=car")
    assert status == 400
    assert "untagged" in data["error"]["message"]
