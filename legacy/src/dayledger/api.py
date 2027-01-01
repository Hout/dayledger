"""Web API: routes, validation and handlers. No sockets."""

from __future__ import annotations

import hashlib
import json
import os
import re
import sqlite3
import sys
from collections import Counter
from collections.abc import Callable, Generator, Mapping
from contextlib import contextmanager
from dataclasses import asdict, dataclass
from datetime import date, datetime, timedelta
from functools import partial
from pathlib import Path
from typing import Literal
from urllib.parse import parse_qsl

from .config import PERIODS, Config, adjacent_periods, parse_utc, period_bounds
from .db import (
    SQLITE_MAX_INT,
    Match,
    add_entry,
    all_tags,
    backup_db,
    check_schema,
    default_backup_path,
    delete_entry,
    edit_entry,
    edit_todo,
    editor_entry_body,
    entry_times,
    entry_todos,
    export_markdown,
    get_entry,
    get_todo,
    list_deleted_entries,
    list_entries,
    list_todos,
    postpone_todo,
    rename_tags,
    rename_tags_with_backup,
    reschedule,
    restore_entry,
    todo_history,
    todo_mentions,
    todos_planned_between,
    workday_loads,
)
from .errors import (
    AmbiguousError,
    ConflictError,
    DatabaseError,
    InputError,
    JournalError,
    NotFoundError,
)
from .parse import normalize_tag, parse_entry
from .todos import Plan, changed_days
from .views import clean, entry_to_dict, escape_json, mention_to_dict, todo_to_dict

PREFIX = "/api/v1"
JSON_TYPE = "application/json; charset=utf-8"
DEFAULT_LIMIT = 20
STATUSES = ("open", "done", "cancelled")
PRIORITIES = ("low", "normal", "high")
# A "%" that does not start a two-digit escape.
_BAD_PERCENT_RE = re.compile(r"%(?![0-9A-Fa-f]{2})")


@dataclass(frozen=True)
class Response:
    status: int
    body: bytes
    content_type: str = JSON_TYPE
    headers: tuple[tuple[str, str], ...] = ()


def json_response(
    data: object, status: int = 200, headers: tuple[tuple[str, str], ...] = ()
) -> Response:
    text = escape_json(json.dumps(data, ensure_ascii=False))
    return Response(status, text.encode("utf-8"), headers=headers)


def error(
    status: int, code: str, message: str, headers: tuple[tuple[str, str], ...] = ()
) -> Response:
    return json_response({"error": {"code": code, "message": message}}, status, headers)


# First match wins, so subclasses come before their bases.
_ERRORS: tuple[tuple[type[Exception], int, str], ...] = (
    (ConflictError, 409, "conflict"),
    (NotFoundError, 404, "not_found"),
    (AmbiguousError, 404, "not_found"),
    (DatabaseError, 503, "database"),
    (JournalError, 400, "input"),
    (sqlite3.Error, 503, "database"),
)


def error_response(exc: Exception) -> Response:
    for kind, status, code in _ERRORS:
        if isinstance(exc, kind):
            return error(status, code, str(exc))
    # The message may quote journal text, so only the type is printed.
    sys.stderr.write(f"error: unexpected {type(exc).__name__} while handling a request\n")
    return error(500, "internal", "Internal error")


@dataclass(frozen=True)
class Call:
    conn: sqlite3.Connection
    cfg: Config
    params: dict[str, str]
    args: tuple[str, ...]
    now: datetime
    data: dict[str, str | None]


def parse_query(query: str, allowed: frozenset[str]) -> dict[str, str]:
    if not query.isascii() or _BAD_PERCENT_RE.search(query):
        raise InputError("Invalid percent-encoding in query")
    try:
        pairs = parse_qsl(query, keep_blank_values=True, errors="strict", max_num_fields=20)
    except ValueError as exc:
        raise InputError("Invalid query string") from exc
    params: dict[str, str] = {}
    for name, value in pairs:
        if name not in allowed:
            raise InputError(f"Unknown query parameter {name!r}")
        if name in params:
            raise InputError(f"Query parameter {name!r} given twice")
        params[name] = value
    return params


def _parse_body(
    body: bytes, fields: frozenset[str], nullable: frozenset[str]
) -> dict[str, str | None]:
    """Decode a JSON object of known string fields; an empty body has none."""
    if not body:
        return {}
    try:
        data = json.loads(body.decode("utf-8"))
    except (ValueError, RecursionError) as exc:
        raise InputError("Body is not valid UTF-8 JSON") from exc
    if not isinstance(data, dict):
        raise InputError("Body must be a JSON object")
    for name, value in data.items():
        if name not in fields:
            raise InputError(f"Unknown field {name!r}")
        _check_field(name, value, nullable=name in nullable)
    return data


def _check_field(name: str, value: object, *, nullable: bool) -> None:
    if value is None and nullable:
        return
    if not isinstance(value, str):
        raise InputError(f"{name} must be a string")
    # SQLite stops at NUL; lone surrogates cannot be stored.
    if "\0" in value:
        raise InputError(f"{name} must not contain NUL characters")
    try:
        value.encode("utf-8")
    except UnicodeEncodeError as exc:
        raise InputError(f"{name} is not valid UTF-8") from exc


def _require_change(data: dict[str, str | None], bases: frozenset[str]) -> None:
    if not data.keys() - bases:
        raise InputError("Nothing to change")


def _require_base(data: dict[str, str | None], base: str) -> None:
    if "text" in data and base not in data:
        raise InputError(f"text needs {base}")


def _limit(params: dict[str, str]) -> int:
    """Parse limit (0 = all), capped at SQLite's integer range."""
    text = params.get("limit")
    if text is None:
        return DEFAULT_LIMIT
    if not re.fullmatch(r"[0-9]+", text):
        raise InputError("limit must be an integer >= 0")
    digits = text.lstrip("0")
    if not digits or len(digits) > len(str(SQLITE_MAX_INT)):
        return SQLITE_MAX_INT
    return min(int(digits), SQLITE_MAX_INT)


def _flag(params: dict[str, str], name: str) -> bool:
    value = params.get(name, "false")
    if value not in {"true", "false", "1", "0"}:
        raise InputError(f"{name} must be true or false")
    return value in {"true", "1"}


def _match(params: dict[str, str]) -> Match:
    """The text and tag filters; several tags are separated by commas."""

    def names(key: str) -> tuple[str, ...]:
        return tuple(params[key].split(",")) if key in params else ()

    return Match(
        text=params.get("q"),
        tags=names("tag"),
        not_tags=names("not_tag"),
        untagged=_flag(params, "untagged"),
    )


def _choice(values: Mapping[str, str | None], name: str, allowed: tuple[str, ...]) -> str | None:
    value = values.get(name)
    if name in values and value is None:
        raise InputError(f"{name} must be a string")
    if value is not None and value not in allowed:
        raise InputError(f"{name} must be one of: {', '.join(allowed)}")
    return value


def _iso_date(call: Call, name: str) -> date | None:
    text = call.params.get(name)
    return None if text is None else call.cfg.parse_iso_date(text)


def _datetime_display(cfg: Config, utc_text: str | None) -> str | None:
    return None if utc_text is None else clean(cfg.fmt_datetime(parse_utc(utc_text)))


def _date_display(cfg: Config, iso_date: str | None) -> str | None:
    return None if iso_date is None else clean(cfg.fmt_date(iso_date))


def _todo_view(cfg: Config, row: sqlite3.Row) -> dict[str, object]:
    return {
        **todo_to_dict(row),
        "text_display": clean(row["text"]),
        "due_display": _date_display(cfg, row["due"]),
        "scheduled_display": _date_display(cfg, row["scheduled"]),
        "blocked_display": None if row["blocked"] is None else clean(row["blocked"]),
    }


def _completed_view(cfg: Config, row: sqlite3.Row) -> dict[str, object]:
    local = parse_utc(row["completed_at"]).astimezone(cfg.tz)
    return {
        **_todo_view(cfg, row),
        "completed_at": row["completed_at"],
        "completed_day": _day_label(cfg, local.date()),
        "completed_time": local.strftime("%H:%M"),
    }


def _blocked_view(cfg: Config, row: sqlite3.Row) -> dict[str, object]:
    return {**_todo_view(cfg, row), "blocked_since": row["blocked_since"]}


def _entry_view(call: Call, row: sqlite3.Row) -> dict[str, object]:
    cfg = call.cfg
    todos = entry_todos(call.conn, row["id"])
    local = parse_utc(row["created_at"]).astimezone(cfg.tz)
    editable = editor_entry_body(cfg, row["body"], todos)
    return {
        **entry_to_dict(call.conn, row, todos),
        "created_display": _datetime_display(cfg, row["created_at"]),
        "display_date": local.date().isoformat(),
        "display_day": clean(f"{local.strftime('%A')} {cfg.fmt_date(local.date())}"),
        "display_time": local.strftime("%H:%M"),
        "body_display": clean(row["body"]),
        "editable_body": editable,
        "editable_body_display": clean(editable),
        "todos": [_todo_view(cfg, todo) for todo in todos],
        "deleted_display": _datetime_display(cfg, row["deleted_at"]),
    }


def _listing(items: list[dict[str, object]], *, has_more: bool = False) -> Response:
    return json_response({"items": items, "has_more": has_more})


def _page(
    call: Call,
    fetch: Callable[[int], list[sqlite3.Row]],
    view: Callable[[sqlite3.Row], dict[str, object]] | None = None,
) -> Response:
    """Fetch one row more than asked for, to tell whether there are more."""
    limit = _limit(call.params)
    rows = fetch(min(limit + 1, SQLITE_MAX_INT))
    view = view or partial(_entry_view, call)
    return _listing([view(row) for row in rows[:limit]], has_more=len(rows) > limit)


def get_meta(call: Call) -> Response:
    cfg = call.cfg
    # Tells the page whose drafts it holds, without naming the directory.
    journal = hashlib.sha256(os.fsencode(cfg.data_dir.resolve())).hexdigest()[:16]
    today = call.now.astimezone(cfg.tz).date()
    return json_response(
        {
            "journal": journal,
            "today": today.isoformat(),
            "today_display": clean(cfg.fmt_date(today)),
            "zone": cfg.tz_name,
            "date_format": cfg.date_format,
            "datetime_format": cfg.datetime_format,
            "default_priority": cfg.default_priority,
            "default_due_working_days": cfg.default_due_working_days,
            "default_plan_working_days": cfg.default_plan_working_days,
            "max_per_workday": cfg.max_per_workday,
            "working_days": sorted(cfg.working_days),
            "holidays": sorted(
                [day.isoformat() for day in cfg.holidays]
                + [f"{month:02}-{day:02}" for month, day in cfg.yearly_holidays]
            ),
        }
    )


def get_entries(call: Call) -> Response:
    params = call.params
    on_date = _iso_date(call, "date")
    start = _iso_date(call, "from")
    end = _iso_date(call, "to")
    match = _match(params)
    after = call.cfg.local_day_bounds_utc(start)[0] if start else None
    before = call.cfg.local_day_bounds_utc(end)[1] if end else None
    return _page(
        call,
        lambda limit: list_entries(
            call.conn,
            on_date=on_date,
            created_after_utc=after,
            created_before_utc=before,
            match=match,
            limit=limit,
        ),
    )


def _day_label(cfg: Config, day: date) -> str:
    return clean(f"{day.strftime('%A')} {cfg.fmt_date(day)}")


def _period_label(cfg: Config, period: str, start: date, end: date) -> str:
    if period == "day":
        return _day_label(cfg, start)
    if period == "month":
        return clean(f"{start.strftime('%B')} {start.year}")
    week = start.isocalendar().week
    return clean(f"Week {week} · {cfg.fmt_date(start)} – {cfg.fmt_date(end)}")


def _day_limit(cfg: Config, day: date) -> int | None:
    return (cfg.max_per_workday or None) if cfg.is_working_day(day) else None


def get_overview(call: Call) -> Response:
    cfg = call.cfg
    period = _choice(call.params, "period", PERIODS)
    if period is None:
        raise InputError("period is required")
    today = call.now.astimezone(cfg.tz).date()
    anchor = _iso_date(call, "date") or today
    start, end = period_bounds(period, anchor)
    before, after = adjacent_periods(period, anchor)
    match = _match(call.params)
    since = cfg.local_day_bounds_utc(start)[0]
    until = cfg.local_day_bounds_utc(end)[1]

    # Days are those of the configured zone, as in the entry list.
    times = entry_times(call.conn, after_utc=since, before_utc=until, match=match)
    entries = Counter(parse_utc(at).astimezone(cfg.tz).date() for at in times)
    rows = todos_planned_between(call.conn, start, end, match=match)
    planned: dict[str, list[dict[str, object]]] = {}
    for row in rows:
        planned.setdefault(row["scheduled"] or row["due"], []).append(_todo_view(cfg, row))
    # Unfiltered: a day is as full as it is.
    loads = workday_loads(call.conn, cfg, today)

    days = []
    for offset in range((end - start).days + 1):
        day = start + timedelta(days=offset)
        days.append(
            {
                "date": day.isoformat(),
                "weekday": day.weekday(),
                "number": day.day,
                "week": day.isocalendar().week,
                "label": _day_label(cfg, day),
                "short_display": clean(f"{day.strftime('%a')} {day.day}"),
                "entries": entries[day],
                "todos": planned.get(day.isoformat(), []),
                "load": loads[day] if day >= today else None,
                "limit": _day_limit(cfg, day),
            }
        )
    return json_response(
        {
            "period": period,
            "start": start.isoformat(),
            "end": end.isoformat(),
            "label": _period_label(cfg, period, start, end),
            "current": start <= today <= end,
            "prev": before and before.isoformat(),
            "next": after and after.isoformat(),
            "totals": {
                "entries": len(times),
                "planned": len(rows),
                "planned_open": sum(row["status"] == "open" for row in rows),
                "completed": len(
                    list_todos(
                        call.conn,
                        match=match,
                        completed=True,
                        completed_after_utc=since,
                        completed_before_utc=until,
                    )
                ),
                # As of today, whatever the period.
                "overdue": len(list_todos(call.conn, match=match, overdue=True, today=today)),
                "slipped": len(list_todos(call.conn, match=match, slipped=True, today=today)),
            },
            "days": days,
        }
    )


def get_deleted(call: Call) -> Response:
    return _page(call, lambda limit: list_deleted_entries(call.conn, limit=limit))


def get_one_entry(call: Call) -> Response:
    return json_response(_entry_view(call, get_entry(call.conn, int(call.args[0]))))


def _completed_filters(call: Call, status: str | None) -> tuple[bool, str | None, str | None]:
    """Return (completed, after, before); from and to are completion days."""
    completed = _flag(call.params, "completed")
    start, end = _iso_date(call, "from"), _iso_date(call, "to")
    if not completed and (start or end):
        raise InputError("from and to need completed=true")
    if completed and status not in (None, "done"):
        raise InputError("completed lists done todos only")
    after = call.cfg.local_day_bounds_utc(start)[0] if start else None
    before = call.cfg.local_day_bounds_utc(end)[1] if end else None
    return completed, after, before


def get_todos(call: Call) -> Response:
    params = call.params
    status = _choice(params, "status", STATUSES)
    completed, after, before = _completed_filters(call, status)
    blocked = _flag(params, "blocked")
    if completed and blocked:
        raise InputError("blocked cannot be combined with completed")
    plain = _blocked_view if blocked else _todo_view
    view = partial(_completed_view if completed else plain, call.cfg)
    fetch = partial(
        list_todos,
        call.conn,
        status=status,
        match=_match(params),
        priority=_choice(params, "priority", PRIORITIES),
        due_before=_iso_date(call, "due_before"),
        due_after=_iso_date(call, "due_after"),
        overdue=_flag(params, "overdue"),
        no_due=_flag(params, "no_due"),
        slipped=_flag(params, "slipped"),
        completed=completed,
        blocked=blocked,
        completed_after_utc=after,
        completed_before_utc=before,
        today=call.now.astimezone(call.cfg.tz).date(),
    )
    return _page(call, lambda limit: fetch(limit=limit), view)


def get_one_todo(call: Call) -> Response:
    return json_response(_todo_view(call.cfg, get_todo(call.conn, call.args[0])))


def _event_view(cfg: Config, event: sqlite3.Row) -> dict[str, object]:
    def display(value: str | None) -> str | None:
        if value is None:
            return None
        is_date = event["action"] in ("due", "scheduled")
        return _date_display(cfg, value) if is_date else clean(value)

    return {
        "at": event["at"],
        "at_display": _datetime_display(cfg, event["at"]),
        "action": event["action"],
        "old_value": event["old_value"],
        "old_display": display(event["old_value"]),
        "new_value": event["new_value"],
        "new_display": display(event["new_value"]),
        "note": event["note"],
        "note_display": None if event["note"] is None else clean(event["note"]),
    }


def get_mentions(call: Call) -> Response:
    items = []
    for item in todo_mentions(call.conn, call.args[0]):
        data = mention_to_dict(item)
        data["created_display"] = _datetime_display(call.cfg, item.row["created_at"])
        data["text_display"] = clean(item.text)
        items.append(data)
    return _listing(items)


def get_history(call: Call) -> Response:
    events = todo_history(call.conn, call.args[0])
    return _listing([_event_view(call.cfg, event) for event in events])


def get_tags(call: Call) -> Response:
    return _listing([{"tag": r["tag"], "count": r["count"]} for r in all_tags(call.conn)])


def post_tag_rename(call: Call) -> Response:
    """Rename or merge a tag; with dry_run, only report what would change."""
    data = call.data
    old, new = data.get("old"), data.get("new")
    if old is None or new is None:
        raise InputError("old and new are required")
    old, new = normalize_tag(old), normalize_tag(new)
    merge = _choice(data, "merge", ("true", "false")) == "true"
    backup = None
    if _choice(data, "dry_run", ("true", "false")) == "true":
        result = rename_tags(call.conn, old, new, merge=merge, dry_run=True)
    else:
        result, path = rename_tags_with_backup(
            call.conn, call.cfg, old, new, merge=merge, now=call.now
        )
        backup = _shown_path(path)
    return json_response({"old": old, "new": new, **asdict(result), "backup": backup})


def _plan_args(values: Mapping[str, str | None]) -> tuple[frozenset[str], bool]:
    keep = values.get("keep") or ""
    unfinished = _choice(values, "unfinished", ("true", "false")) == "true"
    return frozenset(item for item in keep.split(",") if item), unfinished


def _plan_version(plan: Plan) -> str:
    """Identifies what applying would do."""
    changes = [[move.id, str(move.old), str(move.new)] for move in plan.moves]
    return hashlib.sha256(json.dumps(changes).encode()).hexdigest()[:16]


def _plan_view(call: Call, plan: Plan) -> dict[str, object]:
    cfg = call.cfg

    def todo(todo_id: str) -> dict[str, object]:
        return _todo_view(cfg, get_todo(call.conn, todo_id, include_deleted=True))

    return {
        "version": _plan_version(plan),
        "moves": [
            {
                **todo(move.id),
                "old": move.old.isoformat(),
                "old_display": _date_display(cfg, move.old.isoformat()),
                "new": move.new.isoformat(),
                "new_display": _date_display(cfg, move.new.isoformat()),
            }
            for move in plan.moves
        ],
        "conflicts": [todo(todo_id) for todo_id, _ in plan.conflicts],
        "days": [
            {
                "date": day.isoformat(),
                "label": _day_label(cfg, day),
                "before": before,
                "after": after,
                "limit": limit,
            }
            for day, before, after, limit in changed_days(plan, cfg)
        ],
    }


def get_plan(call: Call) -> Response:
    keep, unfinished = _plan_args(call.params)
    today = call.now.astimezone(call.cfg.tz).date()
    plan = reschedule(call.conn, call.cfg, today, keep=keep, unfinished=unfinished)
    return json_response(_plan_view(call, plan))


def post_plan(call: Call) -> Response:
    """Apply the previewed plan; refuse if it would now do something else."""
    version = call.data.get("version")
    if version is None:
        raise InputError("version is required")
    keep, unfinished = _plan_args(call.data)

    def check(plan: Plan) -> None:
        if _plan_version(plan) != version:
            raise ConflictError("The todos changed since the preview")

    today = call.now.astimezone(call.cfg.tz).date()
    plan = reschedule(
        call.conn, call.cfg, today, keep=keep, unfinished=unfinished, apply=True, check=check
    )
    with _snapshot(call.conn):
        return json_response(_plan_view(call, plan))


def post_postpone(call: Call) -> Response:
    todo_id = call.args[0]
    to = call.data.get("to")
    today = call.now.astimezone(call.cfg.tz).date()
    day = None if to is None else call.cfg.parse_iso_date(to)
    postpone_todo(call.conn, call.cfg, todo_id, today, day)
    return _saved_todo(call, todo_id)


def get_export(call: Call) -> Response:
    content = export_markdown(call.conn, call.cfg)
    return Response(200, content.encode("utf-8"), "text/markdown; charset=utf-8")


def post_entry(call: Call) -> Response:
    text = call.data.get("text")
    if text is None or not text.strip():
        raise InputError("Entry text is required")
    tz = call.data.get("tz")
    cfg = call.cfg if tz is None else call.cfg.with_zone(tz)
    at = call.data.get("at")
    today = call.now.astimezone(cfg.tz).date()
    when = call.now.astimezone(cfg.tz) if at is None else cfg.parse_datetime(at, today)
    notes: list[str] = []
    entry_id, _, _ = add_entry(call.conn, cfg, parse_entry(text), when, today=today, notes=notes)
    return _saved_entry(call, entry_id, status=201, notes=notes)


def _saved_entry(
    call: Call, entry_id: int, status: int = 200, notes: list[str] | None = None
) -> Response:
    """Answer a write with the entry as now stored."""
    with _snapshot(call.conn):
        # Another process may have deleted it already; the write still succeeded.
        row = get_entry(call.conn, entry_id, include_deleted=True)
        view = _entry_view(call, row)
        if notes is not None:
            view["warnings"] = [clean(note) for note in notes]
        return json_response(view, status)


def patch_entry(call: Call) -> Response:
    data = call.data
    _require_change(data, frozenset({"base_body"}))
    _require_base(data, "base_body")
    entry_id = int(call.args[0])
    notes: list[str] = []
    edit_entry(
        call.conn,
        call.cfg,
        entry_id,
        text=data.get("text"),
        at=data.get("at"),
        tz=data.get("tz"),
        editor_base=data.get("base_body"),
        today=call.now.astimezone(call.cfg.tz).date(),
        notes=notes,
    )
    return _saved_entry(call, entry_id, notes=notes)


def remove_entry(call: Call) -> Response:
    entry_id = int(call.args[0])
    hidden = delete_entry(call.conn, entry_id)
    return json_response({"id": entry_id, "todos_hidden": hidden})


def post_restore(call: Call) -> Response:
    entry_id = int(call.args[0])
    restore_entry(call.conn, entry_id)
    return _saved_entry(call, entry_id)


def _due_value(call: Call) -> date | Literal["auto", "none"] | None:
    """Absent: unchanged. null clears, 'auto' recomputes, otherwise an ISO date."""
    if "due" not in call.data:
        return None
    due = call.data["due"]
    if due is None:
        return "none"
    return "auto" if due == "auto" else call.cfg.parse_iso_date(due)


def _plan_value(call: Call) -> date | Literal["auto", "none"] | None:
    """As _due_value, for the planned day."""
    if "scheduled" not in call.data:
        return None
    value = call.data["scheduled"]
    if value is None:
        return "none"
    return "auto" if value == "auto" else call.cfg.parse_iso_date(value)


def _saved_todo(call: Call, todo_id: str) -> Response:
    with _snapshot(call.conn):
        # As in _saved_entry: a deletion since the write does not undo it.
        row = get_todo(call.conn, todo_id, include_deleted=True)
        return json_response(_todo_view(call.cfg, row))


def patch_todo(call: Call) -> Response:
    data = call.data
    _require_change(data, frozenset({"base_text"}))
    _require_base(data, "base_text")
    todo_id = call.args[0]
    reason = data.get("blocked")
    edit_todo(
        call.conn,
        call.cfg,
        todo_id,
        status=_choice(data, "status", STATUSES),
        due=_due_value(call),
        scheduled=_plan_value(call),
        priority=_choice(data, "priority", PRIORITIES),
        text=data.get("text"),
        note=data.get("note"),
        block=reason,
        unblock="blocked" in data and reason is None,
        now=call.now,
        today=call.now.astimezone(call.cfg.tz).date(),
        base_text=data.get("base_text"),
    )
    return _saved_todo(call, todo_id)


def post_backup(call: Call) -> Response:
    target = default_backup_path(call.cfg, call.now)
    if os.path.lexists(target):
        raise ConflictError("A backup made this second already exists; try again")
    backup_db(call.conn, target)
    return json_response({"path": _shown_path(target)}, 201)


def _shown_path(path: Path) -> str:
    # A directory name need not be UTF-8.
    return str(path.absolute()).encode("utf-8", "replace").decode("utf-8")


@dataclass(frozen=True)
class Route:
    method: str
    pattern: re.Pattern[str]
    handler: Callable[[Call], Response]
    params: frozenset[str]
    fields: frozenset[str]
    nullable: frozenset[str]


def _route(
    method: str,
    pattern: str,
    handler: Callable[[Call], Response],
    *names: str,
    nullable: tuple[str, ...] = (),
) -> Route:
    """names are the query parameters of a GET, or the body fields of a write."""
    params = frozenset(names if method == "GET" else ())
    fields = frozenset(() if method == "GET" else names)
    pattern_re = re.compile(PREFIX + pattern)
    return Route(method, pattern_re, handler, params, fields, frozenset(nullable))


_ENTRY = r"/entries/([0-9]{1,19})"
_TODO = r"/todos/([^/]+)"

ROUTES = (
    _route("GET", "/meta", get_meta),
    _route(
        "GET",
        "/entries",
        get_entries,
        *("date", "from", "to", "q", "tag", "not_tag", "untagged", "limit"),
    ),
    _route("GET", "/entries/deleted", get_deleted, "limit"),
    _route(
        "GET",
        "/overview",
        get_overview,
        *("period", "date", "q", "tag", "not_tag", "untagged"),
    ),
    _route("GET", _ENTRY, get_one_entry),
    _route(
        "GET",
        "/todos",
        get_todos,
        *("status", "priority", "due_before", "due_after", "overdue", "no_due", "slipped"),
        *("completed", "from", "to", "blocked"),
        *("q", "tag", "not_tag", "untagged", "limit"),
    ),
    _route("GET", _TODO, get_one_todo),
    _route("GET", _TODO + "/history", get_history),
    _route("GET", _TODO + "/mentions", get_mentions),
    _route("GET", "/tags", get_tags),
    _route("POST", "/tags/rename", post_tag_rename, "old", "new", "merge", "dry_run"),
    _route("GET", "/export", get_export),
    _route("POST", "/entries", post_entry, "text", "at", "tz"),
    _route("PATCH", _ENTRY, patch_entry, "text", "base_body", "at", "tz"),
    _route("DELETE", _ENTRY, remove_entry),
    _route("POST", _ENTRY + "/restore", post_restore),
    _route(
        "PATCH",
        _TODO,
        patch_todo,
        *("status", "priority", "due", "scheduled", "text", "base_text", "note", "blocked"),
        nullable=("due", "scheduled", "blocked"),
    ),
    _route("POST", _TODO + "/postpone", post_postpone, "to"),
    _route("GET", "/plan", get_plan, "keep", "unfinished"),
    _route("POST", "/plan", post_plan, "keep", "unfinished", "version"),
    _route("POST", "/backup", post_backup),
)


def _find_route(method: str, path: str) -> tuple[Route, tuple[str, ...]] | Response:
    allowed: list[str] = []
    for route in ROUTES:
        match = route.pattern.fullmatch(path)
        if match is None:
            continue
        if route.method == method:
            return route, match.groups()
        allowed.append(route.method)
    if allowed:
        allow = (("Allow", ", ".join(allowed)),)
        return error(405, "method_not_allowed", f"{method} is not allowed here", allow)
    return error(404, "not_found", "No such API route")


@contextmanager
def _snapshot(conn: sqlite3.Connection) -> Generator[None]:
    """One read transaction, so everything read in it is consistent."""
    conn.execute("BEGIN")
    try:
        check_schema(conn)
        yield
    finally:
        if conn.in_transaction:
            conn.execute("ROLLBACK")


def _run(route: Route, call: Call) -> Response:
    if route.method == "GET":
        with _snapshot(call.conn):
            return route.handler(call)
    # Writes open their own transaction, which checks the version again.
    check_schema(call.conn)
    return route.handler(call)


def handle(
    conn: sqlite3.Connection,
    cfg: Config,
    method: str,
    path: str,
    query: str,
    *,
    body: bytes = b"",
    now: datetime | None = None,
) -> Response:
    """Answer one already authorized API request."""
    try:
        found = _find_route(method, path)
        if isinstance(found, Response):
            return found
        route, args = found
        params = parse_query(query, route.params)
        # A GET has no fields, so any body it carries is ignored.
        data = {} if method == "GET" else _parse_body(body, route.fields, route.nullable)
        call = Call(conn, cfg, params, args, now or datetime.now(cfg.tz), data)
        return _run(route, call)
    except Exception as exc:
        return error_response(exc)
