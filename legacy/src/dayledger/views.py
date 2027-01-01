"""Serializers and text escaping shared by output front ends."""

from __future__ import annotations

import re
import sqlite3

from .db import Mention, entry_todos
from .parse import extract_tags

# Bidi controls, zero-width characters and line separators. ZWNJ and ZWJ stay:
# emoji and several scripts need them.
_INVISIBLE = r"\u061c\u200b\u200e\u200f\u2028-\u202e\u2060\u2066-\u2069\ufeff"
# Control characters except tab and newline (C0, DEL and C1), plus the above.
_CONTROL_RE = re.compile(rf"[\x00-\x08\x0b-\x1f\x7f-\x9f{_INVISIBLE}]")
# json.dumps already escapes C0 but leaves these raw.
_JSON_CONTROL_RE = re.compile(rf"[\x7f-\x9f{_INVISIBLE}]")


def _escape(match: re.Match[str]) -> str:
    code = ord(match[0])
    return f"\\x{code:02x}" if code <= 0xFF else f"\\u{code:04x}"


def clean(text: str) -> str:
    """Make control characters visible so stored text cannot drive the terminal."""
    return _CONTROL_RE.sub(_escape, text.replace("\r\n", "\n"))


def escape_json(text: str) -> str:
    """Escape what json.dumps leaves raw; the result is still the same JSON."""
    return _JSON_CONTROL_RE.sub(lambda m: f"\\u{ord(m[0]):04x}", text)


def todo_to_dict(row: sqlite3.Row) -> dict[str, object]:
    return {
        "id": row["id"],
        "entry_id": row["entry_id"],
        "text": row["text"],
        "status": row["status"],
        "due": row["due"],
        "scheduled": row["scheduled"],
        "priority": row["priority"],
        "blocked": row["blocked"],
        "created_at": row["created_at"],
        "tags": list(extract_tags(row["text"])),
    }


def mention_to_dict(item: Mention) -> dict[str, object]:
    row = item.row
    return {
        "kind": item.kind,
        "entry_id": row["entry_id"] if item.kind == "todo" else row["id"],
        "todo_id": row["id"] if item.kind == "todo" else None,
        "status": row["status"] if item.kind == "todo" else None,
        "created_at": row["created_at"],
        "text": item.text,
    }


def entry_to_dict(
    conn: sqlite3.Connection, row: sqlite3.Row, todos: list[sqlite3.Row] | None = None
) -> dict[str, object]:
    """Pass todos if the caller has already read this entry's."""
    if todos is None:
        todos = entry_todos(conn, row["id"])
    return {
        "id": row["id"],
        "created_at": row["created_at"],
        "tz": row["tz"],
        "local_date": row["local_date"],
        "body": row["body"],
        "tags": list(extract_tags(row["body"])),
        "todos": [todo_to_dict(t) for t in todos],
        "deleted_at": row["deleted_at"],
    }
