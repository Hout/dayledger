from __future__ import annotations

from datetime import date, datetime
from pathlib import Path
from zoneinfo import ZoneInfo

import pytest

from dayledger.cli import main
from dayledger.config import Config, find_data_dir, load_config, resolve_local_zone
from dayledger.errors import ConfigError, InputError
from tests.conftest import invoke


def test_defaults(tmp_path: Path) -> None:
    cfg = load_config(tmp_path / "data")
    assert cfg.date_format == "%Y-%m-%d"
    assert cfg.datetime_format == "%Y-%m-%d %H:%M"
    assert cfg.default_priority == "normal"
    assert cfg.default_due_working_days == 0
    assert len(cfg.working_days) == 5


def test_custom_formats_and_roundtrip(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    data_dir = tmp_path / "data"
    data_dir.mkdir()
    (data_dir / "config.toml").write_text(
        '[format]\ndate = "%d-%m-%Y"\ndatetime = "%d-%m-%Y %H:%M"\ntimezone = "Europe/Amsterdam"\n',
        encoding="utf-8",
    )
    cfg = load_config(data_dir)
    assert cfg.tz_name == "Europe/Amsterdam"
    assert cfg.parse_date("28-12-2026") == date(2026, 12, 28)
    assert cfg.fmt_date(date(2026, 12, 28)) == "28-12-2026"
    dt = cfg.parse_datetime("28-12-2026 09:15")
    assert dt.utcoffset() == ZoneInfo("Europe/Amsterdam").utcoffset(dt)
    assert cfg.fmt_datetime(dt) == "28-12-2026 09:15 Europe/Amsterdam"


@pytest.mark.parametrize(
    "content",
    [
        '[format]\ndate = "%d-%m-%Y %Z"\n',
        '[format]\ndatetime = "%Y-%m-%d %H:%M %z"\n',
        "[todos]\nworking_days = []\n",
        '[todos]\nworking_days = ["funday"]\n',
        "[todos]\ndefault_due_working_days = -1\n",
        '[todos]\ndefault_priority = "urgent"\n',
        '[format]\ntimezone = "Mars/Olympus"\n',
    ],
)
def test_invalid_config(tmp_path: Path, content: str) -> None:
    data_dir = tmp_path / "data"
    data_dir.mkdir()
    (data_dir / "config.toml").write_text(content, encoding="utf-8")
    with pytest.raises(ConfigError):
        load_config(data_dir)


def test_local_zone_from_env(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    assert resolve_local_zone().key == "Europe/Amsterdam"


def test_local_zone_unresolvable(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    monkeypatch.setenv("TZ", "Not/AZone")
    with pytest.raises(ConfigError, match="not a valid IANA"):
        load_config(tmp_path / "data")


def test_dst_gap_and_fold() -> None:
    cfg = Config(
        data_dir=Path("."),
        timezone="Europe/Amsterdam",
        tz=ZoneInfo("Europe/Amsterdam"),
        tz_name="Europe/Amsterdam",
    )
    with pytest.raises(InputError, match="Nonexistent local time"):
        cfg.parse_datetime("2026-03-29 02:30")
    dt = cfg.parse_datetime("2026-10-25 02:30")
    assert dt.fold == 0
    assert dt.utcoffset() == ZoneInfo("Europe/Amsterdam").utcoffset(dt)
    assert cfg.check_local_time(dt) == dt


def test_local_day_bounds_utc() -> None:
    cfg = Config(
        data_dir=Path("."),
        timezone="Europe/Amsterdam",
        tz=ZoneInfo("Europe/Amsterdam"),
        tz_name="Europe/Amsterdam",
    )
    start, end = cfg.local_day_bounds_utc(date(2026, 12, 28))
    assert start == "2026-12-27T23:00:00Z"
    assert end == "2026-12-28T23:00:00Z"


def test_utc_helpers() -> None:
    dt = datetime(2026, 12, 28, 10, 0, tzinfo=ZoneInfo("Europe/Amsterdam"))
    assert dt.astimezone(ZoneInfo("UTC")).isoformat() == "2026-12-28T09:00:00+00:00"


def test_find_data_dir_uses_only_the_start_directory(tmp_path: Path) -> None:
    nested = tmp_path / "a" / "b"
    nested.mkdir(parents=True)
    (tmp_path / "data").mkdir()
    found, existed = find_data_dir(nested)
    assert found == nested.resolve() / "data"
    assert not existed
    (nested / "data").mkdir()
    found, existed = find_data_dir(nested)
    assert found == nested.resolve() / "data"
    assert existed


def test_missing_explicit_config_is_rejected(tmp_path: Path, capsys: pytest.CaptureFixture) -> None:
    data_dir = tmp_path / "data"
    missing = tmp_path / "nope.toml"
    assert main(["--dir", str(data_dir), "--config", str(missing), "add", "x"]) == 1
    assert "Config file not found" in capsys.readouterr().err
    assert not data_dir.exists()


def test_day_bounds_when_dst_skips_midnight(journal: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    journal.mkdir()
    (journal / "config.toml").write_text('[format]\ntimezone = "Africa/Cairo"\n', encoding="utf-8")
    for at, label in (
        ("2026-04-23T23:59:59+02:00", "eve"),
        ("2026-04-24T01:00:00+03:00", "first-instant"),
    ):
        code, _, err = invoke("add", "--at", at, label, journal=journal, monkeypatch=monkeypatch)
        assert code == 0, err

    code, out, err = invoke(
        "list", "--from", "2026-04-24", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 0, err
    assert "first-instant" in out and "eve" not in out
    code, out, err = invoke("list", "--to", "2026-04-23", journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err
    assert "eve" in out and "first-instant" not in out
    code, _, err = invoke(
        "add", "--at", "2026-04-24 00:30", "gap", journal=journal, monkeypatch=monkeypatch
    )
    assert code == 1 and "Nonexistent local time" in err


@pytest.mark.parametrize(
    ("args", "found"),
    [
        (("--to", "9999-12-31"), True),
        (("--from", "9999-12-31"), False),
        (("--from", "0001-01-01"), True),
        (("--from", "0001-01-01", "--to", "9999-12-31"), True),
    ],
)
def test_day_bounds_at_date_range_limits(
    journal: Path, monkeypatch: pytest.MonkeyPatch, args: tuple[str, ...], found: bool
) -> None:
    # East of UTC, so 0001-01-01 00:00 local is before the earliest UTC instant.
    monkeypatch.setenv("TZ", "Europe/Amsterdam")
    invoke("add", "--at", "2026-12-28 09:15", "entry", journal=journal, monkeypatch=monkeypatch)
    code, out, err = invoke("list", *args, journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err
    assert ("entry" in out) is found
