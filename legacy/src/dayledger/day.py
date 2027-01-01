"""The text of a day file: '## HH:MM #ID' sections, each one an entry, under '# date'.

A file holds one day, or more when it stayed open past midnight.
"""

from __future__ import annotations

import difflib
import re
from dataclasses import dataclass, replace
from datetime import date

from .errors import ConflictError, InputError
from .parse import TODO_RE, split_todo_fields

HEADER_RE = re.compile(r"## (?P<time>\d{1,2}:\d{2})(?: #(?P<id>\d{1,18}))?[ \t]*")
# Lines that look like a header, damaged ones included.
_HEADER_LIKE_RE = re.compile(r"## (?:\d{1,2}:\d{2}|#\d+[ \t]*$)")
_DATE = r"# (?P<date>\d{4}-\d{2}-\d{2})[ \t]*"
DATE_RE = re.compile(_DATE)
# Body lines that look like a heading carry one extra backslash in the day text.
_ESCAPABLE_RE = re.compile(rf"\\*(?:{_HEADER_LIKE_RE.pattern}|{_DATE.replace('?P<date>', '?:')}$)")


@dataclass(frozen=True)
class Section:
    """One entry in the day text; text above a day's first header has no time or ID."""

    time: str | None
    entry_id: int | None
    body: str
    # Line number of the header, or where the text above it starts.
    line: int
    day: date


def trim_blank_lines(text: str) -> str:
    lines = text.splitlines()
    while lines and not lines[0].strip():
        del lines[0]
    while lines and not lines[-1].strip():
        del lines[-1]
    return "\n".join(lines)


def _heading_date(line: str) -> date | None:
    """The date of a date heading; None for other lines."""
    heading = DATE_RE.fullmatch(line)
    return date.fromisoformat(heading.group("date")) if heading else None


def latest_day(text: str) -> date | None:
    """The last day a date heading names; impossible dates are ignored."""
    days = []
    for line in text.splitlines():
        try:
            day = _heading_date(line)
        except ValueError:
            continue
        if day is not None:
            days.append(day)
    return max(days, default=None)


def _body_line(number: int, line: str) -> str:
    """A line that is not a heading, as it goes into an entry body."""
    if _HEADER_LIKE_RE.match(line):
        raise InputError(
            f"Line {number}: damaged header {line!r}; use '## HH:MM #ID', "
            "or start the line with '\\' to keep it as text"
        )
    return line[1:] if line.startswith("\\") and _ESCAPABLE_RE.match(line) else line


def parse_day(text: str, day: date) -> list[Section]:
    """The sections of a day file; text above the first date heading belongs to day."""
    sections: list[Section] = []
    seen: set[int] = set()
    time, entry_id, start = None, None, 1
    body: list[str] = []

    def finish() -> None:
        content = trim_blank_lines("\n".join(body))
        if time is not None or content:
            sections.append(Section(time, entry_id, content, start, day))

    for number, line in enumerate(text.splitlines(), start=1):
        try:
            heading = _heading_date(line)
        except ValueError as exc:
            raise InputError(f"Line {number}: no such date: {line!r}") from exc
        if heading:
            finish()
            day, time, entry_id, start, body = heading, None, None, number + 1, []
            continue
        header = HEADER_RE.fullmatch(line)
        if header is None:
            # Text starts after the blank lines below a date heading.
            if time is None and not any(item.strip() for item in body):
                start = number
            body.append(_body_line(number, line))
            continue
        finish()
        time, start, body = header.group("time"), number, []
        entry_id = int(header.group("id")) if header.group("id") else None
        if entry_id is not None:
            if entry_id in seen:
                raise InputError(f"Line {number}: entry #{entry_id} appears twice")
            seen.add(entry_id)
    finish()
    return sections


def _render_section(section: Section) -> str:
    lines = [
        "\\" + line if _ESCAPABLE_RE.match(line) else line for line in section.body.splitlines()
    ]
    if section.time is not None:
        suffix = "" if section.entry_id is None else f" #{section.entry_id}"
        lines.insert(0, f"## {section.time}{suffix}")
    return "".join(f"{line}\n" for line in lines)


def render_day(sections: list[Section], day: date) -> str:
    """Sections under a heading per date; day has one even when it has no sections."""
    blocks = []
    for current in sorted({day, *(section.day for section in sections)}):
        parts = [f"# {current.isoformat()}\n"]
        parts += [_render_section(section) for section in sections if section.day == current]
        blocks.append("\n".join(parts))
    return "\n".join(blocks)


_Content = tuple[date, str | None, str]


def _by_id(sections: list[Section]) -> dict[int, _Content]:
    return {s.entry_id: (s.day, s.time, s.body) for s in sections if s.entry_id is not None}


@dataclass(frozen=True)
class Conflict:
    """A section changed both in the edited text and elsewhere; empty where removed."""

    entry_id: int
    theirs: str
    mine: str


def _key(line: str) -> tuple[str, str]:
    """What a line is aligned by: a stored todo by its ID, anything else by its text."""
    match = TODO_RE.match(line)
    if match and match.group("id"):
        return "todo", match.group("id")
    return "line", line


def _pick[T](base: T, mine: T, theirs: T) -> tuple[T] | None:
    """The side that differs from base, boxed; None if both differ from it and each other."""
    if mine == base:
        return (theirs,)
    return (mine,) if theirs in (base, mine) else None


def _merge_todo(base: str, mine: str, theirs: str) -> str | None:
    """Merge one TODO[id] line by its fields: text, due, priority and plan."""
    if picked := _pick(base, mine, theirs):
        return picked[0]
    heads, fields = [], []
    for line in (base, mine, theirs):
        match = TODO_RE.match(line)
        assert match is not None
        heads.append(line[: match.start("text")])
        try:
            fields.append(split_todo_fields(match.group("text").strip()))
        except InputError:
            return None
    head = _pick(*heads)
    values = [_pick(*column) for column in zip(*fields, strict=True)]
    if head is None or any(value is None for value in values):
        return None
    text, due, priority, plan = (value[0] for value in values if value is not None)
    tokens = (("due", due), ("plan", plan), ("prio", priority))
    words = [text or "", *(f"{name}:{value}" for name, value in tokens if value is not None)]
    return head[0] + " ".join(words)


_Hunk = tuple[int, int, list[str]]


def _changes(base: list[str], other: list[str]) -> tuple[list[_Hunk], dict[int, str]]:
    """The lines of base that other replaces, and the line it has for each one it keeps."""
    matcher = difflib.SequenceMatcher(
        None, [_key(line) for line in base], [_key(line) for line in other], autojunk=False
    )
    hunks: list[_Hunk] = []
    kept: dict[int, str] = {}
    for tag, i1, i2, j1, j2 in matcher.get_opcodes():
        if tag == "equal":
            kept.update(zip(range(i1, i2), other[j1:j2], strict=True))
        else:
            hunks.append((i1, i2, other[j1:j2]))
    return hunks, kept


def _overlap(one: _Hunk, two: _Hunk) -> bool:
    return one[0] == two[0] or (one[0] < two[1] and two[0] < one[1])


def _merge_body(base: str, mine: str, theirs: str) -> str | None:
    """Merge two edits of an entry's text line by line; None where they clash."""
    old = base.splitlines()
    ours, our_lines = _changes(old, mine.splitlines())
    others, their_lines = _changes(old, theirs.splitlines())
    if any(_overlap(a, b) and a != b for a in ours for b in others):
        return None
    hunks = sorted(ours + [b for b in others if b not in ours], key=lambda h: (h[0], h[1]))
    merged: list[str] = []
    at = 0
    for start, end, lines in [*hunks, (len(old), len(old), [])]:
        for i in range(at, start):
            line = _merge_todo(old[i], our_lines[i], their_lines[i])
            if line is None:
                return None
            merged.append(line)
        # A replaced line must not have been changed on the other side.
        if any(
            side.get(i, old[i]) != old[i]
            for i in range(start, end)
            for side in (our_lines, their_lines)
        ):
            return None
        merged += lines
        at = end
    return "\n".join(merged)


def _merge_content(base: _Content, mine: _Content, theirs: _Content) -> _Content | None:
    """Merge a section changed on both sides; an entry cannot move to another date."""
    time = _pick(base[1], mine[1], theirs[1])
    body = _merge_body(base[2], mine[2], theirs[2])
    if mine[0] != theirs[0] or time is None or body is None:
        return None
    return mine[0], time[0], body


def day_conflicts(base: str, mine: str, current: str, day: date) -> list[Conflict]:
    """The sections that edits to base and to current changed differently."""
    old, ours, theirs = (_by_id(parse_day(text, day)) for text in (base, mine, current))

    def text(key: int, sections: dict[int, _Content]) -> str:
        if key not in sections:
            return ""
        on, time, body = sections[key]
        return _render_section(Section(time, key, body, 0, on))

    def clashes(key: int, value: _Content) -> bool:
        # A section removed here only clashes if it still exists with other content.
        if ours.get(key) == value:
            return False
        if theirs.get(key, None if key in ours else value) in (value, ours.get(key)):
            return False
        both = key in ours and key in theirs
        return not both or _merge_content(value, ours[key], theirs[key]) is None

    return [
        Conflict(key, text(key, theirs), text(key, ours))
        for key, value in old.items()
        if clashes(key, value)
    ]


def merge_day(base: str, mine: str, current: str, day: date, *, prefer_mine: bool = False) -> str:
    """Combine edits to the day text made since base, per section.

    A section changed on both sides is merged by line, and TODO[id] lines by field.
    Where that clashes, raise ConflictError, or with prefer_mine keep mine.
    """
    conflicts = day_conflicts(base, mine, current, day)
    if conflicts and not prefer_mine:
        first = conflicts[0]
        how = "changed here and" if first.mine else "removed here but changed"
        raise ConflictError(f"Entry #{first.entry_id} was {how} elsewhere")
    old = _by_id(parse_day(base, day))
    theirs_sections = parse_day(current, day)
    theirs = _by_id(theirs_sections)
    ours = parse_day(mine, day)
    merged: list[Section] = []
    for section in ours:
        key = section.entry_id
        content = (section.day, section.time, section.body)
        if key is not None and content == old.get(key):
            merged += [s for s in theirs_sections if s.entry_id == key]
            continue
        if key is not None and key in old and key in theirs and theirs[key] != old[key]:
            if both := _merge_content(old[key], content, theirs[key]):
                section = replace(section, time=both[1], body=both[2])
        merged.append(section)
    kept = _by_id(ours)
    merged += [s for s in theirs_sections if s.entry_id not in old and s.entry_id not in kept]
    return render_day(merged, day)
