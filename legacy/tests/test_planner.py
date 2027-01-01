"""The reschedule planner, 'dayledger plan' and 'todo postpone'."""

from __future__ import annotations

import sqlite3
import threading
from collections.abc import Generator
from contextlib import closing
from datetime import date
from pathlib import Path

import pytest

from dayledger.config import Config, load_config
from dayledger.db import add_entry, connect, overloaded_days, reschedule
from dayledger.parse import parse_entry
from dayledger.todos import Item, Plan, make_plan
from tests.conftest import invoke

# A Monday far enough ahead that the real clock never passes it.
AT = "2099-01-05T09:00:00+01:00"
MON, TUE, WED, THU, FRI = (date(2099, 1, n) for n in range(5, 10))
SAT, NEXT_MON = date(2099, 1, 10), date(2099, 1, 12)


def cfg_with(limit: int = 2, working_days: frozenset[int] = frozenset(range(5))) -> Config:
    return Config(data_dir=Path("."), max_per_workday=limit, working_days=working_days)


def item(name: str, day: date, due: date | None = None, priority: str = "normal") -> Item:
    return Item(name, day, due, priority)


def moves(plan: Plan) -> dict[str, date]:
    return {move.id: move.new for move in plan.moves}


def test_nothing_to_move_at_the_limit() -> None:
    plan = make_plan([item("a", MON), item("b", MON)], MON, cfg_with())
    assert (plan.moves, plan.conflicts) == ((), ())


def test_priority_then_oldest_plan_day_stay_today() -> None:
    items = [
        item("low", MON, priority="low"),
        item("old", date(2099, 1, 1)),
        item("new", MON),
        item("high", MON, priority="high"),
    ]
    plan = make_plan(items, MON, cfg_with())
    assert moves(plan) == {"new": TUE, "low": TUE}
    assert (plan.before[MON], plan.after[MON], plan.after[TUE]) == (4, 2, 2)


def test_due_today_or_earlier_stays_first_and_is_never_moved() -> None:
    items = [
        item("high", MON, priority="high"),
        item("past", date(2099, 1, 1), due=date(2099, 1, 2), priority="low"),
        item("today", MON, due=MON, priority="low"),
    ]
    assert moves(make_plan(items, MON, cfg_with())) == {"high": TUE}
    plan = make_plan(items, MON, cfg_with(1))
    assert moves(plan) == {"high": TUE}
    assert plan.conflicts == (("today", MON),)


def test_earliest_deadline_gets_the_free_slot() -> None:
    items = [
        item("a", MON, priority="high"),
        item("later", MON, due=FRI),
        item("soon", MON, due=TUE),
        item("never", MON),
    ]
    plan = make_plan(items, MON, cfg_with(1))
    assert moves(plan) == {"soon": TUE, "later": WED, "never": THU}


def test_full_days_up_to_the_deadline_give_a_conflict() -> None:
    items = [item("a", MON, priority="high"), item("b", TUE), item("c", MON, due=TUE)]
    plan = make_plan(items, MON, cfg_with(1))
    assert plan.moves == ()
    assert plan.conflicts == (("c", MON),)


def test_later_overloaded_days_move_forward_past_the_weekend() -> None:
    items = [item(name, FRI) for name in "abc"]
    plan = make_plan(items, MON, cfg_with())
    assert [(m.id, m.old, m.new) for m in plan.moves] == [("c", FRI, NEXT_MON)]


def test_keep_pins_a_todo_to_its_day() -> None:
    items = [item("a", MON), item("b", MON), item("c", MON)]
    plan = make_plan(items, MON, cfg_with(1), keep=frozenset({"b", "c"}))
    assert moves(plan) == {"a": TUE}
    assert plan.conflicts == ()


def test_weekend_today_moves_only_the_overdue() -> None:
    items = [item("old", FRI), item("now", SAT)]
    assert moves(make_plan(items, SAT, cfg_with())) == {"old": NEXT_MON}


def test_sunday_to_thursday_week_across_new_year() -> None:
    cfg = cfg_with(1, working_days=frozenset({6, 0, 1, 2, 3}))
    thursday = date(2026, 12, 31)
    items = [item("a", thursday), item("b", thursday)]
    assert moves(make_plan(items, thursday, cfg)) == {"b": date(2027, 1, 3)}


def test_unfinished_moves_everything_from_today_and_earlier() -> None:
    items = [
        item("old", date(2099, 1, 1)),
        item("now", MON),
        item("due", MON, due=MON),
        item("kept", MON),
        item("tue", TUE),
    ]
    plan = make_plan(items, MON, cfg_with(), keep=frozenset({"kept"}), unfinished=True)
    assert moves(plan) == {"old": TUE, "now": WED}
    assert plan.conflicts == (("due", MON),)


def test_no_limit_moves_only_unfinished() -> None:
    items = [item(str(n), MON) for n in range(9)]
    assert make_plan(items, MON, cfg_with(0)).moves == ()
    assert set(moves(make_plan(items, MON, cfg_with(0), unfinished=True)).values()) == {TUE}


@pytest.fixture
def conn(journal: Path) -> Generator[sqlite3.Connection]:
    journal.mkdir(mode=0o700)
    (journal / "config.toml").write_text(
        '[format]\ntimezone = "Europe/Amsterdam"\n[todos]\nmax_per_workday = 1\n'
    )
    day = "plan:2099-01-05"
    text = f"TODO: A {day}\nTODO: B {day}\nTODO: C {day} due:2099-01-09"
    assert invoke("add", "--at", AT, text, journal=journal)[0] == 0
    with closing(connect(journal / "dayledger.db")) as connection:
        yield connection


def rows(conn: sqlite3.Connection) -> list[tuple[str, str | None, str | None]]:
    query = "SELECT id, scheduled, due FROM todos ORDER BY id"
    return [tuple(row) for row in conn.execute(query)]


def test_plan_previews_then_applies(journal: Path, conn: sqlite3.Connection) -> None:
    before = rows(conn)
    code, out, err = invoke("plan", journal=journal)
    assert code == 0, err
    assert "2099-01-05  3/1 -> 1/1" in out
    assert "990105-3  2099-01-05 -> 2099-01-06  C" in out
    assert "990105-2  2099-01-05 -> 2099-01-07  B" in out
    assert "990105-1  2099-01-05 -> 2099-01-07  A" not in out
    assert "--apply" in out
    assert rows(conn) == before

    code, out, err = invoke("plan", "--keep", "990105-2", "--apply", journal=journal)
    assert code == 0, err
    assert "--apply" not in out
    assert rows(conn) == [
        ("990105-1", "2099-01-07", None),
        ("990105-2", "2099-01-05", None),
        ("990105-3", "2099-01-06", "2099-01-09"),
    ]
    notes = conn.execute("SELECT note FROM todo_events WHERE action = 'scheduled'").fetchall()
    assert [row[0] for row in notes] == ["rescheduled", "rescheduled"]
    assert "nothing to move" in invoke("plan", journal=journal)[1]


def test_plan_lists_conflicts(journal: Path, conn: sqlite3.Connection) -> None:
    for todo_id in ("990105-1", "990105-2"):
        assert invoke("todo", "edit", todo_id, "--due", "2099-01-05", journal=journal)[0] == 0
    out = invoke("plan", journal=journal)[1]
    assert "conflicts" in out and "990105-2  due 2099-01-05  B" in out


def test_postpone(journal: Path, conn: sqlite3.Connection) -> None:
    code, out, err = invoke("todo", "postpone", "990105-1", journal=journal)
    assert code == 0, err
    assert "[990105-1] planned 2099-01-06 (was 2099-01-05)" in out
    code, out, err = invoke("todo", "postpone", "990105-2", journal=journal)
    assert "planned 2099-01-07" in out
    code, out, err = invoke("todo", "postpone", "990105-3", "--to", "2099-01-06", journal=journal)
    assert code == 0 and "warning: 2099-01-06 has 2" in err
    assert [row[2] for row in rows(conn)] == [None, None, "2099-01-09"]
    note = conn.execute("SELECT note FROM todo_events ORDER BY id DESC LIMIT 1").fetchone()[0]
    assert note == "postponed"


@pytest.mark.parametrize(
    ("args", "message"),
    [
        (("990105-3", "--to", "2099-01-12"), "after due date"),
        (("990105-3", "--to", "2000-01-01"), "past"),
        (("990105-4",), "No todo"),
    ],
)
def test_postpone_rejects(
    journal: Path, conn: sqlite3.Connection, args: tuple[str, ...], message: str
) -> None:
    before = rows(conn)
    code, _, err = invoke("todo", "postpone", *args, journal=journal)
    assert code in (1, 2) and message in err
    assert rows(conn) == before


def test_postpone_needs_a_free_day_before_due_and_an_open_todo(
    journal: Path, conn: sqlite3.Connection
) -> None:
    assert invoke("todo", "edit", "990105-3", "--due", "2099-01-05", journal=journal)[0] == 0
    code, _, err = invoke("todo", "postpone", "990105-3", journal=journal)
    assert code == 1 and "No free workday" in err
    assert invoke("todo", "edit", "990105-1", "--status", "done", journal=journal)[0] == 0
    code, _, err = invoke("todo", "postpone", "990105-1", journal=journal)
    assert code == 1 and "not open" in err


def test_apply_alongside_adds_never_overfills_by_moving(
    journal: Path, conn: sqlite3.Connection
) -> None:
    cfg = load_config(journal)
    errors: list[BaseException] = []

    def run(number: int) -> None:
        try:
            with closing(connect(journal / "dayledger.db")) as own:
                if number % 2:
                    reschedule(own, cfg, MON, apply=True)
                else:
                    parsed = parse_entry(f"TODO: {number} plan:2099-01-06")
                    add_entry(own, cfg, parsed, cfg.parse_datetime(AT))
        except BaseException as exc:
            errors.append(exc)

    threads = [threading.Thread(target=run, args=(n,)) for n in range(8)]
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join()
    assert errors == []
    reschedule(conn, cfg, MON, apply=True)
    assert overloaded_days(conn, cfg, MON) == []
