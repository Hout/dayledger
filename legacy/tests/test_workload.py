"""Default plan day, the workday limit and its warnings."""

from __future__ import annotations

import sqlite3
from collections.abc import Generator
from contextlib import closing
from datetime import date
from pathlib import Path

import pytest

from dayledger.config import Config, load_config
from dayledger.db import connect, overloaded_days
from dayledger.errors import ConfigError
from dayledger.todos import default_plan
from tests.conftest import invoke

# A Monday far enough ahead that the real clock never passes it.
AT = "2099-01-05T09:00:00+01:00"
MONDAY = date(2099, 1, 5)
ID = "990105-1"


def add(journal: Path, text: str) -> tuple[int, str, str]:
    return invoke("add", "--at", AT, text, journal=journal)


def configure(journal: Path, todos: str) -> None:
    journal.mkdir(exist_ok=True)
    (journal / "config.toml").write_text(
        f'[format]\ntimezone = "Europe/Amsterdam"\n[todos]\n{todos}\n'
    )


@pytest.fixture
def conn(journal: Path) -> Generator[sqlite3.Connection]:
    assert add(journal, "Start")[0] == 0
    with closing(connect(journal / "dayledger.db")) as connection:
        yield connection


def dates(conn: sqlite3.Connection) -> list[tuple[str | None, str | None]]:
    return [tuple(row) for row in conn.execute("SELECT due, scheduled FROM todos ORDER BY id")]


def test_defaults() -> None:
    cfg = Config(data_dir=Path("."))
    assert (cfg.max_per_workday, cfg.default_plan_working_days) == (5, 2)
    assert cfg.default_due_working_days == 0


@pytest.mark.parametrize(
    "line",
    [
        "max_per_workday = -1",
        'max_per_workday = "5"',
        "default_plan_working_days = -1",
        "default_plan_working_days = true",
    ],
)
def test_config_rejects(journal: Path, line: str) -> None:
    configure(journal, line)
    with pytest.raises(ConfigError, match=line.split()[0]):
        load_config(journal)


@pytest.mark.parametrize(
    ("days", "due", "expected"),
    [
        (2, None, date(2099, 1, 7)),
        (2, date(2099, 1, 6), date(2099, 1, 6)),
        (2, date(2099, 1, 9), date(2099, 1, 7)),
        (0, date(2099, 1, 9), None),
    ],
)
def test_default_plan(days: int, due: date | None, expected: date | None) -> None:
    cfg = Config(data_dir=Path("."), default_plan_working_days=days)
    assert default_plan(MONDAY, cfg, due) == expected


def test_new_todo_is_planned_not_due(journal: Path, conn: sqlite3.Connection) -> None:
    assert add(journal, "TODO: A\nTODO: B due:2099-01-06\nTODO: C plan:none")[0] == 0
    assert dates(conn) == [
        (None, "2099-01-07"),
        ("2099-01-06", "2099-01-06"),
        (None, None),
    ]


def test_plan_auto(journal: Path, conn: sqlite3.Connection) -> None:
    assert add(journal, "TODO: A plan:none due:2099-01-06")[0] == 0
    assert invoke("todo", "edit", ID, "--plan", "auto", journal=journal)[0] == 0
    assert dates(conn) == [("2099-01-06", "2099-01-06")]


def test_warns_above_the_limit(journal: Path) -> None:
    configure(journal, "max_per_workday = 2")
    code, _, err = add(journal, "TODO: A\nTODO: B")
    assert code == 0 and "warning" not in err
    code, out, err = add(journal, "TODO: C")
    assert code == 0 and "[990105-3]" in out
    assert "warning: 2099-01-07 has 3 open todos (max 2); run 'dayledger plan'" in err


def test_warns_on_edit_and_reopen_only_for_workdays(journal: Path) -> None:
    configure(journal, "max_per_workday = 1")
    assert add(journal, "TODO: A\nTODO: B plan:2099-01-08")[0] == 0

    def edit(*args: str) -> str:
        code, _, err = invoke("todo", "edit", "990105-2", *args, journal=journal)
        assert code == 0, err
        return err

    assert "2099-01-07 has 2" in edit("--plan", "2099-01-07")
    assert "warning" not in edit("--note", "no date change")
    assert "warning" not in edit("--status", "done")
    assert "2099-01-07 has 2" in edit("--status", "open")
    # Saturday has no limit.
    assert "warning" not in edit("--plan", "2099-01-10")


def test_zero_disables_the_limit(journal: Path) -> None:
    configure(journal, "max_per_workday = 0")
    code, _, err = add(journal, "\n".join(f"TODO: {n}" for n in range(9)))
    assert code == 0 and "warning" not in err


def test_load_counts_plan_day_else_due_and_piles_the_past_on_today(
    journal: Path, conn: sqlite3.Connection
) -> None:
    text = (
        "TODO: planned plan:2099-01-05\n"
        "TODO: only due due:2099-01-06 plan:none\n"
        "TODO: today plan:2099-01-07\n"
        "TODO: undated plan:none"
    )
    assert add(journal, text)[0] == 0
    cfg = load_config(journal)

    def over(today: date, limit: int = 2) -> list[tuple[date, int]]:
        return overloaded_days(conn, Config(data_dir=cfg.data_dir, max_per_workday=limit), today)

    assert over(date(2099, 1, 7)) == [(date(2099, 1, 7), 3)]
    assert over(date(2099, 1, 6), 1) == [(date(2099, 1, 6), 2)]
    assert over(date(2099, 1, 5)) == []
    assert invoke("entry", "delete", "2", journal=journal)[0] == 0
    assert over(date(2099, 1, 7)) == []
