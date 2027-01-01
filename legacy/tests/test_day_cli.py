from __future__ import annotations

import json
import shlex
import sys
import tempfile
from collections.abc import Callable
from datetime import date, datetime
from pathlib import Path

import pytest

from dayledger.cli import resolve_editor
from dayledger.config import load_config
from dayledger.dayedit import DayEditor, LiveFile
from dayledger.db import connect, init_db
from tests.conftest import invoke

DATE = "2026-12-28"
MARKER = "<!-- journal rev 1: keep this line -->\n"
ADDED = "# 2026-12-28\n\n## 10:00 #1\nTODO[261228-1]: Book MOT plan:2026-12-31\n"


@pytest.fixture(autouse=True)
def no_editor_env(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    for name in ("DAYLEDGER_EDITOR", "VISUAL", "EDITOR"):
        monkeypatch.delenv(name, raising=False)
    monkeypatch.setattr(tempfile, "tempdir", str(tmp_path))


@pytest.fixture(autouse=True)
def pinned_clock(monkeypatch: pytest.MonkeyPatch) -> None:
    """Default plan days count from today when it is later than the entry date."""
    monkeypatch.setattr(
        "dayledger.dayedit.now_in", lambda tz: datetime(2026, 12, 29, 12, tzinfo=tz)
    )


def _rows(journal: Path, query: str) -> list[tuple[object, ...]]:
    conn = connect(journal / "dayledger.db")
    try:
        return [tuple(row) for row in conn.execute(query)]
    finally:
        conn.close()


def _run(journal: Path, monkeypatch: pytest.MonkeyPatch, *args: str) -> tuple[int, str, str]:
    return invoke("day", DATE, *args, journal=journal, monkeypatch=monkeypatch)


def _editor(monkeypatch: pytest.MonkeyPatch, change: Callable[[str], str]) -> None:
    monkeypatch.setattr("dayledger.cli.edit_text_in_editor", lambda initial, cmd: change(initial))


def test_day_applies_on_close(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    _editor(monkeypatch, lambda text: text + "## 10:00\nTODO: Book MOT\n")
    code, out, err = _run(journal, monkeypatch)
    assert code == 0, err
    assert "added #1" in out and "[261228-1] Book MOT" in out
    _editor(monkeypatch, lambda text: text)
    code, out, _ = _run(journal, monkeypatch)
    assert code == 0 and "no changes" in out


def test_day_keeps_rejected_text(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    _editor(monkeypatch, lambda text: "## 10:00 #7\nx\n")
    code, _, err = _run(journal, monkeypatch)
    assert code == 1 and "no entry #7" in err
    saved = Path(err.strip().split("your text was saved to ")[1])
    assert saved.read_text(encoding="utf-8") == "## 10:00 #7\nx\n"


@pytest.mark.parametrize("answer", [True, False])
def test_day_asks_before_deleting(
    journal: Path, monkeypatch: pytest.MonkeyPatch, answer: bool
) -> None:
    assert invoke("add", "--at", f"{DATE}T09:00", "x", journal=journal)[0] == 0
    _editor(monkeypatch, lambda text: "")
    monkeypatch.setattr("dayledger.cli._confirm", lambda question: answer)
    code, out, err = _run(journal, monkeypatch)
    assert code == (0 if answer else 1), err
    assert _rows(journal, "SELECT deleted_at IS NOT NULL FROM entries") == [(int(answer),)]
    assert ("deleted #1" in out) == answer


def test_day_merges_entries_added_meanwhile(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    def change(text: str) -> str:
        assert invoke("add", "--at", f"{DATE}T09:00", "cli", journal=journal)[0] == 0
        return text + "## 10:00\nmine\n"

    _editor(monkeypatch, change)
    code, _, err = _run(journal, monkeypatch)
    assert code == 0, err
    assert _rows(journal, "SELECT body FROM entries ORDER BY id") == [("cli",), ("mine",)]


@pytest.mark.parametrize("answer", [True, False])
def test_day_asks_on_conflict(journal: Path, monkeypatch: pytest.MonkeyPatch, answer: bool) -> None:
    assert invoke("add", "--at", f"{DATE}T09:00", "x", journal=journal)[0] == 0

    def change(text: str) -> str:
        assert invoke("entry", "edit", "1", "--text", "theirs", journal=journal)[0] == 0
        return text.replace("\nx\n", "\nmine\n")

    _editor(monkeypatch, change)
    monkeypatch.setattr("dayledger.cli._confirm", lambda question: answer)
    code, _, err = _run(journal, monkeypatch)
    assert code == (0 if answer else 1), err
    assert _rows(journal, "SELECT body FROM entries") == [("mine" if answer else "theirs",)]
    assert "--- stored now" in err and "-theirs" in err and "+mine" in err


def _script(tmp_path: Path, code: str) -> str:
    """An editor command running Python code with `path` set to the edited file."""
    script = tmp_path / "editor.py"
    script.write_text(
        "import pathlib, sys, time\npath = pathlib.Path(sys.argv[-1])\n" + code, encoding="utf-8"
    )
    return shlex.join([sys.executable, str(script)])


def test_live_saves_and_refreshes(
    journal: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    seen = tmp_path / "seen"
    editor = _script(
        tmp_path,
        f"""
modes = (path.stat().st_mode & 0o777, path.parent.stat().st_mode & 0o777)
path.write_text("## 10:00\\nTODO: Book MOT\\n")
for _ in range(200):
    if "TODO[" in path.read_text():
        break
    time.sleep(0.05)
pathlib.Path({str(seen)!r}).write_text(f"{{modes}}\\n{{path.read_text()}}")
""",
    )
    code, out, err = _run(journal, monkeypatch, "--live", "--editor-cmd", editor)
    assert code == 0, err
    assert "added #1" in out
    assert seen.read_text() == f"(384, 448)\n{MARKER}{ADDED}"
    assert list((journal / "days").iterdir()) == []


def test_live_keeps_unsaved_file(
    journal: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    editor = _script(tmp_path, 'path.write_text("## 10:00 #7\\nx\\n")\n')
    code, _, err = _run(journal, monkeypatch, "--live", "--editor-cmd", editor)
    kept = journal / "days" / f"{DATE}.md"
    assert code == 1 and "not saved" in err and str(kept) in err
    assert kept.read_text() == "## 10:00 #7\nx\n"
    # Without a terminal to answer on, a leftover file is left alone.
    code, _, err = _run(journal, monkeypatch, "--live", "--editor-cmd", editor)
    assert code == 1 and "unsaved text" in err
    assert kept.read_text() == "## 10:00 #7\nx\n"


@pytest.mark.parametrize(("use", "bodies"), [(True, [("left",)]), (False, [])])
def test_live_leftover_file(
    journal: Path,
    tmp_path: Path,
    monkeypatch: pytest.MonkeyPatch,
    use: bool,
    bodies: list[tuple[str]],
) -> None:
    (journal / "days").mkdir(mode=0o700, parents=True)
    (journal / "days" / f"{DATE}.md").write_text("## 10:00\nleft\n")
    answers = iter([use, True])
    monkeypatch.setattr("dayledger.cli._confirm", lambda question: next(answers))
    editor = _script(tmp_path, "")
    code, _, err = invoke("--dir", str(journal), "trust", journal=journal, monkeypatch=monkeypatch)
    code, _, err = _run(journal, monkeypatch, "--live", "--editor-cmd", editor)
    assert code == 0, err
    assert _rows(journal, "SELECT body FROM entries") == bodies
    assert list((journal / "days").iterdir()) == []


def test_live_reports_missing_editor(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    code, _, err = _run(journal, monkeypatch, "--live", "--editor-cmd", "no-such-editor")
    assert code == 1 and "no-such-editor" in err
    assert list((journal / "days").iterdir()) == []


@pytest.mark.parametrize("editor", ["vi", "nano", "/usr/bin/vim -f"])
def test_live_refuses_terminal_editors(
    journal: Path, monkeypatch: pytest.MonkeyPatch, editor: str
) -> None:
    code, _, err = _run(journal, monkeypatch, "--live", "--editor-cmd", editor)
    assert code == 1 and "without --live" in err


def test_editor_choice(monkeypatch: pytest.MonkeyPatch) -> None:
    assert resolve_editor() == ["vi"]
    monkeypatch.setenv("EDITOR", "one")
    assert resolve_editor() == ["one"]
    monkeypatch.setenv("VISUAL", "two")
    assert resolve_editor() == ["two"]
    monkeypatch.setenv("DAYLEDGER_EDITOR", "codium")
    assert resolve_editor() == ["codium", "--wait"]
    assert resolve_editor("/opt/bin/code -w") == ["/opt/bin/code", "-w"]


def _leftover(journal: Path, text: str, base: str) -> None:
    (journal / "days").mkdir(mode=0o700, parents=True, exist_ok=True)
    (journal / "days" / f"{DATE}.md").write_text(text)
    (journal / "days" / f".{DATE}.base").write_text(base)


def _two_entries(journal: Path) -> str:
    """Two stored entries; return the day text before the second one changed elsewhere."""
    for time, body in (("09:00", "one"), ("10:00", "two")):
        assert invoke("add", "--at", f"{DATE}T{time}", body, journal=journal)[0] == 0
    before = "## 09:00 #1\none\n\n## 10:00 #2\ntwo\n"
    assert invoke("entry", "edit", "2", "--text", "theirs", journal=journal)[0] == 0
    assert invoke("add", "--at", f"{DATE}T11:00", "new", journal=journal)[0] == 0
    return before


def test_live_leftover_keeps_changes_made_elsewhere(
    journal: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    before = _two_entries(journal)
    _leftover(journal, before.replace("one", "mine"), before)
    monkeypatch.setattr("dayledger.cli._confirm", lambda question: True)
    code, _, err = _run(journal, monkeypatch, "--live", "--editor-cmd", _script(tmp_path, ""))
    assert code == 0, err
    assert _rows(journal, "SELECT body FROM entries ORDER BY id") == [
        ("mine",),
        ("theirs",),
        ("new",),
    ]
    assert list((journal / "days").iterdir()) == []


def test_live_leftover_that_is_only_old_is_replaced(
    journal: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    before = _two_entries(journal)
    _leftover(journal, before, before)
    monkeypatch.setattr("dayledger.cli._confirm", pytest.fail)
    code, _, err = _run(journal, monkeypatch, "--live", "--editor-cmd", _script(tmp_path, ""))
    assert code == 0, err
    assert _rows(journal, "SELECT body FROM entries ORDER BY id")[1] == ("theirs",)
    assert list((journal / "days").iterdir()) == []


def test_live_keeps_the_base_with_unsaved_text(
    journal: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    assert invoke("add", "--at", f"{DATE}T09:00", "x", journal=journal)[0] == 0
    editor = _script(tmp_path, 'path.write_text("## 10:00 #7\\nx\\n")\n')
    assert _run(journal, monkeypatch, "--live", "--editor-cmd", editor)[0] == 1
    base = journal / "days" / f".{DATE}.base"
    stored = f"# {DATE}\n\n## 09:00 #1\nx\n"
    assert json.loads(base.read_text()) == {"rev": 1, "versions": {"1": stored}}
    assert base.stat().st_mode & 0o777 == 0o600


class _Clock:
    """A settable clock for the day editor."""

    def __init__(self, monkeypatch: pytest.MonkeyPatch, start: str) -> None:
        self.now = datetime.fromisoformat(start).astimezone()
        monkeypatch.setattr("dayledger.dayedit.now_in", lambda tz: self.now.astimezone(tz))
        monkeypatch.setattr("dayledger.cli.now_in", lambda tz: self.now.astimezone(tz))

    def set(self, value: str) -> None:
        self.now = datetime.fromisoformat(value).astimezone()


@pytest.fixture
def amsterdam(journal: Path) -> None:
    journal.mkdir(mode=0o700, exist_ok=True)
    (journal / "config.toml").write_text('[format]\ntimezone = "Europe/Amsterdam"\n')


@pytest.mark.usefixtures("amsterdam")
def test_day_left_open_past_midnight(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    clock = _Clock(monkeypatch, "2026-12-28T23:50:00+01:00")

    def change(text: str) -> str:
        clock.set("2026-12-29T00:01:00+01:00")
        return text + "night\n"

    _editor(monkeypatch, change)
    code, _, err = invoke("day", journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err
    assert _rows(journal, "SELECT local_date, body FROM entries") == [("2026-12-29", "night")]


@pytest.mark.usefixtures("amsterdam")
def test_past_day_still_needs_a_header(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    _Clock(monkeypatch, "2026-12-30T10:00:00+01:00")
    _editor(monkeypatch, lambda text: text + "x\n")
    code, _, err = _run(journal, monkeypatch)
    assert code == 1 and "## HH:MM" in err


@pytest.mark.usefixtures("amsterdam")
def test_live_leftover_reaching_the_next_day_can_be_saved(
    journal: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    _Clock(monkeypatch, "2026-12-29T09:00:00+01:00")
    _leftover(journal, "# 2026-12-28\n\n# 2026-12-29\n\n## 00:10\nleft\n", "# 2026-12-28\n")
    monkeypatch.setattr("dayledger.cli._confirm", lambda question: True)
    code, _, err = _run(journal, monkeypatch, "--live", "--editor-cmd", _script(tmp_path, ""))
    assert code == 0, err
    assert _rows(journal, "SELECT local_date, body FROM entries") == [("2026-12-29", "left")]
    assert list((journal / "days").iterdir()) == []


def test_live_mentions_leftovers_of_other_days(
    journal: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    (journal / "days").mkdir(mode=0o700, parents=True)
    other = journal / "days" / "2026-12-20.md"
    other.write_text("## 10:00\nold\n")
    assert invoke("trust", journal=journal)[0] == 0
    code, _, err = _run(journal, monkeypatch, "--live", "--editor-cmd", _script(tmp_path, ""))
    assert code == 0, err
    assert str(other) in err and "dayledger day 2026-12-20 --live" in err
    assert other.exists()


@pytest.mark.usefixtures("amsterdam")
def test_live_file_grows_into_the_new_day(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    clock = _Clock(monkeypatch, "2026-12-28T23:50:00+01:00")
    conn = connect(journal / "dayledger.db")
    init_db(conn)
    said: list[str] = []
    editor = DayEditor(
        conn,
        load_config(journal),
        date(2026, 12, 28),
        report=lambda result: None,
        say=said.append,
        confirm=pytest.fail,
    )
    live = LiveFile(editor)
    live.open()
    assert live.path.read_text() == MARKER + "# 2026-12-28\n"
    clock.set("2026-12-29T00:01:00+01:00")
    live.path.write_text("# 2026-12-28\n\nnight\n")
    live.sync()
    stored = "# 2026-12-28\n\n# 2026-12-29\n\n## 00:01 #1\nnight\n"
    assert live.path.read_text() == MARKER + stored
    # The editor saves again from before the reload.
    live.path.write_text("# 2026-12-28\n\nnight\nmore\n")
    live.sync()
    assert live.path.read_text() == MARKER + stored + "more\n"
    assert said == [] and live.close()
    assert [tuple(row) for row in conn.execute("SELECT count(*) FROM entries")] == [(1,)]
    conn.close()
