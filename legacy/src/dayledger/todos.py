"""Todo ID validation and resolution, working-day due dates, and event helpers."""

from __future__ import annotations

import re
import sqlite3
from calendar import monthrange
from collections import Counter
from collections.abc import Callable, Iterable, Mapping
from contextlib import suppress
from dataclasses import dataclass
from datetime import date, timedelta

from .config import WEEKDAYS, Config, NotNearError
from .errors import AmbiguousError, InputError, NotFoundError

# Bounds what a user may choose; a huge ordinal would break numbering for that date.
ID_RE = re.compile(r"^\d{6}-[1-9]\d{0,5}$", re.ASCII)


def escape_like(text: str) -> str:
    """Escape LIKE wildcards; use with ESCAPE '\\'."""
    return text.replace("\\", "\\\\").replace("%", "\\%").replace("_", "\\_")


def add_working_days(start: date, count: int, is_working: Callable[[date], bool]) -> date:
    """Advance count working days, skipping the start day."""
    current = start
    remaining = count
    while remaining > 0:
        if current == date.max:
            raise InputError(f"Cannot compute due date: {start} is too close to {date.max}")
        current += timedelta(days=1)
        if is_working(current):
            remaining -= 1
    return current


def default_due(entry_local_date: date, cfg: Config) -> date | None:
    if cfg.default_due_working_days == 0:
        return None
    return add_working_days(entry_local_date, cfg.default_due_working_days, cfg.is_working_day)


def default_plan(entry_local_date: date, cfg: Config, due: date | None) -> date | None:
    """The planned day for a todo that names none; never after due."""
    if cfg.default_plan_working_days == 0:
        return None
    planned = add_working_days(entry_local_date, cfg.default_plan_working_days, cfg.is_working_day)
    return min(planned, due) if due else planned


_FULL_WEEKDAYS = {
    name: number
    for number, name in enumerate(
        ("monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday")
    )
}
_NUMBER_WORDS = {
    "a": 1,
    "an": 1,
    **{
        word: number
        for number, word in enumerate(
            "one two three four five six seven eight nine ten eleven twelve".split(), start=1
        )
    },
}
# Four digits at most, so that no count can make the workday walk run for long.
_SPAN_RE = re.compile(
    rf"(?:in-)?(?:(?P<digits>[1-9]\d{{0,3}})-?|(?P<word>{'|'.join(_NUMBER_WORDS)})-)"
    r"(?P<unit>workdays?|days?|weeks?|months?|years?|d|w|m|y)",
    re.ASCII,
)
# A date written after a space, which leaves it as todo text.
_SPACED_RE = re.compile(
    r"(?<!\S)(?P<key>due|plan|scheduled):\s*(?P<value>[^\s#:][^#:]*?)(?:\s+#[\w-]+)*\s*$",
    re.IGNORECASE,
)
DATE_WORDS = "today, tomorrow, day-after-tomorrow, mon..sun, 3d, 2w, 2m, 1y or 3-workdays"


def _add_months(start: date, count: int) -> date:
    """The same day number count months later, else the last day of that month."""
    years, month = divmod(start.month - 1 + count, 12)
    year = start.year + years
    if not date.min.year <= year <= date.max.year:
        raise OverflowError
    return date(year, month + 1, min(start.day, monthrange(year, month + 1)[1]))


def _subtract_working_days(start: date, count: int, is_working: Callable[[date], bool]) -> date:
    current = start
    remaining = count
    while remaining > 0:
        if current == date.min:
            raise InputError(f"Cannot compute a date: {start} is too close to {date.min}")
        current -= timedelta(days=1)
        if is_working(current):
            remaining -= 1
    return current


def _span_date(
    word: str, start: date, cfg: Config, sign: int = 1
) -> tuple[date, bool, bool] | None:
    """(day, warn on a day off, day number changed) for a span such as 2w or two-months.

    sign -1 counts back from start.
    """
    match = _SPAN_RE.fullmatch(word)
    if not match:
        return None
    count = int(match["digits"]) if match["digits"] else _NUMBER_WORDS[match["word"]]
    unit = match["unit"].removesuffix("s")
    if unit == "workday":
        walk = add_working_days if sign > 0 else _subtract_working_days
        return walk(start, count, cfg.is_working_day), False, False
    count *= sign
    try:
        if unit in ("d", "day"):
            return start + timedelta(days=count), True, False
        if unit in ("w", "week"):
            return start + timedelta(weeks=count), True, False
        day = _add_months(start, count * 12 if unit in ("y", "year") else count)
    except OverflowError as exc:
        raise InputError(f"Cannot compute a date {word} from {start}") from exc
    return day, True, day.day != start.day


def _workday_note(key: str, day: date, today: date, cfg: Config) -> str:
    kind = "holiday" if day.weekday() in cfg.working_days else f"{day:%A}"
    near: list[date] = []
    before = day
    while before > today:
        before -= timedelta(days=1)
        if cfg.is_working_day(before):
            near.append(before)
            break
    with suppress(InputError):
        near.append(add_working_days(day, 1, cfg.is_working_day))
    nearest = ", ".join(cfg.fmt_date(item) for item in near)
    return f"{key} {cfg.fmt_date(day)} is a {kind}, not a workday; nearest: {nearest}"


def _span_notes(
    key: str, found: tuple[date, bool, bool], start: date, today: date, cfg: Config
) -> list[str]:
    day, check_workday, clamped = found
    notes: list[str] = []
    if clamped:
        notes.append(
            f"{key} {cfg.fmt_date(day)}: {day:%B} has no day {start.day}, used the {_nth(day.day)}"
        )
    if check_workday and not cfg.is_working_day(day):
        notes.append(_workday_note(key, day, today, cfg))
    return notes


@dataclass(frozen=True)
class Shift:
    """A span to move a todo's own date by, back when negative."""

    span: str
    sign: int = 1

    def __post_init__(self) -> None:
        if not _SPAN_RE.fullmatch(self.span.lower()):
            raise InputError(f"Invalid shift {self.span!r}; use 3d, 2w, 1m, 1y or 3-workdays")


def shift_day(
    key: str, shift: Shift, start: date, today: date, cfg: Config
) -> tuple[date, list[str]]:
    """start moved by shift, and what to warn about; refuses a day before today."""
    found = _span_date(shift.span.lower(), start, cfg, shift.sign)
    assert found is not None
    day = found[0]
    if day < today:
        way = "back" if shift.sign < 0 else "on"
        hint = f"dayledger todo postpone <id> --to {shift.span}"
        raise InputError(
            f"Moving {key} {cfg.fmt_date(start)} {way} by {shift.span} gives "
            f"{cfg.fmt_date(day)}, which is in the past; to count from today use '{hint}'"
        )
    return day, _span_notes(key, found, start, today, cfg)


def resolve_day(key: str, value: str, today: date, cfg: Config) -> tuple[date | None, list[str]]:
    """A due: or plan: value, and what to warn about; relative days count from today."""
    word = value.lower()
    if word == "none":
        return None, []
    if word == "today":
        return today, []
    weekday = WEEKDAYS.get(word, _FULL_WEEKDAYS.get(word))
    if weekday is not None:
        return add_working_days(today, 1, lambda day: day.weekday() == weekday), []
    # parse_date takes ISO too, since a format with spaces cannot be typed in one token.
    try:
        return cfg.parse_date(value, today), []
    except InputError as exc:
        if isinstance(exc.__cause__, NotNearError):
            raise InputError(f"Invalid {key}:{value}: {exc.__cause__}") from exc
    if word in ("tomorrow", "day-after-tomorrow"):
        count = 1 if word == "tomorrow" else 2
        found = (add_working_days(today, count, lambda _: True), True, False)
    else:
        span = _span_date(word, today, cfg)
        if span is None:
            if word[:1] in ("+", "-") and _SPAN_RE.fullmatch(word[1:]):
                raise InputError(
                    f"Invalid {key}:{value}; a todo line cannot shift a date, "
                    f"use 'dayledger todo edit <id> --{key} {value}'"
                )
            raise InputError(
                f"Invalid {key}:{value}; use a date ({cfg.date_format} or YYYY-MM-DD), "
                f"{DATE_WORDS}, or none"
            )
        found = span
    return found[0], _span_notes(key, found, today, today, cfg)


def _nth(number: int) -> str:
    suffix = (
        "th" if 10 <= number % 100 <= 20 else {1: "st", 2: "nd", 3: "rd"}.get(number % 10, "th")
    )
    return f"{number}{suffix}"


def parse_line_date(key: str, value: str, today: date, cfg: Config) -> date | None:
    """resolve_day without the warnings."""
    return resolve_day(key, value, today, cfg)[0]


def spaced_date_note(text: str, today: date, cfg: Config) -> str | None:
    """A warning when text ends in 'due: two months' or alike, which sets no date."""
    match = _SPACED_RE.search(text)
    if not match:
        return None
    key = "plan" if match["key"].lower() == "scheduled" else match["key"].lower()
    value = "-".join(match["value"].split()).lower()
    try:
        parse_line_date(key, value, today, cfg)
    except InputError:
        return None
    return f"got no date from {match[0].strip()!r}; write {key}:{value}"


def check_plan(scheduled: str | None, due: str | None) -> None:
    """The planned day may not pass the deadline; both are canonical ISO dates."""
    if scheduled and due and scheduled > due:
        raise InputError(
            f"Plan date {scheduled} is after due date {due}; change the due date or the plan"
        )


def validate_explicit_id(todo_id: str, day_prefix: str) -> None:
    if not ID_RE.fullmatch(todo_id):
        raise InputError(f"Invalid todo ID {todo_id!r}; expected YYMMDD-N, N up to 999999")
    if todo_id.split("-", 1)[0] != day_prefix:
        raise InputError(
            f"Explicit todo ID {todo_id!r} does not match entry date prefix {day_prefix}"
        )


_PRIORITY_RANK = {"high": 0, "normal": 1, "low": 2}


@dataclass(frozen=True)
class Item:
    """An open todo as the planner sees it; day is scheduled, else due."""

    id: str
    day: date
    due: date | None
    priority: str


@dataclass(frozen=True)
class Move:
    id: str
    old: date
    new: date


@dataclass(frozen=True)
class Plan:
    moves: tuple[Move, ...]
    # (todo ID, day) of excess todos with no free workday up to their due date.
    conflicts: tuple[tuple[str, date], ...]
    before: Mapping[date, int]
    after: Mapping[date, int]


def free_workday(
    after: date, due: date | None, load: Mapping[date, int], cfg: Config
) -> date | None:
    """The first workday after the given one with room, no later than due."""
    day = after
    while day < (due or date.max):
        day = add_working_days(day, 1, cfg.is_working_day)
        if due and day > due:
            break
        if cfg.max_per_workday == 0 or load.get(day, 0) < cfg.max_per_workday:
            return day
    return None


def _excess(
    day: date, items: list[Item], today: date, cfg: Config, keep: frozenset[str], unfinished: bool
) -> list[Item]:
    """The todos of one day that should leave it."""
    limit = cfg.max_per_workday
    if unfinished and day == today:
        leaving = items
    elif limit == 0:
        leaving = []
    elif not cfg.is_working_day(day):
        # No limit on days off, but nothing overdue waits for one.
        leaving = [item for item in items if day == today and item.day < today]
    else:
        # Staying first: pinned, due by then, high priority, planned longest ago.
        ranked = sorted(
            items,
            key=lambda item: (
                item.id not in keep,
                not (item.due and item.due <= day),
                _PRIORITY_RANK[item.priority],
                item.day,
                item.id,
            ),
        )
        leaving = ranked[limit:]
    return [item for item in leaving if item.id not in keep]


def make_plan(
    items: Iterable[Item],
    today: date,
    cfg: Config,
    *,
    keep: frozenset[str] = frozenset(),
    unfinished: bool = False,
) -> Plan:
    """Move excess todos forward to free workdays; never past due, never pushing others out.

    Past days count as today. unfinished empties today, whatever the limit.
    """
    days: dict[date, list[Item]] = {}
    for item in items:
        days.setdefault(max(item.day, today), []).append(item)
    before = Counter({day: len(found) for day, found in days.items()})
    load = Counter(before)
    leaving = [
        (day, item)
        for day, found in days.items()
        for item in _excess(day, found, today, cfg, keep, unfinished)
    ]
    # Nearest deadlines choose first.
    leaving.sort(
        key=lambda pair: (
            pair[1].due or date.max,
            pair[1].day,
            _PRIORITY_RANK[pair[1].priority],
            pair[1].id,
        )
    )
    moves: list[Move] = []
    conflicts: list[tuple[str, date]] = []
    for day, item in leaving:
        target = free_workday(day, item.due, load, cfg)
        if target is None:
            conflicts.append((item.id, day))
            continue
        load[day] -= 1
        load[target] += 1
        moves.append(Move(item.id, item.day, target))
    return Plan(tuple(moves), tuple(conflicts), before, load)


def changed_days(plan: Plan, cfg: Config) -> list[tuple[date, int, int, int | None]]:
    """(day, load before, load after, limit) for days that are over the limit or change."""
    rows: list[tuple[date, int, int, int | None]] = []
    for day in sorted(set(plan.before) | set(plan.after)):
        old, new = plan.before.get(day, 0), plan.after.get(day, 0)
        limit = cfg.max_per_workday if cfg.is_working_day(day) else 0
        if old != new or (limit and old > limit):
            rows.append((day, old, new, limit or None))
    return rows


def resolve_todo_id(conn: sqlite3.Connection, query: str) -> str:
    """Exact ID first, then unique prefix."""
    query = query.strip()
    if not query:
        raise InputError("Todo ID is required")
    row = conn.execute(
        """SELECT t.id, e.deleted_at FROM todos t JOIN entries e ON e.id = t.entry_id
           WHERE t.id = ?""",
        (query,),
    ).fetchone()
    if row is not None:
        # A hidden todo still owns its ID; never fall through to a longer one.
        if row[1] is not None:
            raise NotFoundError(f"No todo matching {query!r}")
        return str(row[0])
    rows = conn.execute(
        """SELECT t.id FROM todos t JOIN entries e ON e.id = t.entry_id
           WHERE e.deleted_at IS NULL AND t.id LIKE ? ESCAPE '\\' ORDER BY t.id""",
        (escape_like(query) + "%",),
    ).fetchall()
    ids = [str(item[0]) for item in rows]
    if not ids:
        raise NotFoundError(f"No todo matching {query!r}")
    if len(ids) > 1:
        raise AmbiguousError(f"Ambiguous todo ID {query!r}: {', '.join(ids)}")
    return ids[0]


def created_event_value(
    status: str, due: str | None, priority: str, scheduled: str | None = None
) -> str:
    value = f"status={status} due={due or 'none'} priority={priority}"
    return f"{value} scheduled={scheduled}" if scheduled else value
