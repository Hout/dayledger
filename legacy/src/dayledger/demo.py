"""Sample data for the demo mode, dated relative to the moment of seeding."""

from __future__ import annotations

import sqlite3
from dataclasses import replace
from datetime import datetime, time, timedelta
from typing import NamedTuple

from .config import Config
from .db import add_entry, edit_todo
from .parse import parse_entry


class Todo(NamedTuple):
    """State of one TODO line; due, plan and closed_ago are days relative to today.

    A todo without a plan is planned on its due date.
    """

    due: int | None
    priority: str = "normal"
    status: str = "open"
    closed_ago: int = 0
    plan: int | None = None


class Entry(NamedTuple):
    days_ago: int
    clock: str  # HH:MM; ignored for today, which is stamped with the current time
    text: str
    todos: tuple[Todo, ...] = ()  # one per TODO line, in order


# Oldest first, so that entry numbers follow the dates.
ENTRIES = (
    Entry(
        27,
        "09:00",
        "Kickoff for the #garden redesign.\nTODO: Measure the back yard #garden",
        (Todo(-20, status="done", closed_ago=10),),
    ),
    Entry(26, "18:20", "Ran 5 km along the Dommel. Knees fine. #running"),
    Entry(
        24,
        "11:05",
        "Bike makes a clicking noise in low gear. #bike\nTODO: Book a bike service #bike",
        (Todo(-9, "high"),),
    ),
    Entry(23, "20:40", "Finished “The Left Hand of Darkness” 📚 #reading"),
    Entry(
        21,
        "08:15",
        "Stand-up: release moved a week. #work\nTODO: Update the release notes #work",
        (Todo(-14, status="done", closed_ago=3),),
    ),
    Entry(
        20,
        "19:30",
        "Tried the mushroom risotto. Needs more stock and less salt. #cooking",
    ),
    Entry(
        18,
        "10:00",
        "Ideas for the summer trip: Ardennes, Wadden islands or Harz. #travel\n"
        "TODO: Compare cabins in the Ardennes #travel",
        (Todo(None, "low", plan=3),),
    ),
    Entry(
        17,
        "14:45",
        "Call with the insurer, they want photos of the fence. #home\n"
        "TODO: Send fence photos to the insurer #home",
        (Todo(-4, "high"),),
    ),
    Entry(16, "21:10", "Slept badly. No screens after ten this week."),
    Entry(
        14,
        "09:30",
        "Sprint planning #work\n"
        "- search gets priority\n"
        "- export can wait\n"
        "TODO: Sketch the search filters #work\n"
        "TODO: Ask Sam about test data #work",
        (Todo(5), Todo(-7, "low", "cancelled", closed_ago=6)),
    ),
    Entry(13, "17:55", "Repotted the basil and the mint. #garden"),
    Entry(
        12,
        "12:30",
        "Lunch with Noor. They recommended a ceramics course. #friends\n"
        "TODO: Look up the ceramics course",
        (Todo(None, plan=-5),),
    ),
    Entry(
        11,
        "08:50",
        "Dentist says all good, next check in six months. #health",
    ),
    Entry(
        10,
        "16:20",
        "Quarterly numbers are in. #work\nTODO: File the VAT return #admin",
        (Todo(-2, "high"),),
    ),
    Entry(9, "19:00", "First outdoor swim of the year, cold but worth it."),
    Entry(
        8,
        "13:10",
        "Library books are nearly due. #reading\nTODO: Return the library books #reading",
        (Todo(0),),
    ),
    Entry(7, "22:05", "Weekly review: too many meetings, one good walk. #review"),
    Entry(
        6,
        "10:40",
        "Kitchen tap is dripping again. #home\nTODO: Replace the tap washer #home",
        (Todo(2),),
    ),
    Entry(
        5,
        "18:45",
        "Crêpes for dinner; café-style, with apple. #cooking",
    ),
    Entry(
        4,
        "09:20",
        "Birthday plans for Robin 🎂 #friends\n"
        "TODO: Order the cake #friends\n"
        "TODO: Pick up candles #friends",
        (Todo(9), Todo(None, "low")),
    ),
    Entry(3, "15:00", "Pairing session cleared the flaky test. #work"),
    Entry(
        2,
        "20:15",
        "Train tickets get pricier next week. #travel\nTODO: Book the train tickets #travel",
        (Todo(0, "high"),),
    ),
    Entry(1, "08:05", "Frost on the car this morning. Left early."),
    Entry(
        1,
        "17:30",
        "Groceries sorted for the weekend. #home\nTODO: Water the plants #garden",
        (Todo(0, status="done"),),
    ),
    Entry(
        0,
        "00:00",
        "Welcome to the demo journal. Edit or delete any entry, and close or cancel todos.\n"
        "Nothing here is kept. #demo\nTODO: Try closing this todo #demo",
        (Todo(3),),
    ),
)


def seed(conn: sqlite3.Connection, cfg: Config, now: datetime) -> None:
    """Fill an empty database with sample entries and todos."""
    now = now.astimezone(cfg.tz)
    today = now.date()
    # The sample entries are all there is; completions in the demo itself do log.
    cfg = replace(cfg, done_entry=False)

    def moment(days_ago: int, clock: str) -> datetime:
        if days_ago == 0:
            return now
        day = today - timedelta(days=days_ago)
        return datetime.combine(day, time.fromisoformat(clock), tzinfo=cfg.tz)

    for entry in ENTRIES:
        written = moment(entry.days_ago, entry.clock)
        _, rows, _ = add_entry(conn, cfg, parse_entry(entry.text), written)
        for row, todo in zip(rows, entry.todos, strict=True):
            due = "none" if todo.due is None else today + timedelta(days=todo.due)
            plan = due if todo.plan is None else today + timedelta(days=todo.plan)
            edit_todo(
                conn, cfg, row["id"], due=due, scheduled=plan, priority=todo.priority, now=written
            )
            if todo.status != "open":
                closed = moment(todo.closed_ago, "17:45")
                edit_todo(conn, cfg, row["id"], status=todo.status, now=closed)
