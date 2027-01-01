"""Editing a day's text: saving it, and keeping a live file in step with the database."""

from __future__ import annotations

import difflib
import json
import os
import re
import sqlite3
import subprocess
import tempfile
import time
from collections.abc import Callable
from dataclasses import dataclass, field
from datetime import date, datetime, tzinfo
from pathlib import Path

from .changes import Feed
from .config import Config
from .day import Conflict, day_conflicts, latest_day, merge_day, parse_day, render_day
from .db import Dated, DayResult, adopt_ids, day_text, save_day
from .errors import ConflictError, DeletionsNeeded, InputError, JournalError
from .parse import ignored_lines, ignored_warning

POLL_SECONDS = 0.2
# A file is read once it stays the same this long, so half-written saves are skipped.
SETTLE_SECONDS = 0.1
# How many earlier versions of a day file a stale save can still start from.
KEEP_VERSIONS = 50
# The first line of a live file names the version an editor's text was loaded from.
_MARKER_RE = re.compile(r"^<!-- journal rev (\d{1,9})\b.*-->[ \t]*$", re.MULTILINE)


def now_in(tz: tzinfo) -> datetime:
    return datetime.now(tz)


@dataclass
class DayEditor:
    conn: sqlite3.Connection
    cfg: Config
    day: date
    # Show what a save did.
    report: Callable[[DayResult], None]
    say: Callable[[str], None]
    # Ask a yes/no question; False when nobody can answer.
    confirm: Callable[[str], bool]
    # Entries added from this editor; a save from before a reload lacks their #ID.
    added: set[int] = field(default_factory=set)
    # When each TODO line was first saved; see save_day.
    dated: Dated = field(default_factory=dict)
    # A later day the text reaches, taken from a leftover file.
    until: date | None = None
    # Opened on today: the text follows into the days that pass while it is open.
    follows: bool = field(init=False)

    def __post_init__(self) -> None:
        self.follows = self.day == now_in(self.cfg.tz).date()

    def last_day(self, now: datetime) -> date:
        days = [self.day, self.until or self.day]
        if self.follows:
            days.append(now.date())
        return max(days)

    def reach(self, texts: list[str]) -> None:
        """Hold the later days named in a leftover file, up to today."""
        today = now_in(self.cfg.tz).date()
        named = [day for text in texts if (day := latest_day(text)) and day <= today]
        self.until = max(named, default=None)

    def text(self) -> str:
        last = self.last_day(now_in(self.cfg.tz))
        return day_text(self.conn, self.cfg, self.day, last)

    def apply(self, text: str, base: str) -> str:
        """Save text edited from base; return the day text as now stored."""
        delete: frozenset[int] = frozenset()
        typed = ignored_lines(text, base)
        while True:
            now = now_in(self.cfg.tz)
            try:
                result = save_day(
                    self.conn,
                    self.cfg,
                    self.day,
                    text,
                    base=base,
                    now=now,
                    delete=delete,
                    adoptable=frozenset(self.added),
                    last=self.last_day(now),
                    dated=self.dated,
                )
                break
            except DeletionsNeeded as exc:
                if not self.confirm(f"{exc}. Delete?"):
                    raise InputError(f"{exc}; deleting was not confirmed") from exc
                delete = frozenset(exc.entry_ids)
            except ConflictError:
                current = self.text()
                if current == base:
                    raise
                text, base = self._merge(base, text, current), current
        self.added.update(result.added)
        self.report(result)
        for line in typed:
            self.say(ignored_warning(line))
        for note in result.notes:
            self.say(f"warning: {note}")
        return self.text()

    def _merge(self, base: str, mine: str, current: str) -> str:
        try:
            return merge_day(base, mine, current, self.day)
        except ConflictError as exc:
            for conflict in day_conflicts(base, mine, current, self.day):
                self.say(_diff(conflict))
            if not self.confirm(f"{exc}. Replace it with your text?"):
                raise
            return merge_day(base, mine, current, self.day, prefer_mine=True)


def _diff(conflict: Conflict) -> str:
    lines = difflib.unified_diff(
        conflict.theirs.splitlines(),
        conflict.mine.splitlines(),
        "stored now",
        "your text",
        lineterm="",
    )
    return "\n".join(lines)


def _read(path: Path) -> str | None:
    try:
        text = path.read_text(encoding="utf-8")
    except FileNotFoundError:
        return None
    except (OSError, UnicodeDecodeError) as exc:
        raise InputError(f"Cannot read {path}: {exc}") from exc
    if "\0" in text:
        raise InputError(f"{path} contains a NUL character")
    return text


def _write(path: Path, text: str) -> None:
    """Replace path with a private file holding text."""
    try:
        with tempfile.NamedTemporaryFile(
            mode="w", encoding="utf-8", dir=path.parent, prefix=".day-", delete=False
        ) as handle:
            handle.write(text)
        os.replace(handle.name, path)
    except OSError as exc:
        raise InputError(f"Cannot write {path}: {exc}") from exc


def _marked(rev: int, text: str) -> str:
    return f"<!-- journal rev {rev}: keep this line -->\n{text}"


def _unmark(content: str) -> tuple[int | None, str, str]:
    """The version a file names, its text without that line, and with the line blanked.

    The blanked text keeps the line numbers of the file for messages.
    """
    found = _MARKER_RE.search(content)
    if found is None:
        return None, content, content
    before, after = content[: found.start()], content[found.end() :]
    return int(found.group(1)), before + after.removeprefix("\n"), before + after


def _load_versions(raw: str | None) -> tuple[dict[int, str], int]:
    """The versions in a .base file and the newest; earlier releases stored one plain text."""
    if raw is None:
        return {}, 0
    if not raw.startswith("{"):
        return {1: raw}, 1
    try:
        data = json.loads(raw)
        versions = {int(rev): str(text) for rev, text in data["versions"].items()}
        return versions, int(data["rev"])
    except ValueError, KeyError, TypeError, AttributeError:
        return {}, 0


class LiveFile:
    """The day's file while an editor has it open: every save is applied.

    Outside changes are written to the file too. An editor with unsaved typing does
    not reload, so each written version is kept and a save is merged from the one
    its first line names.
    """

    def __init__(self, editor: DayEditor) -> None:
        self.editor = editor
        self.path = editor.cfg.data_dir / "days" / f"{editor.day.isoformat()}.md"
        # The stored texts the file was brought in step with, by version; also kept on
        # disk, so that a leftover file can be merged with what changed since.
        self.versions: dict[int, str] = {}
        self.rev = 0
        self.base_path = self.path.with_name(f".{editor.day.isoformat()}.base")
        # The file content last handled, and the last one known to hold nothing unsaved.
        self.seen: str | None = None
        self.stored: str | None = None
        self.feed: Feed | None = None
        self.checked: object = None

    def _keep(self) -> None:
        for rev in sorted(self.versions)[:-KEEP_VERSIONS]:
            del self.versions[rev]
        _write(self.base_path, json.dumps({"rev": self.rev, "versions": self.versions}))

    def _show(self) -> None:
        """Write the newest version to the file."""
        content = _marked(self.rev, self.versions[self.rev])
        _write(self.path, content)
        self.seen = self.stored = content

    def open(self) -> None:
        """Create the file from the database, or take up a leftover one."""
        self.path.parent.mkdir(mode=0o700, exist_ok=True)
        database = self.editor.conn.execute("PRAGMA database_list").fetchone()["file"]
        self.feed = Feed(Path(database))
        self.editor.conn = self.feed.conn
        try:
            self._open()
        except BaseException:
            self.feed.close()
            raise

    def _open(self) -> None:
        self._mention_others()
        left = _read(self.path)
        versions, newest = _load_versions(_read(self.base_path))
        named, body, _ = _unmark(left or "")
        edited_from = versions.get(newest if named is None else named)
        if left is not None and body != edited_from:
            self.editor.reach([body, edited_from or ""])
        current = self.editor.text()
        # A file still equal to its base has nothing of its own, however old it is.
        if left is not None and body not in (current, edited_from):
            if edited_from is None:
                self.editor.say(
                    f"{self.path}: unknown what it was edited from; "
                    "saving it overwrites changes made since"
                )
            if self.editor.confirm(f"{self.path} has unsaved text. Save it?"):
                if edited_from is None:
                    self.rev = named or 1
                    self.versions = {self.rev: current}
                else:
                    self.rev, self.versions = newest, versions
                self._keep()
                self.sync()
                return
            if not self.editor.confirm("Discard it?"):
                raise InputError(f"{self.path} has unsaved text; move it away or answer above")
            self.editor.until = None
            current = self.editor.text()
        # Numbering goes on, so a tab still showing the discarded file is not taken for new.
        self.rev = newest + 1
        self.versions = {self.rev: current}
        self._keep()
        self._show()

    def _mention_others(self) -> None:
        """Point out files of other days; they may hold text for a later day."""
        for path in sorted(self.path.parent.glob("*.md")):
            if path == self.path:
                continue
            try:
                day = date.fromisoformat(path.stem)
            except ValueError:
                continue
            try:
                versions, newest = _load_versions(_read(path.with_name(f".{path.stem}.base")))
                named, body, _ = _unmark(_read(path) or "")
                if body == versions.get(newest if named is None else named):
                    continue
            except JournalError:
                pass
            self.editor.say(
                f"{path} has text that may be unsaved; "
                f"see 'dayledger day {self.editor.cfg.fmt_date(day)} --live'"
            )

    def _settled(self) -> str | None:
        first = _read(self.path)
        time.sleep(SETTLE_SECONDS)
        return first if _read(self.path) == first else None

    def sync(self) -> None:
        """Apply a new save, or show what changed elsewhere."""
        try:
            assert self.feed is not None
            version = self.feed.version()
            self.editor.conn = self.feed.conn
            content = self._settled()
            if content is None:
                return
            if content != self.seen:
                self.seen = content
                self._save(content)
            elif content == self.stored and version != self.checked:
                # Set first, so a failure is reported once per change.
                self.checked = version
                try:
                    self._refresh()
                except (JournalError, sqlite3.Error) as exc:
                    self.editor.say(f"cannot show outside changes: {exc}")
        except (JournalError, sqlite3.Error) as exc:
            self.editor.say(f"not saved: {exc}")

    def _refresh(self) -> None:
        current = self.editor.text()
        if current == self.versions[self.rev]:
            return
        self.rev += 1
        self.versions[self.rev] = current
        self._keep()
        self._show()
        self.editor.say("changed elsewhere; the day file is updated")

    def _adopted(self, text: str, stored: str) -> str:
        """text with the IDs that stored has for entries this session added."""
        day = self.editor.day
        named = {s.entry_id: s for s in parse_day(stored, day) if s.entry_id is not None}
        sections = parse_day(text, day)
        adopted = adopt_ids(sections, named, frozenset(self.editor.added))
        return text if adopted == sections else render_day(adopted, day)

    def _save(self, content: str) -> None:
        named, body, blanked = _unmark(content)
        # With one version there is nothing to mistake it for.
        if named is None and len(self.versions) == 1:
            named = self.rev
        if named is None or named not in self.versions:
            line = _marked(self.rev, "").strip()
            raise InputError(
                "the line at the top of the file is gone or changed, so journal cannot tell "
                "which changes your tab has seen.\n"
                "Press undo in the editor until the line is back, then save.\n"
                f"If your tab already shows every change, type this as the first line: {line}"
            )
        base = self.versions[named]
        if named != self.rev:
            blanked = self._adopted(blanked, base)
        newest = self.versions[self.rev]
        outside = named != self.rev or self.editor.text() != newest
        result = self.editor.apply(blanked, base)
        if not outside:
            self.versions[self.rev] = result
        elif result != newest or named == self.rev:
            # A tab that does not reload goes on from the text it just saved.
            self.versions[named] = self._adopted(body, result)
            self.rev += 1
            self.versions[self.rev] = result
        self._keep()
        # A newer save is applied next; rewriting now would lose it.
        if _read(self.path) != content:
            return
        if body == result and named == self.rev:
            self.stored = content
        else:
            self._show()

    def run(self, cmd: list[str]) -> None:
        try:
            process = subprocess.Popen([*cmd, str(self.path)])  # noqa: S603
        except OSError as exc:
            raise InputError(f"Cannot run editor {cmd[0]}: {exc}") from exc
        while process.poll() is None:
            time.sleep(POLL_SECONDS)
            self.sync()
        self.sync()

    def close(self) -> bool:
        """Remove the file if everything in it is stored; else keep it and say where."""
        assert self.feed is not None
        with self.feed:
            try:
                content = _read(self.path)
                if content is None:
                    self.base_path.unlink(missing_ok=True)
                    return True
                named, body, _ = _unmark(content)
                if body in (
                    self.versions.get(self.rev if named is None else named),
                    self.editor.text(),
                ):
                    self.path.unlink()
                    self.base_path.unlink(missing_ok=True)
                    return True
            except (JournalError, sqlite3.Error, OSError) as exc:
                self.editor.say(f"cannot check the day file: {exc}")
        self.editor.say(f"unsaved text kept in {self.path}")
        return False
