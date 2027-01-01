from __future__ import annotations

import os
import stat
from collections.abc import Generator
from pathlib import Path

import pytest

from tests.conftest import invoke


@pytest.fixture(autouse=True)
def common_umask() -> Generator[None]:
    original = os.umask(0o022)
    yield
    os.umask(original)


def mode(path: Path) -> int:
    return stat.S_IMODE(path.stat().st_mode)


def test_new_journal_and_backups_are_private(
    journal: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    code, _, err = invoke("add", "secret", journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err
    assert mode(journal) == 0o700
    assert mode(journal / "dayledger.db") == 0o600

    code, _, err = invoke("backup", journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err
    assert mode(journal / "backups") == 0o700
    assert [mode(p) for p in (journal / "backups").glob("*.db")] == [0o600]

    target = tmp_path / "copy.db"
    code, _, err = invoke("backup", str(target), journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err
    assert mode(target) == 0o600


def test_existing_directory_keeps_its_mode(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    journal.mkdir(mode=0o755)
    code, _, err = invoke("add", "secret", journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err
    assert mode(journal) == 0o755
    assert mode(journal / "dayledger.db") == 0o600


def test_backup_refuses_dangling_symlink(
    journal: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    target, stolen = tmp_path / "copy.db", tmp_path / "stolen.db"
    target.symlink_to(stolen)
    code, _, err = invoke("backup", str(target), journal=journal, monkeypatch=monkeypatch)
    assert code == 1 and "exists" in err
    assert target.is_symlink() and not stolen.exists()


def test_forced_backup_replaces_symlink_not_destination(
    journal: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    target, other = tmp_path / "copy.db", tmp_path / "other"
    other.write_text("untouched", encoding="utf-8")
    target.symlink_to(other)
    code, _, err = invoke(
        "backup", str(target), "--force", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 0, err
    assert not target.is_symlink() and mode(target) == 0o600
    assert other.read_text(encoding="utf-8") == "untouched"
    assert not list(tmp_path.glob(".backup-*"))


def test_forced_backup_is_private(
    journal: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    target = tmp_path / "copy.db"
    target.touch()
    target.chmod(0o666)
    code, _, err = invoke(
        "backup", str(target), "--force", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 0, err
    assert mode(target) == 0o600


@pytest.mark.parametrize("name", ["dayledger.db", "dayledger.db-wal", "dayledger.db-shm"])
def test_backup_refuses_live_database(
    journal: Path, monkeypatch: pytest.MonkeyPatch, name: str
) -> None:
    assert invoke("add", "keep", journal=journal, monkeypatch=monkeypatch)[0] == 0
    code, _, err = invoke(
        "backup", str(journal / name), "--force", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 1 and "live journal" in err


@pytest.mark.parametrize("suffix", ["-wal", "-journal"])
def test_backup_refuses_target_with_leftover_log(
    journal: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, suffix: str
) -> None:
    target = tmp_path / "copy.db"
    (tmp_path / f"copy.db{suffix}").write_bytes(b"pending")
    code, _, err = invoke(
        "backup", str(target), "--force", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 1 and "leftover" in err
    assert not target.exists()


def test_backup_refuses_special_file(
    journal: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    target = tmp_path / "pipe"
    os.mkfifo(target)
    code, _, err = invoke(
        "backup", str(target), "--force", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 1 and "not a regular file" in err
    assert stat.S_ISFIFO(target.lstat().st_mode)
