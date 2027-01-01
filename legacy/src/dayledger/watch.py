"""A full-screen list that redraws when the journal changes."""

from __future__ import annotations

import time
from collections.abc import Callable
from datetime import date
from typing import TextIO

# Alternate screen, no line wrap (the terminal clips long lines), cursor hidden.
ENTER = "\x1b[?1049h\x1b[?7l\x1b[?25l"
LEAVE = "\x1b[?25h\x1b[?7h\x1b[?1049l"
HOME = "\x1b[H"
CLEAR_LINE = "\x1b[K"
CLEAR_BELOW = "\x1b[J"

POLL_SECONDS = 1.0


def watch(
    version: Callable[[], object],
    *,
    today: Callable[[], date],
    size: Callable[[], tuple[int, int]],
    lines: Callable[[date, int, int], list[str]],
    out: TextIO,
    sleep: Callable[[float], None] | None = None,
) -> None:
    """Draw lines(today, width, height) now and whenever version(), the day or the size
    changes; return on Ctrl-C.

    The version is read before the query, so a commit in between draws once more
    instead of being missed. lines must return text that is safe to print.
    """
    nap = sleep or time.sleep
    out.write(ENTER)
    out.flush()
    try:
        last: tuple[object, date, tuple[int, int]] | None = None
        while True:
            state = (version(), today(), size())
            if state != last:
                last = state
                _draw(out, lines(state[1], *state[2]))
            nap(POLL_SECONDS)
    except KeyboardInterrupt:
        pass
    finally:
        out.write(LEAVE)
        out.flush()


def _draw(out: TextIO, lines: list[str]) -> None:
    out.write(HOME + (CLEAR_LINE + "\n").join(lines) + CLEAR_LINE + CLEAR_BELOW)
    out.flush()
