"""Shared test helpers."""

from __future__ import annotations

import contextlib
import io
import sys
from datetime import datetime
from pathlib import Path

import pytest

from dayledger.cli import main


@pytest.fixture(autouse=True)
def trust_state(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Path:
    """Keep the trust list inside tmp_path; never touch the user's own."""
    state = tmp_path / "state"
    monkeypatch.setenv("XDG_STATE_HOME", str(state))
    monkeypatch.delenv("DAYLEDGER_DIR", raising=False)
    monkeypatch.delenv("DAYLEDGER_EDITOR", raising=False)
    return state / "dayledger" / "trusted"


@pytest.fixture(autouse=True)
def system_zone(monkeypatch: pytest.MonkeyPatch) -> None:
    """Pin the system timezone; CI runs in UTC, and subprocesses inherit this."""
    monkeypatch.setenv("TZ", "Europe/Amsterdam")


@pytest.fixture(autouse=True)
def today(monkeypatch: pytest.MonkeyPatch) -> None:
    """Relative dates and defaults count from today; pin it, never the real clock."""
    monday = datetime(2026, 12, 28, 12)
    monkeypatch.setattr("dayledger.cli.now_in", lambda tz: monday.replace(tzinfo=tz))


@pytest.fixture
def journal(tmp_path: Path) -> Path:
    return tmp_path / "data"


@pytest.fixture
def due_defaults(journal: Path) -> None:
    """New todos get a due date and no planned day, for tests about due dates."""
    journal.mkdir(mode=0o700, exist_ok=True)
    (journal / "config.toml").write_text(
        "[todos]\ndefault_due_working_days = 2\ndefault_plan_working_days = 0\n"
    )


def invoke(
    *args: str,
    journal: Path,
    stdin: str = "",
    monkeypatch: pytest.MonkeyPatch | None = None,
) -> tuple[int, str, str]:
    """Run the CLI in-process with controlled stdin."""
    out, err = io.StringIO(), io.StringIO()
    with pytest.MonkeyPatch.context() as local:
        (monkeypatch or local).setattr(sys, "stdin", io.StringIO(stdin))
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            code = main(["--dir", str(journal), *args])
    return code, out.getvalue(), err.getvalue()
