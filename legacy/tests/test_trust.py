"""A journal found by directory search is used only if the user trusts it."""

from __future__ import annotations

import contextlib
import io
import os
import stat
import subprocess
import sys
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

import pytest

from dayledger.cli import main


def run(*args: str) -> tuple[int, str, str]:
    """Run without --dir, so the journal is discovered from the working directory."""
    out, err = io.StringIO(), io.StringIO()
    with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
        code = main(list(args))
    return code, out.getvalue(), err.getvalue()


@pytest.fixture
def repo(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Path:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    path = tmp_path / "repo"
    (path / ".git").mkdir(parents=True)
    (path / "sub").mkdir()
    monkeypatch.chdir(path)
    return path


@pytest.fixture
def planted(repo: Path) -> Path:
    data_dir = repo / "data"
    data_dir.mkdir()
    (data_dir / "config.toml").write_text("not toml [", encoding="utf-8")
    (data_dir / "dayledger.db").write_bytes(b"not a database")
    return data_dir


@pytest.mark.parametrize("command", [("add", "private"), ("list",), ("export",)])
def test_planted_journal_is_refused_unopened(
    planted: Path, monkeypatch: pytest.MonkeyPatch, command: tuple[str, ...]
) -> None:
    monkeypatch.chdir(planted.parent)
    code, out, err = run(*command)
    assert code == 1 and out == ""
    assert "Untrusted journal" in err and "dayledger trust" in err
    assert (planted / "dayledger.db").read_bytes() == b"not a database"
    assert sorted(p.name for p in planted.iterdir()) == ["config.toml", "dayledger.db"]


def test_trust_allows_journal(
    repo: Path, trust_state: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    (repo / "data").mkdir()
    monkeypatch.chdir(repo)
    code, out, err = run("trust")
    assert code == 0, err
    assert str((repo / "data").resolve()) in out
    assert run("add", "mine")[0] == 0
    assert run("trust")[0] == 0
    assert len(trust_state.read_text(encoding="utf-8").splitlines()) == 1
    assert stat.S_IMODE(trust_state.stat().st_mode) == 0o600


def test_self_created_journal_needs_no_trust(repo: Path) -> None:
    assert run("add", "first")[0] == 0
    code, out, err = run("list")
    assert code == 0, err
    assert "first" in out


def test_journal_created_with_dir_is_trusted(repo: Path) -> None:
    assert run("--dir", str(repo / "data"), "add", "first")[0] == 0
    assert run("list")[0] == 0


def test_explicit_location_skips_check(planted: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    (planted / "config.toml").unlink()
    (planted / "dayledger.db").unlink()
    assert run("--dir", str(planted), "add", "one")[0] == 0
    monkeypatch.setenv("DAYLEDGER_DIR", str(planted))
    assert run("list")[0] == 0
    monkeypatch.delenv("DAYLEDGER_DIR")
    assert run("list")[0] == 1


def test_dangling_symlink_is_not_recorded(repo: Path, trust_state: Path) -> None:
    (repo / "data").symlink_to(repo / "payload")
    code, _, err = run("add", "private")
    assert code == 1 and "Untrusted journal" in err
    assert not trust_state.exists()


def test_failed_creation_is_not_recorded(repo: Path, trust_state: Path) -> None:
    repo.chmod(0o500)
    try:
        code, _, err = run("add", "private")
    finally:
        repo.chmod(0o700)
    assert code == 1 and "Cannot create" in err
    assert not trust_state.exists()


def test_trust_without_journal(repo: Path) -> None:
    code, _, err = run("trust")
    assert code == 2 and "No journal" in err
    assert not (repo / "data").exists()


def test_parallel_first_runs_are_trusted(repo: Path) -> None:
    def add_one(index: int) -> subprocess.CompletedProcess[str]:
        return subprocess.run(
            [sys.executable, "-m", "dayledger.cli", "add", f"Entry {index}"],
            cwd=repo,
            env=dict(os.environ),
            capture_output=True,
            text=True,
            check=False,
        )

    with ThreadPoolExecutor(max_workers=8) as pool:
        results = list(pool.map(add_one, range(8)))

    assert [r.returncode for r in results] == [0] * 8, [r.stderr for r in results]


def _become_other_user(monkeypatch: pytest.MonkeyPatch) -> None:
    other = os.getuid() + 1
    monkeypatch.setattr(os, "getuid", lambda: other)


@pytest.mark.parametrize("command", [("list",), ("trust",)])
def test_journal_of_another_user_is_refused(
    repo: Path, monkeypatch: pytest.MonkeyPatch, command: tuple[str, ...]
) -> None:
    assert run("add", "mine")[0] == 0
    _become_other_user(monkeypatch)
    code, out, err = run(*command)
    assert code == 1 and out == "" and "another user" in err


def test_explicit_location_skips_owner_check(repo: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    assert run("add", "mine")[0] == 0
    _become_other_user(monkeypatch)
    assert run("--dir", str(repo / "data"), "list")[0] == 0


def test_journal_appearing_during_creation_is_refused(
    repo: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    def plant(data_dir: Path, *, required: bool) -> None:
        data_dir.mkdir()
        _become_other_user(monkeypatch)

    monkeypatch.setattr("dayledger.cli._record_new_journal", plant)
    code, _, err = run("add", "private")
    assert code == 1 and "another user" in err
    assert not (repo / "data" / "dayledger.db").exists()
