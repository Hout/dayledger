"""Entry text parsing: TODO lines, closing lines (DONE/CLOSE, CANCELLED/CANCEL) and hashtags."""

from __future__ import annotations

import re
from collections import Counter
from dataclasses import dataclass

from .errors import InputError

TODO_RE = re.compile(
    # An ID line may have no text: older versions stored such todos.
    r"^(?P<bullet>\s*[-*]\s*)?(?P<prefix>TODO(?P<id>\[\d{6}-[1-9]\d*\])?:(?(id)(?:\s+|$)|\s+))"
    r"(?P<text>(?(id).*|.+))$",
    re.IGNORECASE,
)
CLOSING_RE = re.compile(
    r"^(?:\s*[-*]\s*)?(?P<keyword>DONE|CLOSE|CANCELLED|CANCEL)\[(?P<id>\d{6}-[1-9]\d*)\](?::(?P<note>.*)|\s*)$",
    re.IGNORECASE,
)
BLOCKER_RE = re.compile(
    r"^(?:\s*[-*]\s*)?(?P<keyword>BLOCKED|UNBLOCKED)\[(?P<id>\d{6}-[1-9]\d*)\](?::(?P<note>.*)|\s*)$",
    re.IGNORECASE,
)
CLOSING_STATUS = {"done": "done", "close": "done", "cancelled": "cancelled", "cancel": "cancelled"}
TAG_RE = re.compile(r"(?<!\w)#([\w-]+)")
FIELD_RE = re.compile(r"(?P<key>due|plan|prio|priority):(?P<value>\S+)", re.IGNORECASE)


@dataclass(frozen=True)
class ParsedTodo:
    line_index: int
    id: str | None
    text: str


@dataclass(frozen=True)
class ParsedClosing:
    status: str
    id: str
    note: str | None


@dataclass(frozen=True)
class ParsedBlocker:
    blocked: bool
    id: str
    # The reason of a BLOCKED line, the note of an UNBLOCKED line.
    note: str | None


@dataclass(frozen=True)
class ParsedEntry:
    body: str
    tags: tuple[str, ...]
    todos: tuple[ParsedTodo, ...]
    closings: tuple[ParsedClosing, ...]
    blockers: tuple[ParsedBlocker, ...] = ()


def extract_tags(text: str) -> tuple[str, ...]:
    seen: dict[str, None] = {}
    for match in TAG_RE.finditer(text):
        seen[match.group(1).lower()] = None
    return tuple(seen)


def normalize_tag(name: str) -> str:
    """A tag name as stored: lowercased, without its optional '#'."""
    tag = name.removeprefix("#").lower()
    if extract_tags(f"#{tag}") != (tag,):
        raise InputError(f"Invalid tag name: {name!r} (use letters, digits, '_' or '-')")
    return tag


def rename_tag(text: str, old: str, new: str) -> str:
    """Replace whole #old tags, in any case, with #new."""
    return TAG_RE.sub(lambda m: f"#{new}" if m.group(1).lower() == old else m.group(0), text)


def parse_entry(text: str) -> ParsedEntry:
    lines = text.splitlines()
    todos: list[ParsedTodo] = []
    closings: list[ParsedClosing] = []
    blockers: list[ParsedBlocker] = []
    for index, line in enumerate(lines):
        closing = CLOSING_RE.match(line)
        if closing:
            note = (closing.group("note") or "").strip()
            status = CLOSING_STATUS[closing.group("keyword").lower()]
            closings.append(ParsedClosing(status, closing.group("id"), note or None))
        blocker = BLOCKER_RE.match(line)
        if blocker:
            note = (blocker.group("note") or "").strip() or None
            blocked = blocker.group("keyword").upper() == "BLOCKED"
            blockers.append(ParsedBlocker(blocked, blocker.group("id"), note))
        match = TODO_RE.match(line)
        if match and match.group("text").strip():
            todo_id = match.group("id")
            if todo_id is not None:
                todo_id = todo_id[1:-1]
            todos.append(
                ParsedTodo(
                    line_index=index,
                    id=todo_id,
                    text=match.group("text").strip(),
                )
            )
    return ParsedEntry(
        body=text,
        tags=extract_tags(text),
        todos=tuple(todos),
        closings=tuple(closings),
        blockers=tuple(blockers),
    )


def ignored_lines(text: str, before: str = "") -> list[str]:
    """TODO and closing lines that indentation turns into plain text; only those not in before."""
    seen = Counter(ignored_lines(before)) if before else Counter()
    ignored: list[str] = []
    for line in text.splitlines():
        stripped = line.strip()
        keywords = (TODO_RE, CLOSING_RE, BLOCKER_RE)
        if not line[:1].isspace() or any(pattern.match(line) for pattern in keywords):
            continue
        if not any(pattern.match(stripped) for pattern in keywords):
            continue
        if seen[stripped]:
            seen[stripped] -= 1
        else:
            ignored.append(stripped)
    return ignored


def ignored_warning(line: str) -> str:
    return f"warning: indented line is plain text, not a todo or status line: {line}"


def split_todo_fields(text: str) -> tuple[str, str | None, str | None, str | None]:
    """Split due:, plan: and prio: tokens off the end of todo text.

    Only the trailing run of such tokens and #tags counts. Return (text, due, priority, plan)
    with the values unchecked; text without tokens is returned as is.
    """
    fields: dict[str, str] = {}
    spans: list[tuple[int, int]] = []
    words = list(re.finditer(r"\s*(\S+)", text))
    for word in reversed(words):
        field = FIELD_RE.fullmatch(word.group(1))
        if field:
            key = field.group("key").lower()
            key = "priority" if key == "prio" else key
            if key in fields:
                raise InputError(f"Todo has {key} twice: {text!r}")
            fields[key] = field.group("value")
            spans.append(word.span())
        elif not TAG_RE.fullmatch(word.group(1)):
            break
    if not spans:
        return text, None, None, None
    for start, end in spans:  # last first, so earlier offsets stay valid
        text = text[:start] + text[end:]
    return text.strip(), fields.get("due"), fields.get("priority"), fields.get("plan")


def annotate_body(
    text: str, assigned_ids: dict[int, str], texts: dict[int, str] | None = None
) -> str:
    """Embed generated IDs on TODO lines and replace the todo text of lines in texts."""
    texts = texts or {}
    lines = text.splitlines()
    for index in assigned_ids.keys() | texts.keys():
        if index >= len(lines):
            continue
        match = TODO_RE.match(lines[index])
        if not match:
            continue
        bullet = match.group("bullet") or ""
        line_text = texts.get(index, match.group("text"))
        if match.group("id") is not None:
            lines[index] = f"{bullet}{match.group('prefix')}{line_text}"
        elif index in assigned_ids:
            lines[index] = f"{bullet}TODO[{assigned_ids[index]}]: {line_text}"
    ending = "\n" if text.endswith("\n") else ""
    return "\n".join(lines) + ending
