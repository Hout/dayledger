"""What changed: a cheap "something changed" signal and the change log behind it."""

from __future__ import annotations

import sqlite3
from contextlib import suppress
from pathlib import Path
from types import TracebackType
from typing import NamedTuple, Self

from .db import CHANGE_LOG_KEEP as KEEP
from .db import connect
from .errors import DatabaseError

__all__ = ["KEEP", "Change", "Cursor", "Feed", "Poll", "current", "poll", "stamp"]


class Cursor(NamedTuple):
    """How far a consumer has read; only valid for the database with this epoch."""

    epoch: str
    seq: int


class Change(NamedTuple):
    seq: int
    kind: str
    entity_id: str
    op: str
    fields: tuple[str, ...]


class Poll(NamedTuple):
    cursor: Cursor
    # None: the cursor is of no use any more, so read everything again.
    changes: list[Change] | None


def current(conn: sqlite3.Connection) -> Cursor:
    """The cursor at the newest change."""
    row = conn.execute(
        "SELECT epoch, max(pruned_through, "
        "(SELECT coalesce(max(seq), 0) FROM change_log)) FROM change_meta"
    ).fetchone()
    return Cursor(row[0], row[1])


def poll(conn: sqlite3.Connection, cursor: Cursor) -> Poll:
    """The changes after cursor.

    Call inside a read transaction to read the changed rows from the same snapshot.
    """
    latest = current(conn)
    pruned = conn.execute("SELECT pruned_through FROM change_meta").fetchone()[0]
    if cursor.epoch != latest.epoch or not pruned <= cursor.seq <= latest.seq:
        return Poll(latest, None)
    rows = conn.execute(
        "SELECT seq, kind, entity_id, op, fields FROM change_log "
        "WHERE seq > ? AND seq <= ? ORDER BY seq",
        (cursor.seq, latest.seq),
    ).fetchall()
    changes = [Change(r[0], r[1], r[2], r[3], tuple(r[4].split(",")) if r[4] else ()) for r in rows]
    return Poll(latest, changes)


def stamp(conn: sqlite3.Connection) -> str:
    """Moves with every logged change and history event; compare for equality only.

    History is counted too, since a note-only todo edit changes no row.
    """
    row = conn.execute(
        "SELECT epoch, (SELECT coalesce(max(seq), 0) FROM change_log), "
        "(SELECT coalesce(max(id), 0) FROM todo_events) FROM change_meta"
    ).fetchone()
    return f"{row[0]}.{row[1]}.{row[2]}"


class Feed:
    """A long-running reader's own connection, reopened when the file is replaced.

    An open connection keeps reading a file that was renamed away, so its
    data_version alone would never show a restored database.
    """

    def __init__(self, path: Path) -> None:
        self.path = path
        self._file = self._identity()
        self.conn = connect(path)

    def _identity(self) -> tuple[int, int] | None:
        try:
            found = self.path.stat()
        except OSError:
            return None
        return found.st_dev, found.st_ino

    def version(self) -> tuple[tuple[int, int] | None, int]:
        """Differs from the previous value after another connection's commit.

        A hint only: it can also move when nothing changed.
        """
        found = self._identity()
        # While the file is missing, stay on the old one; connecting would create it.
        if found is not None and found != self._file:
            # Try again at the next call if the new file cannot be opened yet.
            with suppress(DatabaseError, sqlite3.Error):
                replacement = connect(self.path)
                self.conn.close()
                self.conn, self._file = replacement, found
        number = self.conn.execute("PRAGMA data_version").fetchone()[0]
        return self._file, number

    def close(self) -> None:
        self.conn.close()

    def __enter__(self) -> Self:
        return self

    def __exit__(
        self,
        kind: type[BaseException] | None,
        error: BaseException | None,
        trace: TracebackType | None,
    ) -> None:
        self.close()
