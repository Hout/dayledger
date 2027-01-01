"""SQLite storage, schema migrations, and repository operations."""

from __future__ import annotations

import os
import re
import sqlite3
import tempfile
import time
from collections import Counter
from collections.abc import Callable, Generator
from contextlib import closing, contextmanager, suppress
from dataclasses import dataclass, replace
from datetime import UTC, date, datetime
from pathlib import Path
from typing import Literal, NamedTuple

from .config import Config, has_year, parse_utc, utc_iso
from .day import Section, parse_day, render_day, trim_blank_lines
from .errors import (
    ConflictError,
    DatabaseError,
    DeletionsNeeded,
    InputError,
    NotFoundError,
)
from .parse import (
    TODO_RE,
    ParsedBlocker,
    ParsedClosing,
    ParsedEntry,
    ParsedTodo,
    annotate_body,
    extract_tags,
    parse_entry,
    rename_tag,
    split_todo_fields,
)
from .todos import (
    Item,
    Plan,
    Shift,
    check_plan,
    created_event_value,
    default_due,
    default_plan,
    escape_like,
    free_workday,
    make_plan,
    resolve_day,
    shift_day,
    spaced_date_note,
    validate_explicit_id,
)

SCHEMA_VERSION = 5
CHANGE_LOG_KEEP = 5000
SQLITE_MAX_INT = 2**63 - 1

# As created by migration 2; migration 3 rebuilds it, so it must stay as it was.
_TODO_EVENTS_TABLE_V3 = """CREATE TABLE todo_events (
        id INTEGER PRIMARY KEY,
        todo_id TEXT NOT NULL REFERENCES todos(id) ON DELETE RESTRICT,
        at TEXT NOT NULL,
        action TEXT NOT NULL CHECK (
            action IN ('created','status','due','scheduled','priority','note','text')
        ),
        old_value TEXT,
        new_value TEXT,
        note TEXT
    )"""

_TODO_EVENTS_TABLE = _TODO_EVENTS_TABLE_V3.replace(
    "'note','text'", "'note','text','blocked','unblocked'"
)
# Only an open todo can be blocked.
_BLOCKED_COLUMN = "blocked TEXT CHECK (blocked IS NULL OR status = 'open')"

# Columns whose change views care about, per logged table.
_LOGGED = {
    "entry": ("entries", ("created_at", "local_date", "body", "deleted_at")),
    "todo": ("todos", ("text", "status", "due", "scheduled", "priority", "blocked")),
}


def _change_log_statements() -> tuple[str, ...]:
    """Schema v5: triggers record every writer's changes; rows are never deleted by hand."""
    statements = [
        """CREATE TABLE change_log (
            seq INTEGER PRIMARY KEY AUTOINCREMENT,
            kind TEXT NOT NULL CHECK (kind IN ('entry','todo')),
            entity_id TEXT NOT NULL,
            op TEXT NOT NULL CHECK (op IN ('insert','update')),
            fields TEXT NOT NULL,
            at TEXT NOT NULL
        )""",
        """CREATE TABLE change_meta (
            one INTEGER PRIMARY KEY CHECK (one = 1),
            epoch TEXT NOT NULL,
            pruned_through INTEGER NOT NULL
        )""",
        "INSERT INTO change_meta VALUES (1, lower(hex(randomblob(8))), 0)",
        f"""CREATE TRIGGER change_log_prune AFTER INSERT ON change_log
            WHEN new.seq > {CHANGE_LOG_KEEP} BEGIN
            DELETE FROM change_log WHERE seq <= new.seq - {CHANGE_LOG_KEEP};
            UPDATE change_meta SET pruned_through = new.seq - {CHANGE_LOG_KEEP};
        END""",
    ]
    into = "INSERT INTO change_log (kind, entity_id, op, fields, at) "
    now = "strftime('%Y-%m-%dT%H:%M:%SZ', 'now')"
    for kind, (table, columns) in _LOGGED.items():
        differs = " OR ".join(f"old.{c} IS NOT new.{c}" for c in columns)
        names = " || ".join(f"iif(old.{c} IS NOT new.{c}, '{c},', '')" for c in columns)
        statements += [
            f"""CREATE TRIGGER change_log_{table}_insert AFTER INSERT ON {table} BEGIN
                {into}VALUES ('{kind}', new.id, 'insert', '', {now});
            END""",  # noqa: S608
            f"""CREATE TRIGGER change_log_{table}_update AFTER UPDATE ON {table}
                WHEN {differs} BEGIN
                {into}VALUES ('{kind}', new.id, 'update', rtrim({names}, ','), {now});
            END""",  # noqa: S608
        ]
    return tuple(statements)


SCHEMA_STATEMENTS = (
    """CREATE TABLE entries (
        id INTEGER PRIMARY KEY,
        created_at TEXT NOT NULL,
        tz TEXT NOT NULL,
        local_date TEXT NOT NULL,
        body TEXT NOT NULL CHECK (length(trim(body)) > 0),
        deleted_at TEXT
    )""",
    """CREATE TABLE entry_tags (
        entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
        tag TEXT NOT NULL,
        PRIMARY KEY (entry_id, tag)
    )""",
    """CREATE TABLE todos (
        id TEXT PRIMARY KEY,
        entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
        ordinal INTEGER NOT NULL CHECK (ordinal > 0),
        text TEXT NOT NULL,
        status TEXT NOT NULL CHECK (status IN ('open','done','cancelled')),
        due TEXT,
        priority TEXT NOT NULL CHECK (priority IN ('low','normal','high')),
        created_at TEXT NOT NULL,
        scheduled TEXT,
        """
    + _BLOCKED_COLUMN
    + """,
        UNIQUE (entry_id, ordinal)
    )""",
    """CREATE TABLE todo_tags (
        todo_id TEXT NOT NULL REFERENCES todos(id) ON DELETE CASCADE,
        tag TEXT NOT NULL,
        PRIMARY KEY (todo_id, tag)
    )""",
    _TODO_EVENTS_TABLE,
    "CREATE INDEX idx_entries_local_date ON entries(local_date)",
    "CREATE INDEX idx_entries_deleted_at ON entries(deleted_at)",
    "CREATE INDEX idx_entry_tags_tag ON entry_tags(tag)",
    "CREATE INDEX idx_todos_status ON todos(status)",
    "CREATE INDEX idx_todos_due ON todos(due)",
    "CREATE INDEX idx_todo_events_todo ON todo_events(todo_id)",
    "CREATE INDEX idx_todos_scheduled ON todos(scheduled)",
    *_change_log_statements(),
)


@dataclass(frozen=True)
class Match:
    """Text and tag filters; all of them must hold.

    Tags are not validated, so that every stored tag stays filterable.
    """

    text: str | None = None
    tags: tuple[str, ...] = ()
    not_tags: tuple[str, ...] = ()
    untagged: bool = False

    def __post_init__(self) -> None:
        for name in ("tags", "not_tags"):
            names = (tag.removeprefix("#").lower() for tag in getattr(self, name))
            object.__setattr__(self, name, tuple(dict.fromkeys(names)))
        if self.untagged and self.tags:
            raise InputError("untagged cannot be combined with a tag")


NO_FILTER = Match()

# Per filtered row: its tags, and where else searched text is looked for.
_ENTRY_TAGS = "SELECT 1 FROM entry_tags x WHERE x.entry_id = e.id"
_TODO_TAGS = "SELECT 1 FROM todo_tags x WHERE x.todo_id = t.id"
_ENTRY_TEXT = (
    "casefold(e.body) LIKE ? ESCAPE '\\' OR EXISTS (SELECT 1 FROM todos s "
    "WHERE s.entry_id = e.id AND casefold(s.text) LIKE ? ESCAPE '\\')"
)
_TODO_TEXT = (
    "casefold(t.text) LIKE ? ESCAPE '\\' OR EXISTS (SELECT 1 FROM todo_tags s "
    "WHERE s.todo_id = t.id AND casefold(s.tag) LIKE ? ESCAPE '\\')"
)


def _match_clauses(match: Match, kind: Literal["entry", "todo"]) -> tuple[list[str], list[object]]:
    """SQL conditions on entries (alias e) or todos (alias t)."""
    tags, text = (_ENTRY_TAGS, _ENTRY_TEXT) if kind == "entry" else (_TODO_TAGS, _TODO_TEXT)
    clauses: list[str] = []
    params: list[object] = []
    if match.text is not None:
        pattern = "%" + escape_like(match.text.casefold()) + "%"
        clauses.append(f"({text})")
        params += [pattern, pattern]
    for names, exists in ((match.tags, "EXISTS"), (match.not_tags, "NOT EXISTS")):
        for name in names:
            clauses.append(f"{exists} ({tags} AND x.tag = ?)")
            params.append(name)
    if match.untagged:
        clauses.append(f"NOT EXISTS ({tags})")
    return clauses, params


MIGRATIONS: dict[int, tuple[str, ...]] = {
    1: (
        "ALTER TABLE entries ADD COLUMN deleted_at TEXT",
        "CREATE INDEX idx_entries_deleted_at ON entries(deleted_at)",
    ),
    2: (
        "ALTER TABLE todos ADD COLUMN scheduled TEXT",
        "CREATE INDEX idx_todos_scheduled ON todos(scheduled)",
        # A CHECK constraint cannot be altered, so the table is rebuilt.
        "ALTER TABLE todo_events RENAME TO todo_events_old",
        _TODO_EVENTS_TABLE_V3,
        "INSERT INTO todo_events SELECT * FROM todo_events_old",
        "DROP TABLE todo_events_old",
        "CREATE INDEX idx_todo_events_todo ON todo_events(todo_id)",
    ),
    3: (
        f"ALTER TABLE todos ADD COLUMN {_BLOCKED_COLUMN}",
        "ALTER TABLE todo_events RENAME TO todo_events_old",
        _TODO_EVENTS_TABLE,
        "INSERT INTO todo_events SELECT * FROM todo_events_old",
        "DROP TABLE todo_events_old",
        "CREATE INDEX idx_todo_events_todo ON todo_events(todo_id)",
    ),
    4: _change_log_statements(),
}


def _create_private(path: Path) -> None:
    """Create a missing database file readable by the owner only.

    SQLite gives its WAL files the same mode. Failures are left for SQLite to report.
    """
    with suppress(OSError):
        os.close(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600))


def _casefold(text: str) -> str:
    return text.casefold()


def connect(path: Path) -> sqlite3.Connection:
    _create_private(path)
    conn = sqlite3.connect(path, isolation_level=None, timeout=5.0)
    try:
        _configure(conn)
    except BaseException:
        conn.close()
        raise
    return conn


def _configure(conn: sqlite3.Connection) -> None:
    conn.row_factory = sqlite3.Row
    # LIKE ignores case for ASCII only; search compares casefolded text.
    conn.create_function("casefold", 1, _casefold, deterministic=True)
    conn.execute("PRAGMA busy_timeout = 5000")
    conn.execute("PRAGMA foreign_keys = ON")
    # Setting WAL mode during concurrent first-run creation can raise SQLITE_BUSY
    # even with busy_timeout, so check first and retry briefly.
    deadline = time.monotonic() + 5.0
    while True:
        try:
            mode = conn.execute("PRAGMA journal_mode").fetchone()[0]
            if str(mode).lower() != "wal":
                conn.execute("PRAGMA journal_mode = WAL")
            break
        except sqlite3.OperationalError as exc:
            if "locked" not in str(exc).lower() or time.monotonic() >= deadline:
                raise DatabaseError(f"Cannot open database: {exc}") from exc
            time.sleep(0.02)


@contextmanager
def transaction(
    conn: sqlite3.Connection, *, require_schema: bool = True
) -> Generator[sqlite3.Connection]:
    """Write transaction; require_schema is off only where the schema is being created."""
    try:
        conn.execute("BEGIN IMMEDIATE")
    except sqlite3.OperationalError as exc:
        raise DatabaseError(f"Database is locked: {exc}") from exc
    try:
        # Inside the lock, so no other process can migrate between check and write.
        if require_schema:
            check_schema(conn)
        yield conn
        conn.execute("COMMIT")
    except sqlite3.OperationalError as exc:
        if conn.in_transaction:
            conn.execute("ROLLBACK")
        raise DatabaseError(f"Database error: {exc}") from exc
    except BaseException:
        if conn.in_transaction:
            conn.execute("ROLLBACK")
        raise


def init_db(conn: sqlite3.Connection) -> None:
    try:
        with transaction(conn, require_schema=False):
            version = int(conn.execute("PRAGMA user_version").fetchone()[0])
            if version > SCHEMA_VERSION:
                raise DatabaseError(
                    f"Database schema version {version} is newer than supported "
                    f"({SCHEMA_VERSION}); upgrade dayledger."
                )
            if version == 0:
                # Migrations run inside BEGIN IMMEDIATE so concurrent first runs
                # cannot race to create the same tables.
                for statement in SCHEMA_STATEMENTS:
                    conn.execute(statement)
                conn.execute(f"PRAGMA user_version = {SCHEMA_VERSION}")
            elif version < SCHEMA_VERSION:
                _backup_before_migration(conn)
                while version < SCHEMA_VERSION:
                    for statement in MIGRATIONS[version]:
                        conn.execute(statement)
                    version += 1
                    conn.execute(f"PRAGMA user_version = {version}")
    except sqlite3.DatabaseError as exc:
        raise DatabaseError(f"Cannot open database: {exc}") from exc


def _backup_before_migration(conn: sqlite3.Connection) -> None:
    """Copy the database as last committed; the caller holds the write lock."""
    live = Path(conn.execute("PRAGMA database_list").fetchone()["file"])
    stamp = datetime.now(UTC).strftime("%Y%m%d-%H%M%S")
    target = _unused_path(live.parent / "backups" / f"dayledger-pre-v{SCHEMA_VERSION}-{stamp}.db")
    # A second connection: one with an open write transaction cannot be copied.
    with closing(connect(live)) as reader:
        backup_db(reader, target)


def check_schema(conn: sqlite3.Connection) -> None:
    """Require exactly the supported schema; for callers that do not run init_db."""
    version = int(conn.execute("PRAGMA user_version").fetchone()[0])
    if version != SCHEMA_VERSION:
        raise DatabaseError(
            f"Database schema version {version} does not match supported ({SCHEMA_VERSION})"
        )


def _assign_todo_ids(
    conn: sqlite3.Connection, parsed: ParsedEntry, day_prefix: str
) -> dict[int, str]:
    """Validate explicit IDs and allocate the rest; return {line_index: new ID}."""
    explicit = [t.id for t in parsed.todos if t.id is not None]
    seen_ids: set[str] = set()
    for todo_id in explicit:
        validate_explicit_id(todo_id, day_prefix)
        if todo_id in seen_ids:
            raise InputError(f"Duplicate todo ID in entry: {todo_id}")
        seen_ids.add(todo_id)
        if conn.execute("SELECT 1 FROM todos WHERE id = ?", (todo_id,)).fetchone():
            raise InputError(f"Todo ID already exists: {todo_id}")

    explicit_max = max((int(item.split("-", 1)[1]) for item in explicit), default=0)
    cursor = conn.execute("SELECT id FROM todos WHERE id LIKE ?", (day_prefix + "-%",))
    stored = (row[0].split("-", 1)[1] for row in cursor.fetchall())
    # Earlier versions accepted ordinals of any length; skip the absurd ones.
    existing_max = max((int(item) for item in stored if len(item) <= 9), default=0)
    next_ordinal = max(existing_max, explicit_max) + 1

    assigned: dict[int, str] = {}
    for todo in parsed.todos:
        if todo.id is None:
            assigned[todo.line_index] = f"{day_prefix}-{next_ordinal}"
            next_ordinal += 1
    return assigned


def _insert_todo(
    conn: sqlite3.Connection,
    todo_id: str,
    *,
    entry_id: int,
    ordinal: int,
    text: str,
    due: str | None,
    scheduled: str | None,
    priority: str,
    created_at: str,
) -> sqlite3.Row:
    """Insert an open todo with its tags and 'created' event; return the row."""
    conn.execute(
        """INSERT INTO todos
           (id, entry_id, ordinal, text, status, due, scheduled, priority, created_at)
           VALUES (?, ?, ?, ?, 'open', ?, ?, ?, ?)""",
        (todo_id, entry_id, ordinal, text, due, scheduled, priority, created_at),
    )
    conn.executemany(
        "INSERT INTO todo_tags (todo_id, tag) VALUES (?, ?)",
        [(todo_id, tag) for tag in extract_tags(text)],
    )
    conn.execute(
        """INSERT INTO todo_events (todo_id, at, action, new_value)
           VALUES (?, ?, 'created', ?)""",
        (todo_id, created_at, created_event_value("open", due, priority, scheduled)),
    )
    return conn.execute("SELECT * FROM todos WHERE id = ?", (todo_id,)).fetchone()


# A new BLOCKED or UNBLOCKED line, with the line it rewords, if any.
_Blocker = tuple[ParsedBlocker, ParsedBlocker | None]


def _rewords_stale_reason(
    conn: sqlite3.Connection, line: ParsedBlocker, old: ParsedBlocker
) -> bool:
    """Whether rewording a line must not act: only the current reason follows its line."""
    if not line.blocked:
        return True
    row = conn.execute(
        "SELECT t.blocked FROM todos t JOIN entries e ON e.id = t.entry_id "
        "WHERE t.id = ? AND e.deleted_at IS NULL",
        (line.id,),
    ).fetchone()
    return row is None or row["blocked"] != old.note


def _apply_status_lines(
    conn: sqlite3.Connection,
    cfg: Config,
    closings: tuple[ParsedClosing, ...],
    blockers: list[_Blocker],
) -> list[sqlite3.Row]:
    """Apply closing and blocker lines in the caller's transaction; return the todos they name."""
    seen: set[str] = set()
    for item in closings:
        if item.id in seen:
            raise InputError(f"Todo {item.id} is closed twice in one entry")
        seen.add(item.id)
        _apply_todo_edit(conn, cfg, item.id, status=item.status, note=item.note)
    acted = [item.id for item in closings]
    for line, old in blockers:
        if line.blocked and line.note is None:
            raise InputError(f"BLOCKED[{line.id}] needs a reason: BLOCKED[{line.id}]: why")
        if old is not None and _rewords_stale_reason(conn, line, old):
            continue
        if line.id in seen:
            raise InputError(f"Todo {line.id} has two status lines in one entry")
        seen.add(line.id)
        if line.blocked:
            _apply_todo_edit(conn, cfg, line.id, block=line.note)
        else:
            _apply_todo_edit(conn, cfg, line.id, unblock=True, note=line.note)
        acted.append(line.id)
    return [get_todo(conn, todo_id) for todo_id in acted]


def _named(todo_id: str, notes: list[str]) -> list[str]:
    return [f"{todo_id} {note}" for note in notes]


class _NewTodo(NamedTuple):
    text: str
    due: str | None
    scheduled: str | None
    priority: str


# (entry date, TODO line text) -> the day relative tokens on that line count from.
Dated = dict[tuple[date, str], date]


def _todo_fields(
    cfg: Config,
    parsed: ParsedEntry,
    local_date: date,
    today: date,
    dated: Dated,
    found: dict[int, list[str]],
) -> dict[int, _NewTodo]:
    """Return {line_index: new todo}, from line tokens or config defaults.

    Warnings about a line are added to found.

    Relative days in tokens count from today, defaults from the later of today
    and the entry date. A line in dated counts from the day recorded there.
    """
    fields: dict[int, _NewTodo] = {}
    for todo in parsed.todos:
        text, due, priority, plan = split_todo_fields(todo.text)
        if not text:
            raise InputError(f"Todo has no text: {todo.text!r}")
        priority = cfg.default_priority if priority is None else priority.lower()
        base = dated.setdefault((local_date, todo.text), today)
        basis = max(local_date, base)
        if priority not in ("low", "normal", "high"):
            raise InputError(f"Invalid priority {priority!r}; use low, normal or high")
        warned = found.setdefault(todo.line_index, [])
        if due is None:
            due_date = default_due(basis, cfg)
        else:
            due_date, notes = resolve_day("due", due, base, cfg)
            warned += notes
        if plan is None:
            plan_date = default_plan(basis, cfg, due_date)
        else:
            plan_date, notes = resolve_day("plan", plan, base, cfg)
            warned += notes
        if note := spaced_date_note(text, base, cfg):
            warned.append(note)
        new = _NewTodo(
            text,
            due_date.isoformat() if due_date else None,
            plan_date.isoformat() if plan_date else None,
            priority,
        )
        check_plan(new.scheduled, new.due)
        fields[todo.line_index] = new
    return fields


def _insert_entry(
    conn: sqlite3.Connection,
    cfg: Config,
    parsed: ParsedEntry,
    now: datetime,
    today: date,
    dated: Dated,
    notes: list[str],
) -> tuple[int, list[sqlite3.Row], list[sqlite3.Row]]:
    """add_entry inside a transaction the caller has opened."""
    created_at = utc_iso(now)
    local_date = now.astimezone(cfg.tz).date()
    day_prefix = local_date.strftime("%y%m%d")
    found: dict[int, list[str]] = {}
    fields = _todo_fields(cfg, parsed, local_date, today, dated, found)
    stripped = {
        todo.line_index: fields[todo.line_index].text
        for todo in parsed.todos
        if fields[todo.line_index].text != todo.text
    }

    assigned = _assign_todo_ids(conn, parsed, day_prefix)
    cur = conn.execute(
        "INSERT INTO entries (created_at, tz, local_date, body) VALUES (?, ?, ?, ?)",
        (
            created_at,
            cfg.tz_name,
            local_date.isoformat(),
            annotate_body(parsed.body, assigned, stripped),
        ),
    )
    entry_id = cur.lastrowid
    assert entry_id is not None
    conn.executemany(
        "INSERT INTO entry_tags (entry_id, tag) VALUES (?, ?)",
        [(entry_id, tag) for tag in parsed.tags],
    )
    created_rows = [
        _insert_todo(
            conn,
            todo.id or assigned[todo.line_index],
            entry_id=entry_id,
            ordinal=ordinal,
            **fields[todo.line_index]._asdict(),
            created_at=created_at,
        )
        for ordinal, todo in enumerate(parsed.todos, start=1)
    ]
    for todo, row in zip(parsed.todos, created_rows, strict=True):
        notes += _named(row["id"], found[todo.line_index])
    # After the inserts, so an entry may close a todo it creates.
    blockers: list[_Blocker] = [(line, None) for line in parsed.blockers]
    closed_rows = _apply_status_lines(conn, cfg, parsed.closings, blockers)
    return entry_id, created_rows, closed_rows


def add_entry(
    conn: sqlite3.Connection,
    cfg: Config,
    parsed: ParsedEntry,
    now: datetime,
    *,
    today: date | None = None,
    notes: list[str] | None = None,
) -> tuple[int, list[sqlite3.Row], list[sqlite3.Row]]:
    """Insert an entry, create, close and block todos atomically.

    now is the entry's time; today, the real date, defaults to the clock's.
    Warnings about dates are added to notes.
    Return (entry_id, created todo rows, rows named by closing and blocker lines).
    """
    today = today or datetime.now(cfg.tz).date()
    with transaction(conn):
        return _insert_entry(conn, cfg, parsed, now, today, {}, [] if notes is None else notes)


def get_entry(
    conn: sqlite3.Connection, entry_id: int, *, include_deleted: bool = False
) -> sqlite3.Row:
    if not 0 < entry_id <= SQLITE_MAX_INT:
        raise NotFoundError(f"No entry #{entry_id}")
    clause = "" if include_deleted else "AND deleted_at IS NULL"
    row = conn.execute(f"SELECT * FROM entries WHERE id = ? {clause}", (entry_id,)).fetchone()
    if row is None:
        raise NotFoundError(f"No entry #{entry_id}")
    return row


def entry_todos(conn: sqlite3.Connection, entry_id: int) -> list[sqlite3.Row]:
    return conn.execute(
        "SELECT * FROM todos WHERE entry_id = ? ORDER BY ordinal", (entry_id,)
    ).fetchall()


def _todo_line_text(text: str) -> str:
    """Todo text as one line; older databases may hold multiline text."""
    return " ".join(part.strip() for part in text.splitlines() if part.strip())


def _is_todo_line(line: str) -> bool:
    """A blank 'TODO:' is prose; a blank ID line belongs to a stored todo."""
    match = TODO_RE.match(line)
    return match is not None and bool(match.group("id") or match.group("text").strip())


def render_entry_body(prose: str, todo_rows: list[sqlite3.Row]) -> str:
    """Render edited prose plus canonical TODO lines from the todos table."""
    lines = [line for line in prose.splitlines() if not _is_todo_line(line)]
    for row in todo_rows:
        lines.append(f"TODO[{row['id']}]: {_todo_line_text(row['text'])}")
    return "\n".join(lines) + ("\n" if prose.endswith("\n") else "")


def _is_literal(text: str) -> bool:
    """Todo text that ends in field tokens was set literally, so it stays literal.

    So was text that repeats a token, which no TODO line can hold.
    """
    try:
        return split_todo_fields(text)[0] != text
    except InputError:
        return True


def _date_token(cfg: Config, value: str) -> str:
    """A stored date as one word that a TODO line reads back."""
    day = cfg.parse_iso_date(value)
    shown = cfg.fmt_date(day)
    # A format with spaces cannot be typed back; one without the year would read back
    # as the year nearest the day of saving.
    if shown.split() == [shown] and has_year(cfg.date_format):
        with suppress(InputError):
            if resolve_day("due", shown, day, cfg)[0] == day:
                return shown
    return value


def _editor_line_text(cfg: Config, row: sqlite3.Row) -> str:
    """Todo text followed by its set fields, as due:, plan: and prio: tokens."""
    words = [_todo_line_text(row["text"])]
    # A blank line, as older versions stored it, shows nothing either.
    if not words[0] or _is_literal(words[0]):
        return words[0]
    if row["due"]:
        words.append(f"due:{_date_token(cfg, row['due'])}")
    if row["scheduled"]:
        words.append(f"plan:{_date_token(cfg, row['scheduled'])}")
    if row["priority"] != "normal":
        words.append(f"prio:{row['priority']}")
    return " ".join(words)


def editor_entry_body(cfg: Config, body: str, todo_rows: list[sqlite3.Row]) -> str:
    """The entry text to edit: TODO lines show the todo's fields."""
    return _with_todo_texts(body, {row["id"]: _editor_line_text(cfg, row) for row in todo_rows})


def editable_entry_body(body: str, todo_rows: list[sqlite3.Row]) -> str:
    """Stored body with TODO lines in place, refreshed from the todos table."""
    return _with_todo_texts(body, {row["id"]: _todo_line_text(row["text"]) for row in todo_rows})


def _with_todo_texts(body: str, texts: dict[str, str]) -> str:
    lines = body.splitlines()
    for index, line in enumerate(lines):
        match = TODO_RE.match(line)
        if match and match.group("id"):
            todo_id = match.group("id")[1:-1]
            if todo_id in texts:
                bullet = match.group("bullet") or ""
                lines[index] = f"{bullet}TODO[{todo_id}]: {texts[todo_id]}"
    return "\n".join(lines) + ("\n" if body.endswith("\n") else "")


class _TodoLines(NamedTuple):
    """The TODO lines of an edited entry, matched against its todos."""

    new: tuple[ParsedTodo, ...]
    # (todo ID, line text) for lines whose text differs from the stored todo.
    edited: list[tuple[str, str]]
    # IDs to write back on lines that lost theirs.
    relinked: dict[int, str]


def _match_todo_lines(
    cfg: Config, text: str, body: str, todo_rows: list[sqlite3.Row]
) -> _TodoLines:
    """Match lines to todos by ID; refuse unknown, repeated or missing IDs."""
    parsed = parse_entry(text)
    stored = {row["id"]: _todo_line_text(row["text"]) for row in todo_rows}
    shown = {row["id"]: _editor_line_text(cfg, row) for row in todo_rows}
    found: dict[str, str] = {}
    unnamed: list[ParsedTodo] = []
    for todo in parsed.todos:
        if todo.id is None:
            unnamed.append(todo)
            continue
        where = f"Line {todo.line_index + 1}"
        if todo.id in found:
            raise InputError(f"{where}: duplicate todo ID {todo.id}")
        if todo.id not in stored:
            raise InputError(
                f"{where}: todo {todo.id} is not in this entry; write 'TODO:' for a new one"
            )
        found[todo.id] = todo.text

    # A line may be gone when the stored body had none, or a closing line names its todo.
    kept = {todo.id for todo in parse_entry(editable_entry_body(body, todo_rows)).todos}
    closed = {item.id for item in parsed.closings}
    missing = [item for item in stored if item in kept and item not in found]
    # A line that only lost its ID is matched when its text is unambiguous.
    relinked: dict[int, str] = {}
    for todo_id in missing:
        lines = [t for t in unnamed if split_todo_fields(t.text)[0] == stored[todo_id]]
        alike = [item for item in missing if stored[item] == stored[todo_id]]
        if len(lines) == 1 and len(alike) == 1:
            relinked[lines[0].line_index] = todo_id
            found[todo_id] = lines[0].text
    for todo_id in missing:
        if todo_id not in closed and todo_id not in relinked.values():
            raise InputError(
                f"The TODO line of {todo_id} is missing; restore it, "
                f"or replace it with CANCELLED[{todo_id}]"
            )
    return _TodoLines(
        new=tuple(todo for todo in unnamed if todo.line_index not in relinked),
        edited=[(item, line) for item, line in found.items() if line != shown[item]],
        relinked=relinked,
    )


def _edit_from_line(
    conn: sqlite3.Connection,
    cfg: Config,
    todo_id: str,
    line: str,
    today: date,
    *,
    clear: bool,
    notes: list[str],
) -> bool:
    """Apply a changed TODO line; due:, plan: and prio: tokens set those fields.

    With clear, the line showed every set field, so a missing token clears it.
    """
    row = get_todo(conn, todo_id)
    stored = _todo_line_text(row["text"])
    text, due, priority, plan = line, None, None, None
    if not _is_literal(stored):
        text, due, priority, plan = split_todo_fields(line)
        if clear and stored:
            due, plan, priority = due or "none", plan or "none", priority or "normal"
    if not text:
        raise InputError(f"Todo {todo_id} has no text: {line!r}")
    if priority is not None:
        priority = priority.lower()
        if priority not in ("low", "normal", "high"):
            raise InputError(f"Invalid priority {priority!r}; use low, normal or high")

    def day(key: str, value: str | None, old: str | None) -> date | Literal["none"] | None:
        if value is None:
            return None
        new, warned = resolve_day(key, value, today, cfg)
        # An unchanged date is left out, so the plan still follows a moved deadline.
        if (new.isoformat() if new else None) == old:
            return None
        notes.extend(_named(todo_id, warned))
        return new or "none"

    if text != stored and (note := spaced_date_note(text, today, cfg)):
        notes.extend(_named(todo_id, [note]))

    return _apply_todo_edit(
        conn,
        cfg,
        todo_id,
        text=None if text == stored else text,
        due=day("due", due, row["due"]),
        scheduled=day("plan", plan, row["scheduled"]),
        priority=priority,
    )


def _apply_todo_lines(
    conn: sqlite3.Connection,
    cfg: Config,
    row: sqlite3.Row,
    todo_rows: list[sqlite3.Row],
    text: str,
    entry_date: date,
    now: datetime,
    dated: Dated,
    today: date | None = None,
    notes: list[str] | None = None,
) -> tuple[str, list[str], bool]:
    """Create and update todos from an edited entry, in the caller's transaction.

    Return (text with all IDs, IDs created or updated, whether a todo changed).
    """
    lines = _match_todo_lines(cfg, text, row["body"], todo_rows)
    relinked = set(lines.relinked.values())
    # Field tokens never stay in the stored body.
    literal = {r["id"] for r in todo_rows if _is_literal(_todo_line_text(r["text"]))}
    stripped = {
        todo.line_index: split_todo_fields(todo.text)[0]
        for todo in parse_entry(text).todos
        if todo.id is not None and todo.id not in literal
    }
    today = today or now.astimezone(cfg.tz).date()
    notes = [] if notes is None else notes
    saved = [
        todo_id
        for todo_id, line in lines.edited
        if _edit_from_line(
            conn,
            cfg,
            todo_id,
            line,
            dated.setdefault((entry_date, line), today),
            clear=todo_id not in relinked,
            notes=notes,
        )
    ]
    parsed = ParsedEntry(body=text, tags=(), todos=lines.new, closings=())
    found: dict[int, list[str]] = {}
    fields = _todo_fields(cfg, parsed, entry_date, today, dated, found)
    assigned = _assign_todo_ids(conn, parsed, entry_date.strftime("%y%m%d"))
    last = max((todo["ordinal"] for todo in todo_rows), default=0)
    created_at = utc_iso(now)
    for ordinal, todo in enumerate(lines.new, start=last + 1):
        _insert_todo(
            conn,
            assigned[todo.line_index],
            entry_id=row["id"],
            ordinal=ordinal,
            **fields[todo.line_index]._asdict(),
            created_at=created_at,
        )
    for index, warned in found.items():
        notes += _named(assigned[index], warned)
    stripped |= {index: new.text for index, new in fields.items()}
    body = annotate_body(text, assigned | lines.relinked, stripped)
    return body, saved + list(assigned.values()), bool(saved or assigned)


def _edited_entry_time(
    row: sqlite3.Row, cfg: Config, *, at: str | None, tz: str | None, today: date | None
) -> tuple[str, str, str]:
    entry_cfg = cfg.with_zone(row["tz"] if tz is None else tz)
    if at is not None:
        new_dt = entry_cfg.parse_datetime(at, today)
        new_created_at = utc_iso(new_dt)
    else:
        new_dt = parse_utc(row["created_at"]).astimezone(entry_cfg.tz)
        new_created_at = row["created_at"]
    return new_created_at, entry_cfg.tz_name, new_dt.date().isoformat()


def _new_closings(text: str | None, body: str) -> tuple[ParsedClosing, ...]:
    """DONE and CANCELLED lines in an edit that the stored body does not have yet."""
    if text is None:
        return ()
    known = {(item.status, item.id) for item in parse_entry(body).closings}
    return tuple(item for item in parse_entry(text).closings if (item.status, item.id) not in known)


def _new_blockers(text: str | None, body: str) -> list[_Blocker]:
    """BLOCKED and UNBLOCKED lines in an edit that the stored body does not have as often."""
    if text is None:
        return []
    known = Counter(parse_entry(body).blockers)
    new: list[ParsedBlocker] = []
    for line in parse_entry(text).blockers:
        if known[line]:
            known[line] -= 1
        else:
            new.append(line)
    result: list[_Blocker] = []
    for line in new:
        removed = known.elements()
        same = (old for old in removed if (old.id, old.blocked) == (line.id, line.blocked))
        old = next(same, None)
        if old is not None:
            known[old] -= 1
        result.append((line, old))
    return result


def _edited_entry_body(
    text: str | None,
    row: sqlite3.Row,
    todo_rows: list[sqlite3.Row],
    *,
    from_editor: bool,
) -> str | None:
    if text is None:
        return None
    if not text.strip():
        raise InputError("Entry text cannot be empty")
    if from_editor:
        # Editors append a final newline; keep the stored body's convention.
        new_body = text if row["body"].endswith("\n") else text.removesuffix("\n")
        return new_body if new_body != row["body"] else None
    if parse_entry(text).todos:
        raise InputError(
            "TODO lines cannot be added or removed via 'entry edit'; "
            "use 'dayledger todo edit' or 'dayledger add'"
        )
    new_body = render_entry_body(text, todo_rows)
    return new_body if new_body != row["body"] else None


def _refresh_entry_tags(conn: sqlite3.Connection, entry_id: int, body: str) -> None:
    conn.execute("DELETE FROM entry_tags WHERE entry_id = ?", (entry_id,))
    conn.executemany(
        "INSERT INTO entry_tags (entry_id, tag) VALUES (?, ?)",
        [(entry_id, tag) for tag in extract_tags(body)],
    )


def _refresh_entry_snapshot(conn: sqlite3.Connection, entry_id: int) -> None:
    """Re-render TODO lines in the stored body from the todos table."""
    row = get_entry(conn, entry_id, include_deleted=True)
    body = editable_entry_body(row["body"], entry_todos(conn, entry_id))
    conn.execute("UPDATE entries SET body = ? WHERE id = ?", (body, entry_id))
    _refresh_entry_tags(conn, entry_id, body)


def _edit_entry(
    conn: sqlite3.Connection,
    cfg: Config,
    entry_id: int,
    *,
    text: str | None = None,
    at: str | None = None,
    tz: str | None = None,
    editor_base: str | None = None,
    now: datetime | None = None,
    dated: Dated | None = None,
    today: date | None = None,
    notes: list[str] | None = None,
) -> tuple[bool, list[sqlite3.Row], list[sqlite3.Row]]:
    """edit_entry inside a transaction the caller has opened."""
    row = get_entry(conn, entry_id)
    todo_rows = entry_todos(conn, entry_id)
    if editor_base is not None and editor_entry_body(cfg, row["body"], todo_rows) != editor_base:
        raise ConflictError(f"Entry #{entry_id} changed while the editor was open")
    new_created_at, tz_name, new_local_date = _edited_entry_time(
        row, cfg, at=at, tz=tz, today=today
    )
    if todo_rows and new_local_date != row["local_date"]:
        raise InputError(
            "Cannot change entry local date while it has todos (todo IDs encode the entry date)"
        )
    saved: list[str] = []
    todos_changed = False
    if editor_base is not None and text is not None and text.strip():
        entry_date = cfg.parse_iso_date(new_local_date)
        text, saved, todos_changed = _apply_todo_lines(
            conn,
            cfg,
            row,
            todo_rows,
            text,
            entry_date,
            now or datetime.now(UTC),
            {} if dated is None else dated,
            today,
            notes,
        )
        # New todos are rendered and checked like the stored ones.
        todo_rows = entry_todos(conn, entry_id)
    changes: dict[str, object] = {}
    if new_created_at != row["created_at"]:
        changes["created_at"] = new_created_at
    if tz_name != row["tz"]:
        changes["tz"] = tz_name
    if new_local_date != row["local_date"]:
        changes["local_date"] = new_local_date
    new_body = _edited_entry_body(text, row, todo_rows, from_editor=editor_base is not None)
    if new_body is not None:
        changes["body"] = new_body
    if not changes and not todos_changed:
        return False, [], []
    if changes:
        assignments = ", ".join(f"{key} = ?" for key in changes)
        conn.execute(
            f"UPDATE entries SET {assignments} WHERE id = ?",
            (*changes.values(), entry_id),
        )
    # Canonical todo text on the TODO lines, without the field tokens.
    _refresh_entry_snapshot(conn, entry_id)
    closed = _apply_status_lines(
        conn, cfg, _new_closings(text, row["body"]), _new_blockers(text, row["body"])
    )
    return True, [get_todo(conn, todo_id) for todo_id in saved], closed


def edit_entry(
    conn: sqlite3.Connection,
    cfg: Config,
    entry_id: int,
    *,
    text: str | None = None,
    at: str | None = None,
    tz: str | None = None,
    editor_base: str | None = None,
    now: datetime | None = None,
    today: date | None = None,
    notes: list[str] | None = None,
) -> tuple[bool, list[sqlite3.Row], list[sqlite3.Row]]:
    """Update entry text, timestamp, or zone, and the todos its lines create, change or close.

    Return (changed, created or updated todo rows, closed todo rows).
    editor_base is the editor_entry_body the editor started from; None for non-editor edits,
    which replace prose only.
    """
    with transaction(conn):
        return _edit_entry(
            conn,
            cfg,
            entry_id,
            text=text,
            at=at,
            tz=tz,
            editor_base=editor_base,
            now=now,
            today=today,
            notes=notes,
        )


def _count_todos(conn: sqlite3.Connection, entry_id: int) -> int:
    return conn.execute("SELECT COUNT(*) FROM todos WHERE entry_id = ?", (entry_id,)).fetchone()[0]


def delete_entry(conn: sqlite3.Connection, entry_id: int) -> int:
    """Soft-delete an entry, hiding it and its todos while preserving history."""
    with transaction(conn):
        return _delete_entry(conn, entry_id)


def _delete_entry(conn: sqlite3.Connection, entry_id: int) -> int:
    """delete_entry inside a transaction the caller has opened."""
    get_entry(conn, entry_id)
    conn.execute(
        "UPDATE entries SET deleted_at = ? WHERE id = ?", (utc_iso(datetime.now(UTC)), entry_id)
    )
    return _count_todos(conn, entry_id)


def restore_entry(conn: sqlite3.Connection, entry_id: int) -> int:
    """Restore a soft-deleted entry and make its todos visible again."""
    with transaction(conn):
        row = get_entry(conn, entry_id, include_deleted=True)
        if row["deleted_at"] is None:
            raise InputError(f"Entry #{entry_id} is not deleted")
        conn.execute("UPDATE entries SET deleted_at = NULL WHERE id = ?", (entry_id,))
        return _count_todos(conn, entry_id)


def list_deleted_entries(conn: sqlite3.Connection, limit: int = 20) -> list[sqlite3.Row]:
    return conn.execute(
        """SELECT e.* FROM entries e
           WHERE e.deleted_at IS NOT NULL
           ORDER BY e.deleted_at DESC, e.id DESC LIMIT ?""",
        (limit,),
    ).fetchall()


def list_entries(
    conn: sqlite3.Connection,
    *,
    on_date: date | None = None,
    created_after_utc: str | None = None,
    created_before_utc: str | None = None,
    match: Match = NO_FILTER,
    limit: int = 20,
) -> list[sqlite3.Row]:
    clauses: list[str] = ["e.deleted_at IS NULL"]
    params: list[object] = []
    if on_date is not None:
        clauses.append("e.local_date = ?")
        params.append(on_date.isoformat())
    if created_after_utc is not None:
        clauses.append("e.created_at >= ?")
        params.append(created_after_utc)
    if created_before_utc is not None:
        clauses.append("e.created_at < ?")
        params.append(created_before_utc)
    matched, values = _match_clauses(match, "entry")
    clauses += matched
    params += values
    where = " WHERE " + " AND ".join(clauses)
    params.append(limit)
    return conn.execute(
        f"SELECT e.* FROM entries e{where} ORDER BY e.created_at DESC, e.id DESC LIMIT ?",
        params,
    ).fetchall()


def entry_times(
    conn: sqlite3.Connection,
    *,
    after_utc: str | None,
    before_utc: str | None,
    match: Match = NO_FILTER,
) -> list[str]:
    """Creation times of the entries in a half-open UTC range."""
    clauses = ["e.deleted_at IS NULL"]
    params: list[object] = []
    if after_utc is not None:
        clauses.append("e.created_at >= ?")
        params.append(after_utc)
    if before_utc is not None:
        clauses.append("e.created_at < ?")
        params.append(before_utc)
    matched, values = _match_clauses(match, "entry")
    clauses += matched
    params += values
    where = " AND ".join(clauses)
    rows = conn.execute(f"SELECT e.created_at FROM entries e WHERE {where}", params)
    return [row["created_at"] for row in rows]


def todos_planned_between(
    conn: sqlite3.Connection, start: date, end: date, *, match: Match = NO_FILTER
) -> list[sqlite3.Row]:
    """Todos planned, or else due, from start through end, highest priority first."""
    clauses = ["e.deleted_at IS NULL", "COALESCE(t.scheduled, t.due) BETWEEN ? AND ?"]
    params: list[object] = [start.isoformat(), end.isoformat()]
    matched, values = _match_clauses(match, "todo")
    clauses += matched
    params += values
    where = " AND ".join(clauses)
    return conn.execute(
        f"SELECT t.* FROM todos t JOIN entries e ON e.id = t.entry_id WHERE {where} "
        "ORDER BY CASE t.priority WHEN 'high' THEN 0 WHEN 'normal' THEN 1 ELSE 2 END, "
        "COALESCE(t.scheduled, t.due), t.id",
        params,
    ).fetchall()


def all_tags(conn: sqlite3.Connection) -> list[sqlite3.Row]:
    # Count distinct entries that mention a tag (in prose or any todo) to avoid
    # double-counting when the same tag appears in both places.
    return conn.execute(
        """SELECT tag, COUNT(*) AS count FROM (
               SELECT et.tag, et.entry_id FROM entry_tags et
                  JOIN entries e ON e.id = et.entry_id
                  WHERE e.deleted_at IS NULL
               UNION
               SELECT tt.tag, t.entry_id FROM todo_tags tt
                  JOIN todos t ON t.id = tt.todo_id
                  JOIN entries e ON e.id = t.entry_id
                  WHERE e.deleted_at IS NULL
           ) GROUP BY tag ORDER BY count DESC, tag"""
    ).fetchall()


@dataclass(frozen=True)
class TagRename:
    """What renaming a tag changes."""

    entries: int
    todos: int
    deleted_entries: int
    # The new tag already existed, so the two are combined.
    merges: bool


def _renamed_text(text: str, old: str, new: str, where: str) -> str:
    """Rename a tag in text; refuse if that would gain or lose any other tag."""
    renamed = rename_tag(text, old, new)
    expected = {new if tag == old else tag for tag in extract_tags(text)}
    if set(extract_tags(renamed)) != expected:
        raise InputError(f"Renaming #{old} would change other tags in {where}; edit it first")
    return renamed


def _tag_exists(conn: sqlite3.Connection, tag: str) -> bool:
    return (
        conn.execute(
            "SELECT 1 FROM entry_tags WHERE tag = ? UNION ALL "
            "SELECT 1 FROM todo_tags WHERE tag = ? LIMIT 1",
            (tag, tag),
        ).fetchone()
        is not None
    )


def _write_todo_rename(conn: sqlite3.Connection, row: sqlite3.Row, text: str, at: str) -> None:
    conn.execute("UPDATE todos SET text = ? WHERE id = ?", (text, row["id"]))
    conn.execute("DELETE FROM todo_tags WHERE todo_id = ?", (row["id"],))
    conn.executemany(
        "INSERT INTO todo_tags (todo_id, tag) VALUES (?, ?)",
        [(row["id"], tag) for tag in extract_tags(text)],
    )
    conn.execute(
        """INSERT INTO todo_events (todo_id, at, action, old_value, new_value)
           VALUES (?, ?, 'text', ?, ?)""",
        (row["id"], at, row["text"], text),
    )


def rename_tags(
    conn: sqlite3.Connection,
    old: str,
    new: str,
    *,
    merge: bool = False,
    dry_run: bool = False,
) -> TagRename:
    """Rename a tag everywhere, including soft-deleted entries, in one transaction.

    old and new are normalized names. Renaming onto an existing tag needs merge.
    """
    if old == new:
        raise InputError("The old and new tag are the same")
    with transaction(conn):
        if not _tag_exists(conn, old):
            raise NotFoundError(f"No tag #{old}")
        merges = _tag_exists(conn, new)
        if merges and not merge:
            raise InputError(f"Tag #{new} already exists; use --merge to combine them")

        todo_rows = conn.execute(
            "SELECT t.* FROM todos t JOIN todo_tags tt ON tt.todo_id = t.id "
            "WHERE tt.tag = ? ORDER BY t.id",
            (old,),
        ).fetchall()
        # Every text is checked before anything is written, so a dry run finds refusals.
        todo_texts = [
            _renamed_text(row["text"], old, new, f"todo {row['id']}") for row in todo_rows
        ]
        # Blocked reasons are not in the tag tables.
        reasons = [
            (row, _renamed_text(row["blocked"], old, new, f"todo {row['id']}"))
            for row in conn.execute("SELECT * FROM todos WHERE blocked IS NOT NULL ORDER BY id")
            if old in extract_tags(row["blocked"])
        ]
        entry_ids = {row["entry_id"] for row in todo_rows}
        entry_ids.update(
            row[0] for row in conn.execute("SELECT entry_id FROM entry_tags WHERE tag = ?", (old,))
        )
        entries = [get_entry(conn, item, include_deleted=True) for item in sorted(entry_ids)]
        bodies = [_renamed_text(row["body"], old, new, f"entry #{row['id']}") for row in entries]
        result = TagRename(
            entries=len(entries),
            todos=len({row["id"] for row in todo_rows} | {row["id"] for row, _ in reasons}),
            deleted_entries=sum(row["deleted_at"] is not None for row in entries),
            merges=merges,
        )
        if dry_run:
            return result

        at = utc_iso(datetime.now(UTC))
        for row, text in zip(todo_rows, todo_texts, strict=True):
            _write_todo_rename(conn, row, text, at)
        for row, reason in reasons:
            conn.execute("UPDATE todos SET blocked = ? WHERE id = ?", (reason, row["id"]))
            conn.execute(
                """INSERT INTO todo_events (todo_id, at, action, old_value, new_value)
                   VALUES (?, ?, 'blocked', ?, ?)""",
                (row["id"], at, row["blocked"], reason),
            )
        for row, body in zip(entries, bodies, strict=True):
            conn.execute("UPDATE entries SET body = ? WHERE id = ?", (body, row["id"]))
            _refresh_entry_snapshot(conn, row["id"])
        return result


def _unused_path(base: Path) -> Path:
    """base, numbered if something is already there."""
    path, number = base, 1
    while os.path.lexists(path):
        number += 1
        path = base.with_stem(f"{base.stem}-{number}")
    return path


def rename_tags_with_backup(
    conn: sqlite3.Connection, cfg: Config, old: str, new: str, *, merge: bool, now: datetime
) -> tuple[TagRename, Path]:
    """rename_tags after a backup, since a merge cannot be undone by renaming back."""
    # The dry run rejects bad requests before a backup is written.
    rename_tags(conn, old, new, merge=merge, dry_run=True)
    backup = backup_db(conn, _unused_path(default_backup_path(cfg, now)))
    return rename_tags(conn, old, new, merge=merge), backup


# When the block a todo (alias t) is in began: its first reason since the last unblock.
_BLOCKED_SINCE = (
    "(SELECT MIN(ev.at) FROM todo_events ev "
    "WHERE ev.todo_id = t.id AND ev.action = 'blocked' AND ev.id > COALESCE("
    "(SELECT MAX(u.id) FROM todo_events u "
    "WHERE u.todo_id = t.id AND u.action = 'unblocked'), 0))"
)


def blocked_since(conn: sqlite3.Connection, todo_id: str) -> str | None:
    """When a blocked todo was first blocked, as stored UTC text."""
    row = conn.execute(
        f"SELECT {_BLOCKED_SINCE} FROM todos t WHERE t.id = ? AND t.blocked IS NOT NULL",
        (todo_id,),
    ).fetchone()
    return None if row is None else row[0]


# When a todo (alias t) was last marked done.
_COMPLETED_AT = (
    "(SELECT MAX(ev.at) FROM todo_events ev "
    "WHERE ev.todo_id = t.id AND ev.action = 'status' AND ev.new_value = 'done')"
)


def _completed_clauses(
    after_utc: str | None, before_utc: str | None
) -> tuple[list[str], list[str]]:
    """Conditions for todos still done, completed in a half-open UTC range."""
    clauses, params = ["t.status = 'done'"], []
    for operator, bound in ((">=", after_utc), ("<", before_utc)):
        if bound is not None:
            clauses.append(f"{_COMPLETED_AT} {operator} ?")
            params.append(bound)
    return clauses, params


def _due_clauses(
    before: date | None, after: date | None, no_due: bool
) -> tuple[list[str], list[str]]:
    clauses, params = [], []
    for operator, day in (("<", before), (">", after)):
        if day is not None:
            clauses.append(f"t.due IS NOT NULL AND t.due {operator} ?")
            params.append(day.isoformat())
    if no_due:
        clauses.append("t.due IS NULL")
    return clauses, params


def list_todos(
    conn: sqlite3.Connection,
    *,
    status: str | None = None,
    match: Match = NO_FILTER,
    priority: str | None = None,
    due_before: date | None = None,
    due_after: date | None = None,
    overdue: bool = False,
    no_due: bool = False,
    slipped: bool = False,
    completed: bool = False,
    completed_after_utc: str | None = None,
    completed_before_utc: str | None = None,
    today: date | None = None,
    limit: int | None = None,
    blocked: bool = False,
) -> list[sqlite3.Row]:
    """Todos by priority and due date.

    completed lists those still done, latest completion first, with a completed_at
    column; the completed_*_utc bounds are half-open and apply only then.
    blocked lists blocked todos, longest first, with a blocked_since column.
    """
    columns = "t.*"
    order = (
        "CASE t.priority WHEN 'high' THEN 0 WHEN 'normal' THEN 1 ELSE 2 END, "
        "t.due IS NULL, t.due, t.id"
    )
    clauses: list[str] = ["e.deleted_at IS NULL"]
    params: list[object] = []
    if status is not None:
        clauses.append("t.status = ?")
        params.append(status)
    matched, values = _match_clauses(match, "todo")
    clauses += matched
    params += values
    if priority is not None:
        clauses.append("t.priority = ?")
        params.append(priority)
    dated, values = _due_clauses(due_before, due_after, no_due)
    clauses += dated
    params += values
    if overdue:
        if today is None:
            raise InputError("Overdue filter requires today")
        clauses.append("t.status = 'open' AND t.due IS NOT NULL AND t.due < ?")
        params.append(today.isoformat())
    if slipped:
        if today is None:
            raise InputError("Slipped filter requires today")
        # Planned day passed; past the deadline it counts as overdue instead.
        clauses.append("t.status = 'open' AND t.scheduled < ? AND (t.due IS NULL OR t.due >= ?)")
        params += [today.isoformat(), today.isoformat()]
    if blocked:
        columns += f", {_BLOCKED_SINCE} AS blocked_since"
        order = "blocked_since, t.id"
        clauses.append("t.blocked IS NOT NULL")
    if completed:
        columns += f", {_COMPLETED_AT} AS completed_at"
        order = "completed_at DESC, t.id"
        done, values = _completed_clauses(completed_after_utc, completed_before_utc)
        clauses += done
        params += values
    where = " WHERE " + " AND ".join(clauses)
    return conn.execute(
        f"SELECT {columns} FROM todos t JOIN entries e ON e.id = t.entry_id{where} "
        f"ORDER BY {order} LIMIT ?",
        (*params, -1 if limit is None else limit),
    ).fetchall()


def get_todo(
    conn: sqlite3.Connection, todo_id: str, *, include_deleted: bool = False
) -> sqlite3.Row:
    clause = "" if include_deleted else "AND e.deleted_at IS NULL"
    row = conn.execute(
        f"SELECT t.* FROM todos t JOIN entries e ON e.id = t.entry_id WHERE t.id = ? {clause}",
        (todo_id,),
    ).fetchone()
    if row is None:
        raise NotFoundError(f"No todo {todo_id!r}")
    return row


class Mention(NamedTuple):
    """Where a todo's ID is named: its creating entry, an entry line or another todo."""

    kind: Literal["origin", "entry", "todo"]
    row: sqlite3.Row
    # The whole body for the origin, the naming line of an entry, or the todo's text.
    text: str


def todo_mentions(conn: sqlite3.Connection, todo_id: str) -> list[Mention]:
    """The creating entry, then visible entry lines and todos naming the ID, oldest first."""
    todo = get_todo(conn, todo_id)
    named = re.compile(rf"(?<![\d-]){re.escape(todo_id)}(?!\d)")
    pattern = f"%{escape_like(todo_id)}%"
    found: list[Mention] = []
    entries = conn.execute(
        "SELECT * FROM entries WHERE deleted_at IS NULL AND id != ? AND body LIKE ? ESCAPE '\\'",
        (todo["entry_id"], pattern),
    )
    for entry in entries:
        for line in entry["body"].splitlines():
            match = TODO_RE.match(line)
            # Lines of stored todos are listed as todos.
            if named.search(line) and not (match and match.group("id")):
                found.append(Mention("entry", entry, line))
    todos = conn.execute(
        "SELECT t.* FROM todos t JOIN entries e ON e.id = t.entry_id "
        "WHERE e.deleted_at IS NULL AND t.id != ? AND t.text LIKE ? ESCAPE '\\'",
        (todo_id, pattern),
    )
    found += [Mention("todo", row, row["text"]) for row in todos if named.search(row["text"])]
    found.sort(key=lambda item: (item.row["created_at"], item.kind, item.row["id"]))
    origin = get_entry(conn, todo["entry_id"])
    return [Mention("origin", origin, origin["body"]), *found]


def todo_history(conn: sqlite3.Connection, todo_id: str) -> list[sqlite3.Row]:
    get_todo(conn, todo_id)
    return conn.execute(
        "SELECT * FROM todo_events WHERE todo_id = ? ORDER BY at, id", (todo_id,)
    ).fetchall()


def _todo_due_change(
    conn: sqlite3.Connection,
    cfg: Config,
    row: sqlite3.Row,
    due: date | Literal["auto", "none"] | None,
    today: date,
) -> tuple[str | None, str | None] | None:
    if due is None:
        return None
    if due == "none":
        new_due, event_note = None, None
    elif due == "auto":
        computed = default_due(max(_entry_date(conn, cfg, row), today), cfg)
        new_due = computed.isoformat() if computed else None
        event_note = "auto"
    else:
        new_due, event_note = due.isoformat(), None
    if new_due == row["due"]:
        return None
    return new_due, event_note


def _entry_date(conn: sqlite3.Connection, cfg: Config, row: sqlite3.Row) -> date:
    """The local date of the entry holding a todo."""
    entry = conn.execute(
        "SELECT local_date FROM entries WHERE id = ?", (row["entry_id"],)
    ).fetchone()
    assert entry is not None
    return cfg.parse_iso_date(entry["local_date"])


def _planned_iso(
    conn: sqlite3.Connection,
    cfg: Config,
    row: sqlite3.Row,
    scheduled: date | Literal["auto", "none"],
    due: str | None,
    today: date,
) -> str | None:
    if scheduled == "none":
        return None
    if scheduled == "auto":
        deadline = cfg.parse_iso_date(due) if due else None
        planned = default_plan(max(_entry_date(conn, cfg, row), today), cfg, deadline)
        return planned.isoformat() if planned else None
    return scheduled.isoformat()


def overloaded_days(conn: sqlite3.Connection, cfg: Config, today: date) -> list[tuple[date, int]]:
    """Workdays with more open todos than max_per_workday, from today on.

    A todo counts on its planned day, else its due date; earlier days count as today.
    """
    if cfg.max_per_workday == 0:
        return []
    rows = conn.execute(
        """SELECT MAX(COALESCE(t.scheduled, t.due), ?) AS day, COUNT(*) AS count
           FROM todos t JOIN entries e ON e.id = t.entry_id
           WHERE e.deleted_at IS NULL AND t.status = 'open'
             AND COALESCE(t.scheduled, t.due) IS NOT NULL
           GROUP BY day HAVING count > ? ORDER BY day""",
        (today.isoformat(), cfg.max_per_workday),
    )
    days = [(cfg.parse_iso_date(row["day"]), row["count"]) for row in rows]
    return [(day, count) for day, count in days if cfg.is_working_day(day)]


def _todo_date_changes(
    conn: sqlite3.Connection,
    cfg: Config,
    row: sqlite3.Row,
    due: date | Literal["auto", "none"] | None,
    scheduled: date | Literal["auto", "none"] | None,
    plan_note: str | None,
    today: date,
) -> list[tuple[str, str | None, str | None, str | None]]:
    """(column, old, new, event note) for each date that changes."""
    changes: list[tuple[str, str | None, str | None, str | None]] = []
    due_change = _todo_due_change(conn, cfg, row, due, today)
    if due_change is not None:
        changes.append(("due", row["due"], *due_change))
    if scheduled is not None:
        new_due = next((new for field, _, new, _ in changes if field == "due"), row["due"])
        new_plan = _planned_iso(conn, cfg, row, scheduled, new_due, today)
        if new_plan != row["scheduled"]:
            event_note = plan_note or ("auto" if scheduled == "auto" else None)
            changes.append(("scheduled", row["scheduled"], new_plan, event_note))
    if changes:
        after = {"due": row["due"], "scheduled": row["scheduled"]}
        after.update((field, new) for field, _, new, _ in changes)
        check_plan(after["scheduled"], after["due"])
    return changes


def _todo_text_change(text: str | None, row: sqlite3.Row) -> str | None:
    if text is None:
        return None
    text = text.strip()
    if not text:
        raise InputError("Todo text cannot be empty")
    if len(text.splitlines()) > 1:
        raise InputError("Todo text must be a single line")
    return None if text == row["text"] else text


def _blocked_change(
    row: sqlite3.Row, status: object, block: str | None, unblock: bool
) -> list[tuple[str, str | None, str | None]]:
    """(event action, old reason, new reason) if the blocked reason changes.

    status is the new one, if it changes; leaving 'open' always unblocks.
    """
    status = status or row["status"]
    old = row["blocked"]
    if block is None:
        if old is not None and (unblock or status != "open"):
            return [("unblocked", old, None)]
        return []
    reason = block.strip()
    if unblock:
        raise InputError("Cannot block and unblock at once")
    if not reason:
        raise InputError("A blocked todo needs a reason")
    if len(reason.splitlines()) > 1:
        raise InputError("The blocked reason must be a single line")
    if status != "open":
        raise InputError(f"Todo {row['id']} is not open")
    return [] if reason == old else [("blocked", old, reason)]


def _note_events(note: str | None) -> list[tuple[str, None, None, str]]:
    if note is None:
        return []
    note = note.strip()
    if not note:
        raise InputError("Note cannot be empty")
    return [("note", None, None, note)]


def _shift_start(cfg: Config, row: sqlite3.Row, key: str) -> date:
    """The date a shift of due or plan counts from."""
    if key == "due":
        stored, missing = row["due"], "no due date"
    else:
        stored, missing = row["scheduled"] or row["due"], "no planned or due date"
    if not stored:
        raise InputError(f"Todo {row['id']} has {missing} to move; give a date instead")
    return cfg.parse_iso_date(stored)


def _resolve_shifts(
    cfg: Config,
    row: sqlite3.Row,
    due: date | Shift | Literal["auto", "none"] | None,
    scheduled: date | Shift | Literal["auto", "none"] | None,
    today: date,
    notes: list[str],
) -> tuple[date | Literal["auto", "none"] | None, date | Literal["auto", "none"] | None]:
    """Turn shifts into dates, from the dates the todo has now."""
    if isinstance(due, Shift):
        due, warned = shift_day("due", due, _shift_start(cfg, row, "due"), today, cfg)
        notes += warned
    if isinstance(scheduled, Shift):
        start = _shift_start(cfg, row, "plan")
        scheduled, warned = shift_day("plan", scheduled, start, today, cfg)
        notes += warned
    return due, scheduled


def edit_todo(
    conn: sqlite3.Connection,
    cfg: Config,
    todo_id: str,
    *,
    status: str | None = None,
    due: date | Shift | Literal["auto", "none"] | None = None,
    scheduled: date | Shift | Literal["auto", "none"] | None = None,
    priority: str | None = None,
    text: str | None = None,
    note: str | None = None,
    now: datetime | None = None,
    block: str | None = None,
    unblock: bool = False,
    base_text: str | None = None,
    today: date | None = None,
    notes: list[str] | None = None,
    logged: list[int] | None = None,
) -> bool:
    """Apply todo updates and append history events; return True if anything changed.

    Completing a todo also writes a DONE entry, if configured; its id is added to logged.
    Closing lines typed in an entry do not come through here, as that entry records them.
    """
    now = now if now is not None else datetime.now(cfg.tz)
    with transaction(conn):
        completes = status == "done" and get_todo(conn, todo_id)["status"] != "done"
        changed = _apply_todo_edit(
            conn,
            cfg,
            todo_id,
            status=status,
            due=due,
            scheduled=scheduled,
            priority=priority,
            text=text,
            note=note,
            now=now,
            base_text=base_text,
            block=block,
            unblock=unblock,
            today=today,
            notes=notes,
        )
        if completes and cfg.done_entry:
            entry_id = _insert_done_entry(conn, cfg, todo_id, note, now)
            if logged is not None:
                logged.append(entry_id)
        return changed


def _insert_done_entry(
    conn: sqlite3.Connection, cfg: Config, todo_id: str, note: str | None, now: datetime
) -> int:
    """The entry a typed closing line would make; the status is already set."""
    text = _todo_line_text(note or "")
    body = f"DONE[{todo_id}]: {text}" if text else f"DONE[{todo_id}]"
    cur = conn.execute(
        "INSERT INTO entries (created_at, tz, local_date, body) VALUES (?, ?, ?, ?)",
        (utc_iso(now), cfg.tz_name, now.astimezone(cfg.tz).date().isoformat(), body),
    )
    entry_id = cur.lastrowid
    assert entry_id is not None
    conn.executemany(
        "INSERT INTO entry_tags (entry_id, tag) VALUES (?, ?)",
        [(entry_id, tag) for tag in extract_tags(body)],
    )
    return entry_id


def _apply_todo_edit(
    conn: sqlite3.Connection,
    cfg: Config,
    todo_id: str,
    *,
    status: str | None = None,
    due: date | Shift | Literal["auto", "none"] | None = None,
    scheduled: date | Shift | Literal["auto", "none"] | None = None,
    priority: str | None = None,
    text: str | None = None,
    note: str | None = None,
    now: datetime | None = None,
    block: str | None = None,
    unblock: bool = False,
    base_text: str | None = None,
    plan_note: str | None = None,
    today: date | None = None,
    notes: list[str] | None = None,
) -> bool:
    """edit_todo inside a transaction the caller has opened."""
    row = get_todo(conn, todo_id)
    if base_text is not None and row["text"] != base_text:
        raise ConflictError(f"Todo {todo_id} changed since it was read")
    now = now if now is not None else datetime.now(cfg.tz)
    at = utc_iso(now)
    changes: dict[str, object] = {}
    events: list[tuple[str, str | None, str | None, str | None]] = []

    if status is not None and status != row["status"]:
        changes["status"] = status
        events.append(("status", row["status"], status, None))
    for action, old, new in _blocked_change(row, changes.get("status"), block, unblock):
        changes["blocked"] = new
        events.append((action, old, new, None))
    if priority is not None and priority != row["priority"]:
        changes["priority"] = priority
        events.append(("priority", row["priority"], priority, None))
    new_text = _todo_text_change(text, row)
    if new_text is not None:
        changes["text"] = new_text
        events.append(("text", row["text"], new_text, None))
    today = today or now.astimezone(cfg.tz).date()
    warned: list[str] = []
    new_due, new_plan = _resolve_shifts(cfg, row, due, scheduled, today, warned)
    if notes is not None:
        notes += _named(todo_id, warned)
    dates = _todo_date_changes(conn, cfg, row, new_due, new_plan, plan_note, today)
    for field, old, new, event_note in dates:
        changes[field] = new
        events.append((field, old, new, event_note))

    if changes:
        assignments = ", ".join(f"{key} = ?" for key in changes)
        conn.execute(
            f"UPDATE todos SET {assignments} WHERE id = ?",
            (*changes.values(), todo_id),
        )
        if "text" in changes:
            conn.execute("DELETE FROM todo_tags WHERE todo_id = ?", (todo_id,))
            conn.executemany(
                "INSERT INTO todo_tags (todo_id, tag) VALUES (?, ?)",
                [(todo_id, tag) for tag in extract_tags(str(changes["text"]))],
            )
            _refresh_entry_snapshot(conn, row["entry_id"])
    events += _note_events(note)
    conn.executemany(
        """INSERT INTO todo_events (todo_id, at, action, old_value, new_value, note)
           VALUES (?, ?, ?, ?, ?, ?)""",
        [(todo_id, at, *event) for event in events],
    )
    return bool(events)


def _plan_items(conn: sqlite3.Connection, cfg: Config) -> list[Item]:
    """Open, visible todos with a planned or due date."""
    rows = conn.execute(
        """SELECT t.* FROM todos t JOIN entries e ON e.id = t.entry_id
           WHERE e.deleted_at IS NULL AND t.status = 'open'
             AND COALESCE(t.scheduled, t.due) IS NOT NULL"""
    )
    return [
        Item(
            row["id"],
            cfg.parse_iso_date(row["scheduled"] or row["due"]),
            cfg.parse_iso_date(row["due"]) if row["due"] else None,
            row["priority"],
        )
        for row in rows
    ]


def workday_loads(conn: sqlite3.Connection, cfg: Config, today: date) -> Counter[date]:
    """Open todos per planned or due day, earlier days counted as today."""
    return Counter(max(item.day, today) for item in _plan_items(conn, cfg))


def reschedule(
    conn: sqlite3.Connection,
    cfg: Config,
    today: date,
    *,
    keep: frozenset[str] = frozenset(),
    unfinished: bool = False,
    apply: bool = False,
    check: Callable[[Plan], None] | None = None,
) -> Plan:
    """Propose moves and, with apply, write them in the transaction that computed them."""

    def propose() -> Plan:
        items = _plan_items(conn, cfg)
        return make_plan(items, today, cfg, keep=keep, unfinished=unfinished)

    if not apply:
        return propose()
    with transaction(conn):
        plan = propose()
        if check:
            check(plan)
        for move in plan.moves:
            _apply_todo_edit(conn, cfg, move.id, scheduled=move.new, plan_note="rescheduled")
        return plan


def postpone_todo(
    conn: sqlite3.Connection,
    cfg: Config,
    todo_id: str,
    today: date,
    to: date | None = None,
    *,
    by: Shift | None = None,
    notes: list[str] | None = None,
) -> tuple[date | None, date]:
    """Move the plan of an open todo: by a shift, on to, else to the next workday with room.

    Return (old planned or due date, new planned date).
    """
    with transaction(conn):
        row = get_todo(conn, todo_id)
        if row["status"] != "open":
            raise InputError(f"Todo {todo_id} is not open")
        stored = row["scheduled"] or row["due"]
        old = cfg.parse_iso_date(stored) if stored else None
        if by is not None:
            to, warned = shift_day("plan", by, _shift_start(cfg, row, "plan"), today, cfg)
            if notes is not None:
                notes += _named(todo_id, warned)
        elif to is None:
            start = max(old or today, today)
            due = cfg.parse_iso_date(row["due"]) if row["due"] else None
            load: dict[date, int] = {}
            for item in _plan_items(conn, cfg):
                load[item.day] = load.get(item.day, 0) + 1
            to = free_workday(start, due, load, cfg)
            if to is None:
                raise InputError(
                    f"No free workday after {cfg.fmt_date(start)} up to the due date of "
                    f"{todo_id}; change --due or use --to"
                )
        elif to < today:
            raise InputError(f"Cannot postpone to a past date: {cfg.fmt_date(to)}")
        _apply_todo_edit(
            conn,
            cfg,
            todo_id,
            scheduled=to,
            plan_note="advanced" if by and by.sign < 0 else "postponed",
        )
        return old, to


def _day_sections(conn: sqlite3.Connection, cfg: Config, first: date, last: date) -> list[Section]:
    """The entries from first to last as sections, oldest first, times in each entry's zone."""
    rows = conn.execute(
        "SELECT * FROM entries WHERE local_date BETWEEN ? AND ? AND deleted_at IS NULL "
        "ORDER BY local_date, created_at, id",
        (first.isoformat(), last.isoformat()),
    ).fetchall()
    sections = []
    for row in rows:
        created = parse_utc(row["created_at"]).astimezone(cfg.with_zone(row["tz"]).tz)
        body = editor_entry_body(cfg, row["body"], entry_todos(conn, row["id"]))
        on = date.fromisoformat(row["local_date"])
        sections.append(Section(f"{created:%H:%M}", row["id"], trim_blank_lines(body), 0, on))
    return sections


def day_text(conn: sqlite3.Connection, cfg: Config, day: date, last: date | None = None) -> str:
    """The editable text of a day, up to last; save_day takes it back as base."""
    with transaction(conn):
        return render_day(_day_sections(conn, cfg, day, last or day), day)


class DayResult(NamedTuple):
    """Entry IDs and todo rows that saving a day text touched."""

    added: list[int]
    updated: list[int]
    deleted: list[int]
    todos: list[sqlite3.Row]
    closed: list[sqlite3.Row]
    notes: list[str]


@contextmanager
def _in_section(section: Section) -> Generator[None]:
    """Say which section an input error is in."""
    try:
        yield
    except InputError as exc:
        where = (
            f"Section at line {section.line}"
            if section.entry_id is None
            else f"Entry #{section.entry_id}"
        )
        raise InputError(f"{where}: {exc}") from exc


def _add_section(
    conn: sqlite3.Connection,
    cfg: Config,
    day: date,
    last: date,
    section: Section,
    now: datetime,
    dated: Dated,
    notes: list[str],
) -> tuple[int, list[sqlite3.Row], list[sqlite3.Row]]:
    # Text without a header means now, whichever date heading it is under.
    if section.time is not None:
        when = cfg.parse_datetime(f"{section.day.isoformat()}T{section.time:0>5}")
    elif day <= now.astimezone(cfg.tz).date() <= last:
        when = now
    else:
        raise InputError("Put a '## HH:MM' header above text for a day other than today")
    parsed = parse_entry(section.body)
    for todo in parsed.todos:
        if todo.id is not None:
            raise InputError(f"Todo {todo.id} is not in this entry; write 'TODO:' for a new one")
    return _insert_entry(conn, cfg, parsed, when, now.astimezone(cfg.tz).date(), dated, notes)


def _edit_section(
    conn: sqlite3.Connection,
    cfg: Config,
    section: Section,
    stored: Section,
    now: datetime,
    dated: Dated,
    notes: list[str],
) -> tuple[bool, list[sqlite3.Row], list[sqlite3.Row]]:
    assert section.entry_id is not None and section.time is not None
    time = f"{section.time:0>5}"
    text = section.body if section.body != stored.body else None
    at = f"{section.day.isoformat()}T{time}" if time != stored.time else None
    if text is None and at is None:
        return False, [], []
    row = get_entry(conn, section.entry_id)
    base = editor_entry_body(cfg, row["body"], entry_todos(conn, section.entry_id))
    return _edit_entry(
        conn,
        cfg,
        section.entry_id,
        text=text,
        at=at,
        editor_base=base,
        now=now,
        dated=dated,
        notes=notes,
    )


def _bare(body: str) -> str:
    """A section body without todo IDs and field tokens, to recognise stale text.

    Text with a repeated token stays whole.
    """
    lines = body.splitlines()
    for index, line in enumerate(lines):
        match = TODO_RE.match(line)
        if match:
            text = match.group("text").strip()
            with suppress(InputError):
                text = split_todo_fields(text)[0]
            lines[index] = f"TODO: {text}"
    return "\n".join(lines)


def adopt_ids(
    sections: list[Section], stored: dict[int, Section], adoptable: frozenset[int]
) -> list[Section]:
    """Give a section that lost its #ID that of the one entry it can only be.

    An editor that saves before reloading the file sends new entries again without IDs.
    """
    named = {s.entry_id for s in sections}
    gone = [s for entry_id, s in stored.items() if entry_id in adoptable - named]

    def alike(section: Section, old: Section) -> bool:
        # Text without a header may have been stored on a later day than its heading.
        if section.time is not None and section.day != old.day:
            return False
        if section.time is not None and f"{section.time:0>5}" == old.time:
            return True
        return bool(section.body) and _bare(section.body).startswith(_bare(old.body))

    unnamed = [s for s in sections if s.entry_id is None]
    result = []
    for section in sections:
        matches = [old for old in gone if section.entry_id is None and alike(section, old)]
        if len(matches) == 1 and sum(alike(other, matches[0]) for other in unnamed) == 1:
            old = matches[0]
            time = section.time or old.time
            section = replace(section, entry_id=old.entry_id, time=time, day=old.day)
        result.append(section)
    return result


def _check_place(
    cfg: Config, section: Section, stored: dict[int, Section], first: date, last: date
) -> None:
    """Refuse a date the file does not hold, and an entry moved to another date."""
    if not first <= section.day <= last:
        raise InputError(
            f"Line {section.line}: {cfg.fmt_date(section.day)} is not in this file; "
            "open that day with 'dayledger day'"
        )
    if section.entry_id is None:
        return
    old = stored.get(section.entry_id)
    if old is None:
        raise InputError(f"Line {section.line}: this day has no entry #{section.entry_id}")
    if old.day != section.day:
        raise InputError(
            f"Entry #{section.entry_id} is on {cfg.fmt_date(old.day)} and cannot move to "
            "another date here; use 'dayledger entry edit --at'"
        )


def save_day(
    conn: sqlite3.Connection,
    cfg: Config,
    day: date,
    text: str,
    *,
    base: str,
    now: datetime,
    delete: frozenset[int] = frozenset(),
    adoptable: frozenset[int] = frozenset(),
    last: date | None = None,
    dated: Dated | None = None,
) -> DayResult:
    """Apply an edited day text in one transaction.

    The text holds day, and the days after it up to last.
    base is the day_text the edit started from. Entries whose section is gone or
    emptied are soft-deleted, but only those named in delete. A section without #ID
    may stand for a missing entry only if that is named in adoptable.
    dated keeps the day each TODO line was first saved, so text sent again after
    midnight keeps its dates; a successful save adds to it.
    """
    sections = parse_day(text, day)
    last = last or day
    seen = dict(dated or {})
    with transaction(conn):
        rows = _day_sections(conn, cfg, day, last)
        if render_day(rows, day) != base:
            raise ConflictError(f"The entries of {cfg.fmt_date(day)} changed elsewhere")
        stored = {s.entry_id: s for s in rows if s.entry_id is not None}
        sections = adopt_ids(sections, stored, adoptable)
        for section in sections:
            _check_place(cfg, section, stored, day, last)
        kept = {s.entry_id for s in sections if s.body}
        gone = [entry_id for entry_id in stored if entry_id not in kept]
        if not delete.issuperset(gone):
            raise DeletionsNeeded(tuple(gone))
        result = DayResult([], [], gone, [], [], [])
        for section in sections:
            if not section.body:
                continue
            with _in_section(section):
                if section.entry_id is None:
                    entry_id, todos, closed = _add_section(
                        conn, cfg, day, last, section, now, seen, result.notes
                    )
                    result.added.append(entry_id)
                else:
                    changed, todos, closed = _edit_section(
                        conn, cfg, section, stored[section.entry_id], now, seen, result.notes
                    )
                    if changed:
                        result.updated.append(section.entry_id)
            result.todos.extend(todos)
            result.closed.extend(closed)
        for entry_id in gone:
            _delete_entry(conn, entry_id)
    if dated is not None:
        dated.update(seen)
    return result


def _todo_table(todos: list[sqlite3.Row], cfg: Config) -> list[str]:
    """Markdown lines for an entry's todo table."""
    lines = [
        "Todos:",
        "",
        "| ID | Status | Due | Plan | Priority | Text |",
        "| --- | --- | --- | --- | --- | --- |",
    ]
    for todo in todos:
        due = cfg.fmt_date(todo["due"]) if todo["due"] else "-"
        plan = cfg.fmt_date(todo["scheduled"]) if todo["scheduled"] else "-"
        text = (
            str(todo["text"])
            .replace("|", "\\|")
            .replace("\r\n", "\\n")
            .replace("\n", "\\n")
            .replace("\r", "\\n")
        )
        status = todo["status"]
        if todo["blocked"]:
            status += f" (blocked: {todo['blocked'].replace('|', chr(92) + '|')})"
        cells = (todo["id"], status, due, plan, todo["priority"], text)
        lines.append("| " + " | ".join(cells) + " |")
    lines.append("")
    return lines


def export_markdown(conn: sqlite3.Connection, cfg: Config) -> str:
    """Render entries and todo metadata as a one-way Markdown backup."""
    entries = conn.execute(
        "SELECT * FROM entries WHERE deleted_at IS NULL ORDER BY local_date, created_at, id"
    ).fetchall()
    out: list[str] = []
    current_day: str | None = None
    for entry in entries:
        day = entry["local_date"]
        if day != current_day:
            if current_day is not None:
                out.append("")
            out.append(f"# {day}")
            out.append("")
            current_day = day
        out.append(f"## #{entry['id']} {cfg.fmt_datetime(parse_utc(entry['created_at']))}")
        out.append("")
        out.append(entry["body"])
        out.append("")

        todos = entry_todos(conn, entry["id"])
        if todos:
            out.extend(_todo_table(todos, cfg))
    return "\n".join(out).rstrip() + "\n" if out else ""


def _check_replaceable(conn: sqlite3.Connection, target: Path) -> None:
    """Refuse to overwrite anything that is not an idle database or an empty file."""
    live = Path(conn.execute("PRAGMA database_list").fetchone()["file"])
    for suffix in ("", "-wal", "-shm", "-journal"):
        own = live.with_name(live.name + suffix)
        same_file = not target.is_symlink() and target.exists() and own.exists()
        if target.absolute() == own or (same_file and target.samefile(own)):
            raise InputError(f"Backup target is part of the live journal: {target}")
    for suffix in ("-wal", "-journal"):
        log = target.with_name(target.name + suffix)
        if log.exists() and log.stat().st_size:
            raise InputError(f"Backup target has a leftover log file: {log}")
    if target.is_symlink() or not target.exists():
        return
    if not target.is_file():
        raise InputError(f"Backup target is not a regular file: {target}")
    with target.open("rb") as handle:
        header = handle.read(16)
    if header and header != b"SQLite format 3\x00":
        raise DatabaseError(f"Backup failed for {target}: file is not a database")


def _move_into_place(source: Path, target: Path, *, force: bool) -> None:
    """Rename source to target; a symlink at target is replaced, never followed."""
    if force:
        source.replace(target)
        return
    try:
        # Reserve the name: fails for any existing file or symlink, even a dangling one.
        os.close(os.open(target, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600))
    except FileExistsError as exc:
        raise InputError(f"Backup target exists: {target} (use --force to overwrite)") from exc
    try:
        source.replace(target)
    except BaseException:
        target.unlink(missing_ok=True)
        raise


def default_backup_path(cfg: Config, now: datetime) -> Path:
    stamp = now.astimezone(cfg.tz).strftime("%Y%m%d-%H%M%S")
    return cfg.data_dir / "backups" / f"journal-{stamp}.db"


def _new_epoch(conn: sqlite3.Connection) -> None:
    """Give a copy its own change-log epoch, so cursors reset if it is restored."""
    # Copies made before a migration have no change log yet.
    if conn.execute("SELECT 1 FROM sqlite_master WHERE name = 'change_meta'").fetchone():
        with conn:
            conn.execute("UPDATE change_meta SET epoch = lower(hex(randomblob(8)))")


def backup_db(conn: sqlite3.Connection, target: Path, *, force: bool = False) -> Path:
    try:
        if os.path.lexists(target) and not force:
            raise InputError(f"Backup target exists: {target} (use --force to overwrite)")
        _check_replaceable(conn, target)
        target.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        # Written in a private directory, so nobody can redirect or read the copy.
        with tempfile.TemporaryDirectory(dir=target.parent, prefix=".backup-") as work:
            copy = Path(work) / "backup.db"
            _create_private(copy)
            with closing(sqlite3.connect(copy)) as dest:
                conn.backup(dest)
                _new_epoch(dest)
            _move_into_place(copy, target, force=force)
    except OSError as exc:
        raise InputError(f"Cannot write {target}: {exc}") from exc
    except sqlite3.Error as exc:
        raise DatabaseError(f"Backup failed for {target}: {exc}") from exc
    return target
