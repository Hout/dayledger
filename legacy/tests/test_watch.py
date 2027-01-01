"""dayledger todos --watch: the redraw loop, the screen text and the refused options."""

from __future__ import annotations

import io
import sqlite3
from collections.abc import Callable
from contextlib import closing
from datetime import date, datetime
from pathlib import Path

import pytest

from dayledger import watch as watch_module
from dayledger.changes import Feed
from dayledger.cli import _watch_lines
from dayledger.config import load_config
from dayledger.db import connect, list_todos
from tests.conftest import invoke

NOW = datetime(2026, 12, 30, 12)
TODAY = NOW.date()


@pytest.fixture(autouse=True)
def pinned_clock(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr("dayledger.cli.now_in", lambda tz: NOW.replace(tzinfo=tz))


def _add(journal: Path, text: str, at: str = "2026-12-21T09:00") -> None:
    code, _, err = invoke("add", "--at", at, "--text", text, journal=journal)
    assert code == 0, err


def _open(journal: Path) -> sqlite3.Connection:
    # invoke() creates the journal; the reader is a separate connection, like a real watcher.
    return connect(journal / "dayledger.db")


class Screen(io.StringIO):
    """Collects what was drawn; a draw is everything written after HOME."""

    @property
    def draws(self) -> list[str]:
        body = self.getvalue().removeprefix(watch_module.ENTER).removesuffix(watch_module.LEAVE)
        return [part for part in body.split(watch_module.HOME) if part]


def _run(
    version: Callable[[], object],
    steps: list[Callable[[], None]],
    *,
    today: Callable[[], date] = lambda: TODAY,
    size: Callable[[], tuple[int, int]] = lambda: (80, 24),
    lines: Callable[[date, int, int], list[str]] | None = None,
) -> Screen:
    """Run the loop; each sleep runs the next step, and the loop stops after the last."""
    out, pending = Screen(), iter(steps)
    count = 0

    def default_lines(day: date, width: int, height: int) -> list[str]:
        nonlocal count
        count += 1
        return [f"draw {count}"]

    def sleep(_seconds: float) -> None:
        step = next(pending, None)
        if step is None:
            raise KeyboardInterrupt
        step()

    watch_module.watch(
        version, today=today, size=size, lines=lines or default_lines, out=out, sleep=sleep
    )
    return out


def test_draws_once_when_nothing_changes(journal: Path) -> None:
    _add(journal, "TODO: a")
    with Feed(journal / "dayledger.db") as feed:
        out = _run(feed.version, [lambda: None, lambda: None])
    assert len(out.draws) == 1
    assert out.getvalue().startswith(watch_module.ENTER)
    assert out.getvalue().endswith(watch_module.LEAVE)


def test_redraws_after_a_commit_by_another_connection(journal: Path) -> None:
    _add(journal, "TODO: a")
    with Feed(journal / "dayledger.db") as feed:
        out = _run(feed.version, [lambda: _add(journal, "TODO: b"), lambda: None])
    assert len(out.draws) == 2


def test_redraws_when_the_day_changes(journal: Path) -> None:
    _add(journal, "note")
    days = [TODAY, TODAY, date(2026, 12, 31)]
    with Feed(journal / "dayledger.db") as feed:
        out = _run(feed.version, [lambda: None, lambda: None], today=lambda: days.pop(0))
    assert len(out.draws) == 2


def test_redraws_when_the_size_changes(journal: Path) -> None:
    _add(journal, "note")
    sizes = [(80, 24), (80, 24), (100, 10)]
    with Feed(journal / "dayledger.db") as feed:
        out = _run(feed.version, [lambda: None, lambda: None], size=lambda: sizes.pop(0))
    assert len(out.draws) == 2


def test_screen_is_restored_after_an_error(journal: Path) -> None:
    def boom(day: date, width: int, height: int) -> list[str]:
        raise RuntimeError("boom")

    _add(journal, "note")
    out = Screen()
    with Feed(journal / "dayledger.db") as feed, pytest.raises(RuntimeError):
        watch_module.watch(
            feed.version,
            today=lambda: TODAY,
            size=lambda: (80, 24),
            lines=boom,
            out=out,
            sleep=None,
        )
    assert out.getvalue().endswith(watch_module.LEAVE)


def _screen(journal: Path, height: int = 24, today: date = TODAY) -> list[str]:
    cfg = load_config(journal, None)
    with closing(_open(journal)) as conn:
        rows = list_todos(conn, status="open")
    return _watch_lines(rows, cfg, today, NOW, height)


def test_groups_list_each_todo_once(journal: Path) -> None:
    _add(
        journal,
        "TODO: late due:2026-12-23\nTODO: stuck due:2026-12-24\nTODO: wait plan:2026-12-29\n"
        "TODO: now plan:2026-12-30\nTODO: later plan:2027-01-04\nTODO: finished plan:2026-12-30",
    )
    _add(journal, "BLOCKED[261221-2]: ops\nBLOCKED[261221-3]: ops\nDONE[261221-6]")
    text = "\n".join(_screen(journal))
    assert "· 5 open · " in text.splitlines()[0]
    for word in ("late", "stuck", "wait", "now", "later"):
        assert text.count(word + "  due") + text.count(word + " ") >= 1
    assert text.count("stuck") == 1 and "finished" not in text
    order = [text.index(title) for title in ("overdue:", "blocked:", "today:", "later:")]
    assert order == sorted(order)
    # Overdue wins over blocked.
    assert text.index("stuck") < text.index("blocked:")


def test_header_names_the_journal(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    _add(journal, "note")
    assert _screen(journal)[0].endswith(str(journal))
    monkeypatch.setenv("HOME", str(journal.parent))
    assert _screen(journal)[0].endswith("· 0 open · ~/data")


def test_empty_journal_shows_only_the_header(journal: Path) -> None:
    _add(journal, "no todos here")
    assert _screen(journal) == [_screen(journal)[0]]
    assert "0 open" in _screen(journal)[0]


def test_the_list_is_cut_to_the_screen(journal: Path) -> None:
    _add(journal, "\n".join(f"TODO: item{n} due:2026-12-23" for n in range(1, 11)))
    shown = _screen(journal, height=6)
    assert len(shown) == 5
    assert shown[-1] == "… 9 more"
    assert len(_screen(journal, height=40)) == 13


def test_wrap_indents_to_the_text_after_the_id(journal: Path) -> None:
    _add(journal, "TODO: " + " ".join(f"word{n}" for n in range(30)) + " due:2026-12-23")
    cfg = load_config(journal, None)
    with closing(_open(journal)) as conn:
        rows = list_todos(conn, status="open")
    shown = _watch_lines(rows, cfg, TODAY, NOW, 40, width=40)[3:]
    assert len(shown) > 2 and all(len(line) <= 40 for line in shown)
    assert shown[0].startswith("  [261221-1] word0")
    assert all(line.startswith(" " * 13) and line[13] != " " for line in shown[1:])
    assert "word29" in "\n".join(shown)
    # Without a width the line stays whole.
    assert len(_watch_lines(rows, cfg, TODAY, NOW, 40)) == 4


def test_wrap_needs_watch(journal: Path) -> None:
    code, _, err = invoke("todos", "--wrap", journal=journal)
    assert code == 1 and "--wrap needs --watch" in err


def test_text_cannot_drive_the_terminal(journal: Path) -> None:
    _add(journal, "TODO: evil \x1b[2Jreset due:2026-12-23")
    text = "\n".join(_screen(journal))
    assert "\x1b" not in text and "\\x1b" in text


def test_rolling_over_midnight_moves_todos_up(journal: Path) -> None:
    _add(journal, "TODO: soon plan:2026-12-31")
    assert "later:" in "\n".join(_screen(journal))
    assert "today:" in "\n".join(_screen(journal, today=date(2026, 12, 31)))


@pytest.mark.parametrize(
    "args",
    [
        ("--json",),
        ("--oneline",),
        ("--completed",),
        ("--blocked",),
        ("--status", "done"),
        ("--status", "cancelled"),
    ],
)
def test_refused_combinations(
    journal: Path, monkeypatch: pytest.MonkeyPatch, args: tuple[str, ...]
) -> None:
    monkeypatch.setattr("dayledger.cli._stdout_is_tty", lambda: True)
    code, _, err = invoke("todos", "--watch", *args, journal=journal)
    assert code == 1 and "--watch" in err and "Traceback" not in err


def test_needs_a_terminal(journal: Path) -> None:
    code, _, err = invoke("todos", "--watch", journal=journal)
    assert code == 1 and "needs a terminal" in err


def test_bad_date_fails_before_the_screen_changes(
    journal: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setattr("dayledger.cli._stdout_is_tty", lambda: True)
    code, out, err = invoke("todos", "--watch", "--due-before", "nonsense", journal=journal)
    assert code == 1 and "Invalid date" in err and watch_module.ENTER not in out


def test_watch_command_draws_filtered_todos_until_interrupted(
    journal: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    _add(journal, "TODO: wash #car due:2026-12-23\nTODO: mail #work due:2026-12-23")
    monkeypatch.setattr("dayledger.cli._stdout_is_tty", lambda: True)

    def interrupt(_seconds: float) -> None:
        raise KeyboardInterrupt

    monkeypatch.setattr("dayledger.watch.time.sleep", interrupt)
    code, out, err = invoke("todos", "--watch", "--tag", "car", journal=journal)
    assert code == 0, err
    assert out.startswith(watch_module.ENTER) and out.endswith(watch_module.LEAVE)
    assert "wash" in out and "mail" not in out and "1 open" in out
