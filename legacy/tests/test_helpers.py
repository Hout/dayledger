"""The shared test helpers."""

from __future__ import annotations

import sys
from pathlib import Path

from tests.conftest import invoke


def test_invoke_without_monkeypatch(journal: Path) -> None:
    original = sys.stdin
    code, out, err = invoke("add", journal=journal, stdin="From stdin")
    assert code == 0, err
    assert out.startswith("#1 ")
    assert sys.stdin is original
