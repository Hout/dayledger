"""Command-line interface for dayledger."""

from __future__ import annotations

import argparse
import json
import os
import shlex
import shutil
import signal
import sqlite3
import subprocess
import sys
import tempfile
import textwrap
from collections.abc import Callable, Generator
from contextlib import contextmanager
from datetime import date, datetime
from pathlib import Path
from typing import Literal, TextIO

from .changes import Feed
from .config import Config, find_data_dir, load_config, parse_utc, utc_iso
from .dayedit import DayEditor, LiveFile, now_in
from .db import (
    SQLITE_MAX_INT,
    DayResult,
    Match,
    Mention,
    add_entry,
    all_tags,
    backup_db,
    blocked_since,
    check_schema,
    connect,
    default_backup_path,
    delete_entry,
    edit_entry,
    edit_todo,
    editor_entry_body,
    entry_todos,
    export_markdown,
    get_entry,
    get_todo,
    init_db,
    list_deleted_entries,
    list_entries,
    list_todos,
    overloaded_days,
    postpone_todo,
    rename_tags,
    rename_tags_with_backup,
    reschedule,
    restore_entry,
    todo_history,
    todo_mentions,
)
from .demo import seed
from .errors import DatabaseError, InputError, JournalError, NotFoundError
from .parse import extract_tags, ignored_lines, ignored_warning, normalize_tag, parse_entry
from .todos import Plan, Shift, changed_days, resolve_day, resolve_todo_id
from .trust import check_owner, is_trusted, trust
from .views import clean, entry_to_dict, escape_json, mention_to_dict, todo_to_dict
from .watch import watch


def _echo(text: str = "", *, file: TextIO | None = None) -> None:
    """Print human-readable output; use for everything that is not JSON or export."""
    print(clean(text), file=file)


def _add_tag_filters(parser: argparse.ArgumentParser) -> None:
    parser.add_argument(
        "--tag", action="append", default=[], help="Has this tag (repeat to require several)"
    )
    parser.add_argument(
        "--not-tag", action="append", default=[], help="Lacks this tag (repeatable)"
    )
    parser.add_argument("--untagged", action="store_true", help="Has no tags")


def _add_list_search_parsers(sub: argparse._SubParsersAction[argparse.ArgumentParser]) -> None:
    p_add = sub.add_parser("add", help="Add a timestamped entry")
    p_add.add_argument("text", nargs="?", help="Entry text (or pipe on stdin)")
    p_add.add_argument("--text", dest="text_opt", help="Entry text, or '-' to read stdin")
    p_add.add_argument(
        "--at", help="Explicit timestamp (ISO 8601 with offset, or configured format)"
    )
    p_add.add_argument("--tz", help="IANA timezone for this entry (overrides config)")
    p_add.add_argument("-e", "--editor", action="store_true", help="Compose entry in $EDITOR")

    for name, help_text in (
        ("list", "List entries"),
        ("search", "Full-text search in entries and todos"),
    ):
        p = sub.add_parser(name, help=help_text)
        if name == "search":
            p.add_argument("query")
        else:
            p.set_defaults(query=None)
        p.add_argument("--date", help="Entry local date (or YYYY-MM-DD)")
        p.add_argument("--from", dest="from_date", help="First local date (or YYYY-MM-DD)")
        p.add_argument("--to", dest="to_date", help="Last local date (or YYYY-MM-DD)")
        _add_tag_filters(p)
        p.add_argument("--limit", type=int, default=20, help="Max entries (0 = all)")
        p.add_argument("--json", action="store_true", help="Output JSON")
        p.add_argument("--oneline", "--compact", action="store_true", help="One line per entry")

    sub.add_parser("tags", help="List all tags with counts")

    p_tag = sub.add_parser("tag", help="Rename or merge a tag")
    tag_sub = p_tag.add_subparsers(dest="tag_command", required=True)
    p_rename = tag_sub.add_parser("rename", help="Rename a tag in all entries and todos")
    p_rename.add_argument("old")
    p_rename.add_argument("new")
    p_rename.add_argument("--merge", action="store_true", help="Allow an existing new tag")
    p_rename.add_argument("--dry-run", action="store_true", help="Only count the changes")


def _add_todo_parsers(sub: argparse._SubParsersAction[argparse.ArgumentParser]) -> None:
    p_todos = sub.add_parser("todos", help="List todos")
    p_todos.add_argument("--status", choices=["open", "done", "cancelled"])
    p_todos.add_argument("--search", help="Text in the todo or its tags")
    _add_tag_filters(p_todos)
    p_todos.add_argument("--priority", choices=["low", "normal", "high"])
    p_todos.add_argument("--due-before", help="Due strictly before date (or YYYY-MM-DD)")
    p_todos.add_argument("--due-after", help="Due strictly after date (or YYYY-MM-DD)")
    p_todos.add_argument("--overdue", action="store_true", help="Open todos past due")
    p_todos.add_argument("--no-due", action="store_true", help="Todos without a due date")
    p_todos.add_argument(
        "--blocked", action="store_true", help="Blocked todos, longest blocked first"
    )
    p_todos.add_argument(
        "--completed", action="store_true", help="Done todos, latest completion first"
    )
    p_todos.add_argument(
        "--from", dest="from_date", help="With --completed: completed on or after date"
    )
    p_todos.add_argument(
        "--to", dest="to_date", help="With --completed: completed on or before date"
    )
    p_todos.add_argument("--json", action="store_true", help="Output JSON")
    p_todos.add_argument("--oneline", "--compact", action="store_true", help="One line per todo")
    p_todos.add_argument(
        "--watch",
        action="store_true",
        help="Full-screen list of open todos, redrawn when the journal changes",
    )
    p_todos.add_argument(
        "--wrap",
        action="store_true",
        help="With --watch: wrap long todos, indented to the text after the ID",
    )

    p_todo = sub.add_parser("todo", help="Inspect or update a todo")
    todo_sub = p_todo.add_subparsers(dest="todo_command", required=True)
    p_find = todo_sub.add_parser("find", help="Find todos by text or tag")
    p_find.add_argument("query")
    p_show = todo_sub.add_parser("show", help="Show one todo")
    p_show.add_argument("id")
    p_show.add_argument("--json", action="store_true", help="Output JSON")
    p_edit = todo_sub.add_parser("edit", help="Update status, due date, priority, text, or note")
    p_edit.add_argument("id")
    p_edit.add_argument("--status", choices=["open", "done", "cancelled"])
    p_edit.add_argument(
        "--due", help="Date, today, tomorrow, mon..sun, 2w, +1w or -1w (shift), 'auto', or 'none'"
    )
    p_edit.add_argument(
        "--plan", help="Date, today, tomorrow, mon..sun, 2w, +1w or -1w (shift), 'auto', or 'none'"
    )
    p_edit.add_argument("--priority", choices=["low", "normal", "high"])
    p_edit.add_argument("--text", help="Replace todo text")
    p_edit.add_argument("--note", help="Append a history note")
    block = p_edit.add_mutually_exclusive_group()
    block.add_argument("--blocked", metavar="REASON", help="Mark the todo blocked")
    block.add_argument("--unblock", action="store_true", help="Clear the blocked state")
    p_hist = todo_sub.add_parser("history", help="Show todo change history")
    p_hist.add_argument("id")
    p_later = todo_sub.add_parser("postpone", help="Plan a todo on a later day")
    p_later.add_argument("id")
    move = p_later.add_mutually_exclusive_group()
    move.add_argument(
        "--to", help="Date, today, tomorrow, mon..sun or 2w (default: next with room)"
    )
    move.add_argument("--by", help="Move its planned (else due) date on by 3d, 2w, 1m...")
    p_sooner = todo_sub.add_parser("advance", help="Plan a todo on an earlier day")
    p_sooner.add_argument("id")
    p_sooner.add_argument("--by", required=True, help="Move its planned (else due) date back")

    p_plan = sub.add_parser("plan", help="Spread todos over workdays that have room")
    p_plan.add_argument("--apply", action="store_true", help="Write the moves")
    p_plan.add_argument(
        "--unfinished", action="store_true", help="Move everything left for today or earlier"
    )
    p_plan.add_argument(
        "--keep", action="append", default=[], metavar="ID", help="Leave this todo (repeatable)"
    )


def _add_entry_export_backup_parsers(
    sub: argparse._SubParsersAction[argparse.ArgumentParser],
) -> None:
    p_entry = sub.add_parser("entry", help="Inspect, update, or delete an entry")
    entry_sub = p_entry.add_subparsers(dest="entry_command", required=True)
    p_entry_show = entry_sub.add_parser("show", help="Show one entry")
    p_entry_show.add_argument("id", type=int)
    p_entry_show.add_argument("--json", action="store_true", help="Output JSON")
    p_entry_edit = entry_sub.add_parser("edit", help="Update entry prose, timestamp, or zone")
    p_entry_edit.add_argument("id", type=int)
    p_entry_edit.add_argument(
        "--text", help="Replace prose ('-' reads stdin); TODO lines preserved"
    )
    p_entry_edit.add_argument(
        "-e", "--editor", action="store_true", help="Edit text and TODO lines in $EDITOR"
    )
    p_entry_edit.add_argument("--at", help="Explicit timestamp (ISO 8601 or configured format)")
    p_entry_edit.add_argument("--tz", help="IANA timezone for this entry")
    p_entry_delete = entry_sub.add_parser("delete", help="Delete an entry (soft delete)")
    p_entry_delete.add_argument("id", type=int)
    p_entry_restore = entry_sub.add_parser("restore", help="Restore a soft-deleted entry")
    p_entry_restore.add_argument("id", type=int)
    p_entry_deleted = entry_sub.add_parser("deleted", help="List soft-deleted entries")
    p_entry_deleted.add_argument("--limit", type=int, default=20, help="Max entries (0 = all)")
    p_entry_deleted.add_argument("--json", action="store_true", help="Output JSON")
    p_entry_deleted.add_argument(
        "--oneline", "--compact", action="store_true", help="One line per entry"
    )

    p_export = sub.add_parser("export", help="Export journal to Markdown (one-way)")
    p_export.add_argument("--out", type=Path, help="Output path (default stdout)")
    p_backup = sub.add_parser("backup", help="Create a WAL-safe SQLite backup")
    p_backup.add_argument("path", nargs="?", type=Path)
    p_backup.add_argument("--force", action="store_true", help="Overwrite existing backup")


def _add_day_parser(sub: argparse._SubParsersAction[argparse.ArgumentParser]) -> None:
    p_day = sub.add_parser("day", help="Edit one day's entries and todos as one text")
    p_day.add_argument("date", nargs="?", help="Day as format.date or YYYY-MM-DD (default today)")
    p_day.add_argument(
        "--live", action="store_true", help="Apply every save and show new IDs in the editor"
    )
    p_day.add_argument("--editor-cmd", help="Editor command for this run")


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="dayledger",
        description="Local-first CLI journal with timestamps, tags, and todos.",
    )
    parser.add_argument("--dir", type=Path, help="Journal data directory (default ./data)")
    parser.add_argument("--config", type=Path, help="Config file (default <dir>/config.toml)")
    sub = parser.add_subparsers(dest="command", required=True)
    _add_list_search_parsers(sub)
    _add_day_parser(sub)
    _add_todo_parsers(sub)
    _add_entry_export_backup_parsers(sub)
    sub.add_parser("trust", help="Allow use of the journal found from this directory")
    p_serve = sub.add_parser("serve", help="Serve the web API on 127.0.0.1")
    p_serve.add_argument("--port", type=int, default=8765, help="Port (0 = any free port)")
    p_demo = sub.add_parser("demo", help="Serve a throwaway journal with sample data")
    # Not 8765: a browser tab keeps unsaved text per port, so drafts would cross over.
    p_demo.add_argument("--port", type=int, default=0, help="Port (default: any free port)")
    return parser


def _locate_journal(args: argparse.Namespace) -> tuple[Path, bool]:
    """Return (data_dir, discovered); discovered means the user did not name it."""
    env_dir = os.environ.get("DAYLEDGER_DIR")
    if args.dir is not None:
        return args.dir.expanduser(), False
    if env_dir:
        return Path(env_dir).expanduser(), False
    data_dir, _ = find_data_dir(Path.cwd())
    return data_dir, True


def _record_new_journal(data_dir: Path, *, required: bool) -> None:
    """Trust a journal we are about to create, unless creating it is bound to fail."""
    ancestor = next(path for path in data_dir.absolute().parents if path.exists())
    if not os.access(ancestor, os.W_OK):
        return
    try:
        trust(data_dir)
    except InputError:
        # A named journal works without the trust list.
        if required:
            raise


def _require_trusted(data_dir: Path) -> None:
    if not is_trusted(data_dir):
        raise InputError(
            f"Untrusted journal at {data_dir}. If it is yours, run 'dayledger trust'; "
            "otherwise use --dir."
        )
    check_owner(data_dir)


def _open_journal_dir(args: argparse.Namespace) -> tuple[Path, Config]:
    """Check trust, load config and create the directory, in that order."""
    data_dir, discovered = _locate_journal(args)
    present = os.path.lexists(data_dir)
    if present and discovered:
        _require_trusted(data_dir)
    cfg = load_config(data_dir, args.config)
    # Record before creating, so a parallel first run never sees an untrusted directory.
    if not present:
        _record_new_journal(data_dir, required=discovered)
    _create_journal_dir(data_dir)
    # Again: someone else may have created it since we looked.
    if discovered:
        check_owner(data_dir)
    return data_dir, cfg


def _create_journal_dir(data_dir: Path) -> None:
    """Create a missing journal directory, keeping its contents out of git."""
    try:
        try:
            data_dir.mkdir(mode=0o700, parents=True)
        except FileExistsError:
            if not data_dir.is_dir():
                raise
            return
        (data_dir / ".gitignore").write_text("*\n", encoding="utf-8")
    except OSError as exc:
        raise InputError(f"Cannot create journal directory {data_dir}: {exc}") from exc


def cmd_trust(args: argparse.Namespace) -> int:
    # Runs before anything in the journal is read.
    data_dir, _ = _locate_journal(args)
    if not data_dir.is_dir():
        raise NotFoundError(f"No journal at {data_dir}")
    check_owner(data_dir)
    trust(data_dir)
    _echo(f"trusted {data_dir.resolve()}")
    return 0


def _interrupt(signum: int, frame: object) -> None:
    raise KeyboardInterrupt


@contextmanager
def _stop_signals_interrupt() -> Generator[None]:
    """Make closing the terminal or a plain kill unwind like Ctrl-C, so cleanup runs."""
    names = ("SIGTERM", "SIGHUP")
    signums = [getattr(signal, name) for name in names if hasattr(signal, name)]
    previous = [(signum, signal.signal(signum, _interrupt)) for signum in signums]
    try:
        yield
    finally:
        for signum, handler in previous:
            signal.signal(signum, handler)


def cmd_demo(args: argparse.Namespace) -> int:
    # Never looks for, reads or trusts a real journal.
    if args.dir is not None:
        raise InputError("demo uses its own temporary journal; do not pass --dir")
    with (
        _stop_signals_interrupt(),
        tempfile.TemporaryDirectory(prefix="journal-demo-") as work,
    ):
        data_dir = Path(work)
        cfg = load_config(data_dir, args.config)
        db_path = data_dir / "dayledger.db"
        conn = connect(db_path)
        try:
            init_db(conn)
            seed(conn, cfg, datetime.now(cfg.tz))
        finally:
            conn.close()
        _echo("note: demo journal with sample data; deleted on exit", file=sys.stderr)
        return cmd_serve(args, cfg, db_path)


def run(args: argparse.Namespace) -> int:
    if args.command == "trust":
        return cmd_trust(args)
    if args.command == "demo":
        return cmd_demo(args)
    data_dir, cfg = _open_journal_dir(args)
    db_path = data_dir / "dayledger.db"
    new_db = not db_path.exists()
    if new_db:
        _echo(f"note: creating new journal in {data_dir}", file=sys.stderr)
    conn = connect(db_path)
    try:
        init_db(conn)
        if args.command != "serve":
            return dispatch(args, cfg, conn)
    finally:
        conn.close()
    # The server opens its own connection for each request.
    return cmd_serve(args, cfg, db_path)


def _announce(url: str) -> None:
    _echo(url)
    sys.stdout.flush()


def cmd_serve(args: argparse.Namespace, cfg: Config, db_path: Path) -> int:
    # Imported here so that other commands do not load the HTTP server.
    from .server import serve

    serve(cfg, db_path, args.port, _announce)
    return 0


def dispatch(args: argparse.Namespace, cfg: Config, conn: sqlite3.Connection) -> int:
    commands = {
        "add": cmd_add,
        "day": cmd_day,
        "list": cmd_list,
        "search": cmd_list,
        "tags": cmd_tags,
        "tag": cmd_tags,
        "todos": cmd_todos,
        "todo": cmd_todo,
        "plan": cmd_plan,
        "entry": cmd_entry,
        "export": cmd_export,
        "backup": cmd_backup,
    }
    return commands[args.command](args, cfg, conn)


def fmt_datetime(cfg: Config, utc_text: str) -> str:
    return cfg.fmt_datetime(parse_utc(utc_text))


def _local_date(cfg: Config, utc_text: str) -> str:
    return cfg.fmt_date(parse_utc(utc_text).astimezone(cfg.tz).date())


def fmt_blocked(row: sqlite3.Row, cfg: Config) -> str:
    """A todo from the blocked list, with the age of its block."""
    since = parse_utc(row["blocked_since"]).astimezone(cfg.tz).date()
    days = max((now_in(cfg.tz).date() - since).days, 0)
    return f"[{row['id']}] {row['text']}  blocked {days}d: {row['blocked']}"


def fmt_todo(row: sqlite3.Row, cfg: Config) -> str:
    due = cfg.fmt_date(row["due"]) if row["due"] else "-"
    tags = extract_tags(row["text"])
    tag_suffix = "  " + " ".join(f"#{tag}" for tag in tags) if tags else ""
    plan = f"  plan {cfg.fmt_date(row['scheduled'])}" if row["scheduled"] else ""
    head = f"[{row['id']}] {row['text']}  due {due}{plan}"
    blocked = f"  blocked: {row['blocked']}" if row["blocked"] else ""
    return f"{head}  {row['priority']}  {row['status']}{tag_suffix}{blocked}"


def emit_json(data: object) -> None:
    text = json.dumps(data, ensure_ascii=False)
    print(escape_json(text))


def _json_oneline_conflict(args: argparse.Namespace) -> None:
    if args.json and args.oneline:
        raise InputError("--json and --oneline cannot be used together")


def _sql_limit(args: argparse.Namespace) -> int:
    """Validate --limit (0 = all) and keep it within SQLite's integer range."""
    if args.limit < 0:
        raise InputError("--limit must be >= 0")
    return min(args.limit or SQLITE_MAX_INT, SQLITE_MAX_INT)


def _require_text(text: str, source: str) -> None:
    """Reject undecodable input (lone surrogates) and NUL characters."""
    try:
        text.encode("utf-8")
    except UnicodeEncodeError as exc:
        raise InputError(f"{source} is not valid UTF-8") from exc
    if "\0" in text:
        raise InputError(f"{source} contains a NUL character")


def _read_stdin() -> str:
    try:
        text = sys.stdin.read()
    except UnicodeDecodeError as exc:
        raise InputError("Stdin is not valid UTF-8") from exc
    _require_text(text, "Stdin")
    return text


def _read_stdin_text() -> str:
    piped = not sys.stdin.isatty()
    return _read_stdin() if piped else ""


def resolve_editor(override: str | None = None) -> list[str]:
    names = ("DAYLEDGER_EDITOR", "VISUAL", "EDITOR")
    editor = override or next(filter(None, map(os.environ.get, names)), "vi")
    try:
        cmd = shlex.split(editor)
    except ValueError as exc:
        raise InputError(f"Invalid editor command {editor!r}: {exc}") from exc
    # These return at once unless told to wait for the file to be closed.
    if cmd and Path(cmd[0]).name in ("code", "codium") and not {"--wait", "-w"} & set(cmd):
        cmd.append("--wait")
    return cmd


def _run_editor(cmd: list[str], path: Path) -> None:
    try:
        result = subprocess.run([*cmd, str(path)], check=False)  # noqa: S603
    except FileNotFoundError as exc:
        raise InputError(f"Editor not found: {cmd[0]}") from exc
    except OSError as exc:
        raise InputError(f"Cannot run editor {cmd[0]}: {exc}") from exc
    if result.returncode != 0:
        raise InputError(f"Editor exited with status {result.returncode}")


def _require_editor(override: str | None = None) -> list[str]:
    cmd = resolve_editor(override)
    if not cmd:
        raise InputError("No editor configured; set $DAYLEDGER_EDITOR, $VISUAL or $EDITOR")
    return cmd


def edit_text_in_editor(initial: str = "", cmd: list[str] | None = None) -> str:
    cmd = cmd or _require_editor()
    with tempfile.NamedTemporaryFile(
        mode="w", encoding="utf-8", suffix=".md", prefix="journal-", delete=False
    ) as handle:
        handle.write(initial)
        tmp = Path(handle.name)
    keep = False
    try:
        _run_editor(cmd, tmp)
        text = tmp.read_text(encoding="utf-8")
        if "\0" in text:
            keep = True
            raise InputError(f"Editor file contains a NUL character; your text was kept in {tmp}")
        return text
    except UnicodeDecodeError as exc:
        keep = True
        raise InputError(f"Editor file is not valid UTF-8; your text was kept in {tmp}") from exc
    except OSError as exc:
        raise InputError(f"Cannot read editor file {tmp}: {exc}") from exc
    finally:
        if not keep:
            tmp.unlink(missing_ok=True)


def _keep_rejected_text(text: str) -> Path:
    with tempfile.NamedTemporaryFile(
        mode="w", encoding="utf-8", suffix=".md", prefix="journal-rejected-", delete=False
    ) as handle:
        handle.write(text)
    return Path(handle.name)


@contextmanager
def _keep_text_on_error(text: str | None) -> Generator[None]:
    """Save editor text (if any) to a temp file when the command fails."""
    try:
        yield
    except (JournalError, sqlite3.Error) as exc:
        if text is None:
            raise
        saved = _keep_rejected_text(text)
        if isinstance(exc, JournalError):
            kind, message = type(exc), str(exc)
        else:
            kind, message = DatabaseError, f"Database error: {exc}"
        raise kind(f"{message}; your text was saved to {saved}") from exc


def _resolve_add_text(args: argparse.Namespace) -> str:
    if sum([args.text is not None, args.text_opt is not None, args.editor]) > 1:
        raise InputError("Provide entry text via one of: argument, --text, or --editor")
    if args.editor:
        text = edit_text_in_editor()
    elif args.text_opt == "-":
        text = _read_stdin()
    elif args.text_opt is not None:
        text = args.text_opt
    elif args.text is not None:
        text = args.text
    else:
        # Only read stdin as a fallback: it may belong to a surrounding shell loop.
        text = _read_stdin_text()
    if not text.strip():
        raise InputError("Entry text is required")
    return text


def _warn_ignored(text: str, before: str = "") -> None:
    for line in ignored_lines(text, before):
        _echo(ignored_warning(line), file=sys.stderr)


def cmd_add(args: argparse.Namespace, cfg: Config, conn: sqlite3.Connection) -> int:
    # Validate options first so a bad --at/--tz cannot discard text typed in the editor.
    entry_cfg = cfg.with_zone(args.tz) if args.tz else cfg
    at = entry_cfg.parse_datetime(args.at, now_in(entry_cfg.tz).date()) if args.at else None
    text = _resolve_add_text(args)
    now = at or datetime.now(entry_cfg.tz)
    notes: list[str] = []
    with _keep_text_on_error(text if args.editor else None):
        entry_id, todos, closed = add_entry(
            conn,
            entry_cfg,
            parse_entry(text),
            now,
            today=now_in(entry_cfg.tz).date(),
            notes=notes,
        )
    created = parse_utc(utc_iso(now)).astimezone(entry_cfg.tz)
    _echo(f"#{entry_id} {created.strftime(cfg.datetime_format)} {entry_cfg.tz_name}")
    _warn_ignored(text)
    _warn_dates(notes)
    for todo in (*todos, *closed):
        _echo("  " + fmt_todo(todo, cfg))
    # Read again: the entry may have closed a todo it created.
    _warn_overload(conn, cfg, [get_todo(conn, todo["id"]) for todo in todos])
    return 0


# Editors in the terminal, where --live messages and questions would garble the screen.
_TERMINAL_EDITORS = frozenset({"vi", "vim", "view", "nvim", "nano"})


def _confirm(question: str) -> bool:
    if not sys.stdin.isatty():
        return False
    _echo(f"{question} [y/N]", file=sys.stderr)
    try:
        return input().strip().lower() in ("y", "yes")
    except EOFError:
        return False


def _report_day(conn: sqlite3.Connection, cfg: Config, result: DayResult) -> None:
    changes = (("added", result.added), ("updated", result.updated), ("deleted", result.deleted))
    parts = [f"{verb} {', '.join(f'#{i}' for i in ids)}" for verb, ids in changes if ids]
    _echo("; ".join(parts) or "no changes")
    for todo in (*result.todos, *result.closed):
        _echo("  " + fmt_todo(todo, cfg))
    _warn_overload(
        conn, cfg, [get_todo(conn, todo["id"], include_deleted=True) for todo in result.todos]
    )
    sys.stdout.flush()


_Rows = list[sqlite3.Row]


def _group_open(rows: _Rows, today: str) -> tuple[_Rows, _Rows, _Rows, _Rows]:
    """Split open todos into overdue, blocked, due or planned up to today, and later; each once."""
    overdue: _Rows = []
    blocked: _Rows = []
    current: _Rows = []
    later: _Rows = []
    for row in rows:
        if row["due"] and row["due"] < today:
            overdue.append(row)
        elif row["blocked"]:
            blocked.append(row)
        elif any(row[key] and row[key] <= today for key in ("due", "scheduled")):
            current.append(row)
        else:
            later.append(row)
    return overdue, blocked, current, later


def _print_due(conn: sqlite3.Connection, cfg: Config) -> None:
    """Open todos that are overdue, blocked, or due or planned up to today; each once."""
    today = now_in(cfg.tz).date().isoformat()
    overdue, blocked, current, _ = _group_open(list_todos(conn, status="open"), today)
    for title, rows in (("overdue", overdue), ("blocked", blocked), ("today", current)):
        if rows:
            _echo(f"{title}:")
            for row in rows:
                _echo("  " + fmt_todo(row, cfg))


def cmd_day(args: argparse.Namespace, cfg: Config, conn: sqlite3.Connection) -> int:
    today = now_in(cfg.tz).date()
    day = cfg.parse_date(args.date, today) if args.date else today
    cmd = _require_editor(args.editor_cmd)
    editor = DayEditor(
        conn,
        cfg,
        day,
        report=lambda result: _report_day(editor.conn, cfg, result),
        say=lambda message: _echo(message, file=sys.stderr),
        confirm=_confirm,
    )
    if not args.live:
        base = editor.text()
        text = edit_text_in_editor(base, cmd)
        if text == base:
            _echo("no changes")
            return 0
        with _keep_text_on_error(text):
            editor.apply(text, base)
        return 0
    if Path(cmd[0]).name in _TERMINAL_EDITORS:
        raise InputError(
            f"--live needs an editor that reloads changed files, not {Path(cmd[0]).name}; "
            "set $DAYLEDGER_EDITOR, or run without --live"
        )
    live = LiveFile(editor)
    live.open()
    if editor.follows:
        _print_due(conn, cfg)
    sys.stdout.flush()
    try:
        live.run(cmd)
    except KeyboardInterrupt:
        live.sync()
    finally:
        clean = live.close()
    return 0 if clean else 1


def _entry_date_bounds(cfg: Config, args: argparse.Namespace) -> tuple[str | None, str | None]:
    today = now_in(cfg.tz).date()
    start = cfg.parse_date(args.from_date, today) if args.from_date else None
    end = cfg.parse_date(args.to_date, today) if args.to_date else None
    from_utc = cfg.local_day_bounds_utc(start)[0] if start else None
    to_utc = cfg.local_day_bounds_utc(end)[1] if end else None
    return from_utc, to_utc


def _match(args: argparse.Namespace, text: str | None) -> Match:
    return Match(
        text=text, tags=tuple(args.tag), not_tags=tuple(args.not_tag), untagged=args.untagged
    )


def _newest(
    fetch: Callable[[int], list[sqlite3.Row]], args: argparse.Namespace
) -> list[sqlite3.Row]:
    """Fetch up to --limit entries, and say when there are more."""
    limit = _sql_limit(args)
    rows = fetch(min(limit + 1, SQLITE_MAX_INT))
    if len(rows) > limit:
        rows = rows[:limit]
        _echo(f"showing the newest {limit}; --limit 0 shows all", file=sys.stderr)
    return rows


def _print_entries(entries: list[sqlite3.Row], cfg: Config, *, oneline: bool) -> None:
    for entry in entries:
        head = f"#{entry['id']} {fmt_datetime(cfg, entry['created_at'])}"
        if entry["deleted_at"]:
            head += f" (deleted {fmt_datetime(cfg, entry['deleted_at'])})"
        if oneline:
            first = entry["body"].splitlines()[0] if entry["body"] else ""
            _echo(f"{head} {first}".rstrip())
        else:
            _echo(head)
            _echo(entry["body"])
            _echo()


def cmd_list(args: argparse.Namespace, cfg: Config, conn: sqlite3.Connection) -> int:
    _json_oneline_conflict(args)
    _sql_limit(args)
    on_date = cfg.parse_date(args.date, now_in(cfg.tz).date()) if args.date else None
    from_utc, to_utc = _entry_date_bounds(cfg, args)
    match = _match(args, args.query)
    entries = _newest(
        lambda limit: list_entries(
            conn,
            on_date=on_date,
            created_after_utc=from_utc,
            created_before_utc=to_utc,
            match=match,
            limit=limit,
        ),
        args,
    )
    if args.json:
        emit_json([entry_to_dict(conn, e) for e in entries])
    else:
        _print_entries(entries, cfg, oneline=bool(args.oneline))
    return 0


def cmd_tags(args: argparse.Namespace, cfg: Config, conn: sqlite3.Connection) -> int:
    if args.command == "tag":
        return cmd_tag_rename(args, cfg, conn)
    for row in all_tags(conn):
        _echo(f"{row['tag']}  ({row['count']})")
    return 0


def cmd_tag_rename(args: argparse.Namespace, cfg: Config, conn: sqlite3.Connection) -> int:
    old, new = normalize_tag(args.old), normalize_tag(args.new)
    backup = None
    if args.dry_run:
        result = rename_tags(conn, old, new, merge=args.merge, dry_run=True)
    else:
        result, backup = rename_tags_with_backup(
            conn, cfg, old, new, merge=args.merge, now=datetime.now(cfg.tz)
        )
    verb = "would rename" if args.dry_run else "renamed"
    summary = (
        f"{verb} #{old} -> #{new}: {_plural(result.entries, 'entry', 'entries')}, "
        f"{_plural(result.todos, 'todo', 'todos')}"
    )
    if result.deleted_entries:
        deleted = _plural(result.deleted_entries, "deleted entry", "deleted entries")
        summary += f" (including {deleted})"
    _echo(summary)
    if backup:
        _echo(f"backup: {backup}")
    return 0


def _plural(count: int, one: str, many: str) -> str:
    return f"{count} {one if count == 1 else many}"


def _stdout_is_tty() -> bool:
    return sys.stdout.isatty()


def _check_watch(args: argparse.Namespace) -> None:
    if args.json or args.oneline:
        raise InputError("--watch cannot be combined with --json or --oneline")
    if args.completed or args.blocked:
        raise InputError("--watch lists open todos; not with --completed or --blocked")
    if args.status not in (None, "open"):
        raise InputError("--watch lists open todos only")
    if not _stdout_is_tty():
        raise InputError("--watch needs a terminal")


def _home_relative(path: Path) -> str:
    """The journal folder as shown in the watch header, with the home folder as ~."""
    full = path.expanduser().absolute()
    try:
        return str(Path("~") / full.relative_to(Path.home()))
    except ValueError:
        return str(full)


def _wrap_todo(row: sqlite3.Row, cfg: Config, width: int) -> list[str]:
    """A todo line wrapped to width, continuation lines indented to the text after the ID."""
    line = clean(fmt_todo(row, cfg))
    hang = len(f"[{row['id']}] ")
    wrapped = textwrap.wrap(
        line,
        width=max(width, 2 + hang + 10),
        initial_indent="  ",
        subsequent_indent=" " * (2 + hang),
        replace_whitespace=False,
        break_on_hyphens=False,
    )
    return [part.rstrip() for part in wrapped] or ["  "]


def _watch_lines(
    rows: _Rows,
    cfg: Config,
    today: date,
    now: datetime,
    height: int,
    width: int | None = None,
) -> list[str]:
    """The watch screen, cut to height lines with a note on what was left out.

    With a width, long todos wrap there instead of being clipped by the terminal.
    """
    where = _home_relative(cfg.data_dir)
    shown: list[tuple[str, bool]] = [
        (f"{cfg.fmt_date(today)} {now:%H:%M} · {len(rows)} open · {where}", False)
    ]
    titles = ("overdue", "blocked", "today", "later")
    for title, group in zip(titles, _group_open(rows, today.isoformat()), strict=True):
        if group:
            shown += [("", False), (f"{title}:", False)]
            for row in group:
                if width is None:
                    shown.append(("  " + fmt_todo(row, cfg), True))
                else:
                    first, *rest = _wrap_todo(row, cfg, width)
                    shown.append((first, True))
                    shown += [(part, False) for part in rest]
    # The last line stays empty, so that drawing never scrolls the screen.
    room = max(height - 1, 3)
    if len(shown) > room:
        left = sum(is_todo for _, is_todo in shown[room - 1 :])
        shown = [*shown[: room - 1], (f"… {left} more", False)]
    return [clean(line) for line, _ in shown]


def _watch_todos(args: argparse.Namespace, cfg: Config, conn: sqlite3.Connection) -> int:
    def draw(today: date, width: int, height: int) -> list[str]:
        check_schema(feed.conn)
        rows = _query_todos(args, cfg, feed.conn, "open", today)
        wrap = width if args.wrap else None
        return _watch_lines(rows, cfg, today, now_in(cfg.tz), height, wrap)

    # Bad options fail here, before the screen is taken over.
    _query_todos(args, cfg, conn, "open")
    path = Path(conn.execute("PRAGMA database_list").fetchone()["file"])
    with Feed(path) as feed, _stop_signals_interrupt():
        watch(
            feed.version,
            today=lambda: now_in(cfg.tz).date(),
            size=lambda: tuple(shutil.get_terminal_size()),
            lines=draw,
            out=sys.stdout,
        )
    return 0


def cmd_todos(args: argparse.Namespace, cfg: Config, conn: sqlite3.Connection) -> int:
    _json_oneline_conflict(args)
    if args.wrap and not args.watch:
        raise InputError("--wrap needs --watch")
    if args.watch:
        _check_watch(args)
    if not args.completed and (args.from_date or args.to_date):
        raise InputError("--from and --to need --completed")
    if args.completed and args.status not in (None, "done"):
        raise InputError("--completed lists done todos only")
    if args.completed and args.blocked:
        raise InputError("--blocked cannot be combined with --completed")
    if args.watch:
        return _watch_todos(args, cfg, conn)
    rows = _query_todos(args, cfg, conn, args.status)
    _print_todos(rows, cfg, as_json=args.json, completed=args.completed, blocked=args.blocked)
    return 0


def _query_todos(
    args: argparse.Namespace,
    cfg: Config,
    conn: sqlite3.Connection,
    status: str | None,
    today: date | None = None,
) -> list[sqlite3.Row]:
    after, before = _entry_date_bounds(cfg, args)
    return list_todos(
        conn,
        status=status,
        match=_match(args, args.search),
        priority=args.priority,
        due_before=_filter_day(cfg, args.due_before),
        due_after=_filter_day(cfg, args.due_after),
        overdue=args.overdue,
        no_due=args.no_due,
        completed=args.completed,
        completed_after_utc=after,
        completed_before_utc=before,
        today=today or datetime.now(cfg.tz).date(),
        blocked=args.blocked,
    )


def _print_todos(
    rows: list[sqlite3.Row], cfg: Config, *, as_json: bool, completed: bool, blocked: bool
) -> None:
    if as_json:
        extra = ("completed_at",) if completed else ("blocked_since",) if blocked else ()
        emit_json([{**todo_to_dict(row), **{key: row[key] for key in extra}} for row in rows])
        return
    for row in rows:
        when = f"{fmt_datetime(cfg, row['completed_at'])}  " if completed else ""
        _echo(when + (fmt_blocked(row, cfg) if blocked else fmt_todo(row, cfg)))


def _todo_show(row: sqlite3.Row, cfg: Config, since: str | None) -> None:
    _echo(f"id:       {row['id']}")
    _echo(f"entry:    #{row['entry_id']}")
    _echo(f"text:     {row['text']}")
    _echo(f"status:   {row['status']}")
    if since:
        _echo(f"blocked:  since {_local_date(cfg, since)}: {row['blocked']}")
    _echo(f"due:      {cfg.fmt_date(row['due']) if row['due'] else '-'}")
    _echo(f"plan:     {cfg.fmt_date(row['scheduled']) if row['scheduled'] else '-'}")
    _echo(f"priority: {row['priority']}")
    _echo(f"created:  {fmt_datetime(cfg, row['created_at'])}")
    _echo(f"tags:     {' '.join('#' + t for t in extract_tags(row['text'])) or '-'}")


def _todo_mentions(mentions: list[Mention], cfg: Config) -> None:
    origin, *others = mentions
    _echo(f"entry text (#{origin.row['id']}):")
    for line in origin.text.rstrip("\n").splitlines():
        _echo(f"  {line}")
    if not others:
        return
    _echo("mentioned in:")
    for item in others:
        when = fmt_datetime(cfg, item.row["created_at"])
        if item.kind == "todo":
            _echo(f"  {when}  todo {item.row['id']} ({item.row['status']})  {item.text}")
        else:
            _echo(f"  {when}  #{item.row['id']}  {item.text.strip()}")


def _todo_history(events: list[sqlite3.Row], cfg: Config) -> None:
    for event in events:
        parts = [fmt_datetime(cfg, event["at"]), event["action"]]
        if event["old_value"] is not None or event["new_value"] is not None:
            parts.append(f"{event['old_value'] or '-'} -> {event['new_value'] or '-'}")
        if event["note"]:
            parts.append(f"({event['note']})")
        _echo("  ".join(parts))


def _warn_overload(conn: sqlite3.Connection, cfg: Config, todos: list[sqlite3.Row]) -> None:
    """Warn about full workdays that one of these todos is now on."""
    today = datetime.now(cfg.tz).date()
    planned = {row["scheduled"] or row["due"] for row in todos if row["status"] == "open"}
    days = {max(date.fromisoformat(day), today) for day in planned if day}
    for day, count in overloaded_days(conn, cfg, today):
        if day in days:
            message = f"{cfg.fmt_date(day)} has {count} open todos (max {cfg.max_per_workday})"
            _echo(f"warning: {message}; run 'dayledger plan'", file=sys.stderr)


def _warn_dates(notes: list[str]) -> None:
    for note in notes:
        _echo(f"warning: {note}", file=sys.stderr)


def _parse_due(
    cfg: Config, key: str, value: str | None, notes: list[str]
) -> date | Shift | Literal["auto", "none"] | None:
    if value is None or value == "auto" or value == "none":
        return value
    if value.startswith(("+", "-")):
        return Shift("-".join(value[1:].split()), -1 if value.startswith("-") else 1)
    return _parse_day(cfg, key, value, notes)


def _filter_day(cfg: Config, text: str | None) -> date | None:
    return cfg.parse_date(text, now_in(cfg.tz).date()) if text else None


def _parse_day(cfg: Config, key: str, text: str, notes: list[str]) -> date:
    """A date option that also takes the words of a due: token, counted from today."""
    today = now_in(cfg.tz).date()
    try:
        return cfg.parse_date(text, today)
    except InputError:
        word = "-".join(text.split())
        if word.lower() == "none":
            raise
        day, warned = resolve_day(key, word, today, cfg)
        assert day is not None
        notes.extend(warned)
        return day


def _todo_edit(
    args: argparse.Namespace, cfg: Config, conn: sqlite3.Connection, todo_id: str
) -> None:
    before = get_todo(conn, todo_id)
    typed: list[str] = []
    # Shift warnings already name their todo.
    shifted: list[str] = []
    logged: list[int] = []
    changed = edit_todo(
        conn,
        cfg,
        todo_id,
        status=args.status,
        due=_parse_due(cfg, "due", args.due, typed),
        scheduled=_parse_due(cfg, "plan", args.plan, typed),
        priority=args.priority,
        text=args.text,
        note=args.note,
        block=args.blocked,
        unblock=args.unblock,
        today=now_in(cfg.tz).date(),
        notes=shifted,
        logged=logged,
    )
    suffix = f" (logged as #{logged[0]})" if logged else ""
    _echo(f"[{todo_id}] {'updated' if changed else 'no changes'}{suffix}")
    _warn_dates([f"{todo_id} {note}" for note in typed] + shifted)
    after = get_todo(conn, todo_id)
    if any(before[key] != after[key] for key in ("status", "due", "scheduled")):
        _warn_overload(conn, cfg, [after])


def _todo_move(
    args: argparse.Namespace, cfg: Config, conn: sqlite3.Connection, todo_id: str
) -> None:
    """postpone and advance."""
    typed: list[str] = []
    shifted: list[str] = []
    to = by = None
    if args.todo_command == "advance":
        by = Shift(args.by, -1)
    elif args.by:
        by = Shift(args.by)
    elif args.to:
        to = _parse_day(cfg, "plan", args.to, typed)
    today = now_in(cfg.tz).date()
    old, new = postpone_todo(conn, cfg, todo_id, today, to, by=by, notes=shifted)
    was = f" (was {cfg.fmt_date(old)})" if old else ""
    _echo(f"[{todo_id}] planned {cfg.fmt_date(new)}{was}")
    _warn_dates([f"{todo_id} {note}" for note in typed] + shifted)
    _warn_overload(conn, cfg, [get_todo(conn, todo_id)])


def cmd_todo(args: argparse.Namespace, cfg: Config, conn: sqlite3.Connection) -> int:
    sub = args.todo_command
    if sub == "find":
        for row in list_todos(conn, match=Match(text=args.query)):
            _echo(fmt_todo(row, cfg))
        return 0
    todo_id = resolve_todo_id(conn, args.id)
    if sub == "show":
        row = get_todo(conn, todo_id)
        since = blocked_since(conn, todo_id)
        if args.json:
            mentions = [mention_to_dict(item) for item in todo_mentions(conn, todo_id)]
            emit_json(todo_to_dict(row) | {"mentions": mentions})
        else:
            _todo_show(row, cfg, since)
            _todo_mentions(todo_mentions(conn, todo_id), cfg)
        return 0
    if sub == "edit":
        _todo_edit(args, cfg, conn, todo_id)
        return 0
    if sub in ("postpone", "advance"):
        _todo_move(args, cfg, conn, todo_id)
        return 0
    if sub == "history":
        _todo_history(todo_history(conn, todo_id), cfg)
        return 0
    raise JournalError(f"Unknown todo command: {sub}")


def _print_loads(plan: Plan, cfg: Config) -> None:
    """Load before and after, for days that are over the limit or change."""
    for day, old, new, limit in changed_days(plan, cfg):
        suffix = f"/{limit}" if limit else ""
        _echo(f"{cfg.fmt_date(day)}  {old}{suffix} -> {new}{suffix}")


def cmd_plan(args: argparse.Namespace, cfg: Config, conn: sqlite3.Connection) -> int:
    keep = frozenset(resolve_todo_id(conn, item) for item in args.keep)
    today = datetime.now(cfg.tz).date()
    plan = reschedule(conn, cfg, today, keep=keep, unfinished=args.unfinished, apply=args.apply)
    _print_loads(plan, cfg)
    if plan.moves:
        _echo("moves:")
        for move in plan.moves:
            text = get_todo(conn, move.id)["text"]
            _echo(f"  {move.id}  {cfg.fmt_date(move.old)} -> {cfg.fmt_date(move.new)}  {text}")
    else:
        _echo("nothing to move")
    if plan.conflicts:
        _echo("conflicts (no free workday up to the due date):")
        for todo_id, _ in plan.conflicts:
            row = get_todo(conn, todo_id)
            due = cfg.fmt_date(row["due"]) if row["due"] else "-"
            _echo(f"  {todo_id}  due {due}  {row['text']}")
    if plan.moves and not args.apply:
        _echo("dry run; add --apply to write these moves")
    return 0


def _entry_show(row: sqlite3.Row, todos: list[sqlite3.Row], cfg: Config) -> None:
    _echo(f"id:         #{row['id']}")
    _echo(f"created:    {fmt_datetime(cfg, row['created_at'])}")
    _echo(f"tz:         {row['tz']}")
    _echo(f"local_date: {cfg.fmt_date(row['local_date'])}")
    _echo(f"tags:       {' '.join('#' + t for t in extract_tags(row['body'])) or '-'}")
    if todos:
        _echo("todos:")
        for todo in todos:
            _echo("  " + fmt_todo(todo, cfg))
    _echo("body:")
    _echo(row["body"].rstrip("\n"))


def _resolve_entry_edit_text(
    args: argparse.Namespace, cfg: Config, conn: sqlite3.Connection, entry_id: int
) -> tuple[str | None, str | None]:
    """Return (new text, text the editor started from)."""
    if args.text is not None and args.editor:
        raise InputError("Use either --text or --editor, not both")
    if args.text is None and not args.editor:
        return None, None
    if args.editor:
        row = get_entry(conn, entry_id)
        base = editor_entry_body(cfg, row["body"], entry_todos(conn, entry_id))
        initial = base if base.endswith("\n") else base + "\n"
        return edit_text_in_editor(initial), base
    if args.text == "-":
        text = _read_stdin()
    else:
        text = args.text
    if not text.strip():
        raise InputError("Entry text is required")
    return text, None


def _cmd_entry_edit(
    args: argparse.Namespace, cfg: Config, conn: sqlite3.Connection, entry_id: int
) -> int:
    if args.text is None and args.at is None and args.tz is None and not args.editor:
        raise InputError("Give --text, --at, --tz, or --editor")
    text, editor_base = _resolve_entry_edit_text(args, cfg, conn, entry_id)
    before = "" if text is None else get_entry(conn, entry_id)["body"]
    notes: list[str] = []
    with _keep_text_on_error(text if args.editor else None):
        changed, todos, closed = edit_entry(
            conn,
            cfg,
            entry_id,
            text=text,
            at=args.at,
            tz=args.tz,
            editor_base=editor_base,
            today=now_in(cfg.tz).date(),
            notes=notes,
        )
    _echo(f"#{entry_id} {'updated' if changed else 'no changes'}")
    if text is not None:
        _warn_ignored(text, before)
    _warn_dates(notes)
    for todo in (*todos, *closed):
        _echo("  " + fmt_todo(todo, cfg))
    _warn_overload(conn, cfg, [get_todo(conn, todo["id"]) for todo in todos])
    return 0


def _cmd_entry_deleted(args: argparse.Namespace, cfg: Config, conn: sqlite3.Connection) -> int:
    _json_oneline_conflict(args)
    rows = _newest(lambda limit: list_deleted_entries(conn, limit=limit), args)
    if args.json:
        emit_json([entry_to_dict(conn, e) for e in rows])
    else:
        _print_entries(rows, cfg, oneline=bool(args.oneline))
    return 0


def _todo_count_suffix(count: int, state: str) -> str:
    return f" ({count} todo{'s' if count != 1 else ''} {state})" if count else ""


def cmd_entry(args: argparse.Namespace, cfg: Config, conn: sqlite3.Connection) -> int:
    sub = args.entry_command
    if sub == "deleted":
        return _cmd_entry_deleted(args, cfg, conn)
    entry_id = args.id
    if sub == "show":
        row = get_entry(conn, entry_id)
        todos = entry_todos(conn, entry_id)
        if args.json:
            emit_json(entry_to_dict(conn, row))
        else:
            _entry_show(row, todos, cfg)
        return 0
    if sub == "edit":
        return _cmd_entry_edit(args, cfg, conn, entry_id)
    if sub == "delete":
        hidden = delete_entry(conn, entry_id)
        _echo(f"#{entry_id} deleted{_todo_count_suffix(hidden, 'hidden')}")
        return 0
    if sub == "restore":
        shown = restore_entry(conn, entry_id)
        _echo(f"#{entry_id} restored{_todo_count_suffix(shown, 'visible')}")
        return 0
    raise JournalError(f"Unknown entry command: {sub}")


def cmd_export(args: argparse.Namespace, cfg: Config, conn: sqlite3.Connection) -> int:
    content = export_markdown(conn, cfg)
    if not args.out:
        sys.stdout.write(clean(content) if sys.stdout.isatty() else content)
        return 0
    try:
        _write_atomic(args.out, content)
    except OSError as exc:
        raise InputError(f"Cannot write {args.out}: {exc}") from exc
    return 0


def _write_atomic(target: Path, content: str) -> None:
    target.parent.mkdir(parents=True, exist_ok=True)
    handle = tempfile.NamedTemporaryFile(
        mode="w", encoding="utf-8", dir=target.parent, prefix=".export-", delete=False
    )
    tmp = Path(handle.name)
    try:
        with handle:
            handle.write(content)
        tmp.replace(target)
    except BaseException:
        tmp.unlink(missing_ok=True)
        raise


def cmd_backup(args: argparse.Namespace, cfg: Config, conn: sqlite3.Connection) -> int:
    default = default_backup_path(cfg, datetime.now(cfg.tz))
    target = args.path or default
    if os.path.lexists(target) and args.path is None and not args.force:
        raise InputError(f"Default backup path exists: {target}; pass an explicit path or --force")
    _echo(str(backup_db(conn, target, force=args.force)))
    return 0


def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv)
    try:
        # Path arguments are not str: filenames need not be UTF-8.
        for name, value in vars(args).items():
            if isinstance(value, str):
                _require_text(value, f"Argument {name!r}")
        code = run(args)
        # Flush here, so that a closed pipe is reported below and not at exit.
        sys.stdout.flush()
        return code
    except BrokenPipeError:
        # The reader went away (e.g. '| head'); drop the rest without a traceback.
        devnull = os.open(os.devnull, os.O_WRONLY)
        os.dup2(devnull, sys.stdout.fileno())
        os.close(devnull)
        return 1
    except JournalError as exc:
        _echo(f"error: {exc}", file=sys.stderr)
        return exc.exit_code
    except sqlite3.Error as exc:
        _echo(f"error: Database error: {exc}", file=sys.stderr)
        return DatabaseError.exit_code


if __name__ == "__main__":
    raise SystemExit(main())
