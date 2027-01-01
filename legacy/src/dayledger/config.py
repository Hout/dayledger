"""Configuration loading, timezone resolution, and date formatting."""

from __future__ import annotations

import os
import re
import tomllib
from calendar import monthrange
from contextlib import suppress
from dataclasses import dataclass, replace
from datetime import UTC, date, datetime, time, timedelta
from functools import cache
from pathlib import Path
from zoneinfo import ZoneInfo, ZoneInfoNotFoundError

from .errors import ConfigError, InputError

WEEKDAYS = {
    "mon": 0,
    "tue": 1,
    "wed": 2,
    "thu": 3,
    "fri": 4,
    "sat": 5,
    "sun": 6,
}

PERIODS = ("day", "week", "month")

# Instants in this window can be shown in any zone (offsets span about -16h to +15h).
MIN_INSTANT = datetime(1, 1, 2, tzinfo=UTC)
MAX_INSTANT = datetime(9999, 12, 31, 9, tzinfo=UTC)

# A date typed without a year is the one nearest the reference day, at most this many days away.
YEAR_WINDOW_DAYS = 183
# Directives whose value depends on the year, so they need one in the format.
_YEAR_BOUND = re.compile(r"%[-_0^#]*\d*[EO]?[jUWV]")


class NotNearError(ValueError):
    """A date without a year that has no occurrence near the reference day (29 February)."""


@cache
def has_year(fmt: str) -> bool:
    """Whether a strftime format shows the year.

    2015 and 2026 have the same calendar, so only year directives (%Y, %y, %G, %F, %x...)
    render these two days differently.
    """
    return datetime(2015, 3, 4, 5, 6).strftime(fmt) != datetime(2026, 3, 4, 5, 6).strftime(fmt)


def strptime_near(text: str, fmt: str, today: date) -> datetime:
    """strptime that gives a format without a year the year nearest to today.

    The nearest occurrence is at most YEAR_WINDOW_DAYS away; on a tie the later one wins.
    """
    if has_year(fmt):
        return datetime.strptime(text, fmt)
    # 2000 is a leap year, so 29 February parses; the year is chosen below.
    parsed = datetime.strptime(f"{text} 2000", f"{fmt} %Y")
    found: list[datetime] = []
    for year in (today.year - 1, today.year, today.year + 1):
        with suppress(ValueError):
            candidate = parsed.replace(year=year)
            if abs((candidate.date() - today).days) <= YEAR_WINDOW_DAYS:
                found.append(candidate)
    if not found:
        raise NotNearError(f"no {parsed.day} {parsed:%B} within half a year; write YYYY-MM-DD")
    return min(found, key=lambda day: (abs((day.date() - today).days), day.date() < today))


def resolve_local_zone() -> ZoneInfo:
    """Resolve the system IANA zone, or raise with a remediation hint."""
    tz_env = os.environ.get("TZ")
    if tz_env:
        try:
            return ZoneInfo(tz_env)
        except (ZoneInfoNotFoundError, ValueError, KeyError) as exc:
            raise ConfigError(f"TZ={tz_env!r} is not a valid IANA timezone") from exc

    localtime = Path("/etc/localtime")
    if localtime.is_symlink():
        text = os.readlink(localtime)
        marker = "zoneinfo/"
        if marker in text:
            key = text.split(marker, 1)[1].lstrip("/")
            try:
                return ZoneInfo(key)
            except ZoneInfoNotFoundError, ValueError, KeyError:
                pass

    etc_timezone = Path("/etc/timezone")
    if etc_timezone.is_file():
        key = etc_timezone.read_text(encoding="utf-8").strip()
        try:
            return ZoneInfo(key)
        except ZoneInfoNotFoundError, ValueError, KeyError:
            pass

    hint = 'Set timezone = "Europe/Amsterdam" (or your IANA zone) in config.toml.'
    raise ConfigError(f"Cannot resolve local IANA timezone; {hint}")


def resolve_zone(name: str) -> ZoneInfo:
    if name == "local":
        return resolve_local_zone()
    try:
        return ZoneInfo(name)
    except (ZoneInfoNotFoundError, ValueError, KeyError) as exc:
        raise ConfigError(f"Unknown IANA timezone: {name!r}") from exc


DATA_DIR_NAME = "data"


def find_data_dir(start: Path) -> tuple[Path, bool]:
    """Default journal directory: ./data in start; no search in parent directories.

    Returns (data_dir, existed).
    """
    candidate = start.resolve() / DATA_DIR_NAME
    return candidate, candidate.is_dir()


def period_bounds(period: str, day: date) -> tuple[date, date]:
    """First and last day of the period holding day; weeks start on Monday."""
    if period == "week":
        start = day - timedelta(days=day.weekday())
        return start, start + min(timedelta(days=6), date.max - start)
    if period == "month":
        return day.replace(day=1), day.replace(day=monthrange(day.year, day.month)[1])
    return day, day


def adjacent_periods(period: str, day: date) -> tuple[date | None, date | None]:
    """First days of the periods before and after; None past the calendar's ends."""
    start, end = period_bounds(period, day)
    before = period_bounds(period, start - timedelta(days=1))[0] if start > date.min else None
    after = end + timedelta(days=1) if end < date.max else None
    return before, after


@dataclass(frozen=True)
class Config:
    data_dir: Path
    date_format: str = "%Y-%m-%d"
    datetime_format: str = "%Y-%m-%d %H:%M"
    timezone: str = "local"
    tz: ZoneInfo = ZoneInfo("UTC")
    tz_name: str = "UTC"
    default_priority: str = "normal"
    default_due_working_days: int = 0
    default_plan_working_days: int = 2
    max_per_workday: int = 5
    # Completing a todo writes a DONE entry.
    done_entry: bool = True
    working_days: frozenset[int] = frozenset(range(5))
    holidays: frozenset[date] = frozenset()
    # (month, day) of holidays that return every year.
    yearly_holidays: frozenset[tuple[int, int]] = frozenset()

    def is_working_day(self, day: date) -> bool:
        return (
            day.weekday() in self.working_days
            and day not in self.holidays
            and (day.month, day.day) not in self.yearly_holidays
        )

    def with_zone(self, name: str) -> Config:
        """Copy of this config using the named zone ('local' is resolved)."""
        tz = resolve_zone(name)
        return replace(self, timezone=name, tz=tz, tz_name=tz.key)

    def fmt_date(self, value: date | str) -> str:
        if isinstance(value, str):
            value = date.fromisoformat(value)
        return value.strftime(self.date_format)

    def fmt_datetime(self, dt: datetime) -> str:
        return f"{dt.astimezone(self.tz).strftime(self.datetime_format)} {self.tz_name}"

    def today(self) -> date:
        return datetime.now(self.tz).date()

    def parse_date(self, text: str, today: date | None = None) -> date:
        """A date in the configured format or ISO; without a year, the one nearest today."""
        try:
            return strptime_near(text, self.date_format, today or self.today()).date()
        except ValueError as exc:
            with suppress(ValueError):
                return date.fromisoformat(text)
            if isinstance(exc, NotNearError):
                raise InputError(f"Invalid date {text!r}: {exc}") from exc
            expected = self.date_format
            if expected != "%Y-%m-%d":
                expected += " or YYYY-MM-DD"
            raise InputError(f"Invalid date {text!r}; expected format {expected}") from exc

    def parse_iso_date(self, text: str) -> date:
        try:
            return date.fromisoformat(text)
        except ValueError as exc:
            raise InputError(f"Invalid canonical date {text!r}") from exc

    def parse_datetime(self, text: str, today: date | None = None) -> datetime:
        """Parse an ISO datetime or configured-format datetime in configured zone.

        A configured format without a year takes the year nearest today.
        """
        out_of_range = f"Datetime out of range: {text!r}"
        try:
            parsed = self._parse_datetime(text, today)
        except OverflowError as exc:
            raise InputError(out_of_range) from exc
        if not MIN_INSTANT <= parsed <= MAX_INSTANT:
            raise InputError(out_of_range)
        return parsed

    def _parse_datetime(self, text: str, today: date | None) -> datetime:
        try:
            dt = datetime.fromisoformat(text)
        except ValueError:
            dt = None
        if dt is not None and dt.tzinfo is None:
            # Bare ISO-like input: interpret in configured zone.
            return self._local_aware(dt)
        if dt is not None:
            return self.check_local_time(dt.astimezone(self.tz))

        suffix = f" {self.tz_name}"
        if text.endswith(suffix):
            text = text[: -len(suffix)]
        try:
            naive = strptime_near(text, self.datetime_format, today or self.today())
        except ValueError as exc:
            raise InputError(
                f"Invalid datetime {text!r}; expected ISO 8601 with offset "
                f"or {self.datetime_format}"
            ) from exc
        return self._local_aware(naive)

    def _local_aware(self, naive: datetime) -> datetime:
        aware = naive.replace(tzinfo=self.tz, fold=0)
        return self.check_local_time(aware)

    def check_local_time(self, aware: datetime) -> datetime:
        """Reject nonexistent local times (spring-forward gap)."""
        roundtrip = aware.astimezone(UTC).astimezone(self.tz)
        if roundtrip.replace(tzinfo=None) != aware.replace(tzinfo=None):
            raise InputError(f"Nonexistent local time in {self.tz_name}: {aware}")
        return aware

    def local_day_bounds_utc(self, day: date) -> tuple[str | None, str | None]:
        """Half-open UTC bounds [day 00:00, next day 00:00) in configured zone.

        A bound outside the representable date range is None (unbounded).
        """
        next_day = day + timedelta(days=1) if day < date.max else None
        return self._midnight_utc(day), self._midnight_utc(next_day) if next_day else None

    def _midnight_utc(self, day: date) -> str | None:
        # No nonexistent-time check: where DST skips midnight, fold=0 converts 00:00 to the
        # transition instant, which is the first valid instant of that day.
        try:
            return utc_iso(datetime.combine(day, time.min, tzinfo=self.tz))
        except OverflowError:
            return None


def utc_iso(dt: datetime) -> str:
    return dt.astimezone(UTC).isoformat(timespec="seconds").replace("+00:00", "Z")


def parse_utc(text: str) -> datetime:
    return datetime.fromisoformat(text.replace("Z", "+00:00"))


def _read_config_file(path: Path) -> dict[str, object]:
    if not path.exists():
        return {}
    try:
        with path.open("rb") as handle:
            return tomllib.load(handle)
    except (OSError, UnicodeDecodeError, tomllib.TOMLDecodeError) as exc:
        raise ConfigError(f"Cannot read config {path}: {exc}") from exc


def _config_sections(raw: dict[str, object]) -> tuple[dict[str, object], dict[str, object]]:
    fmt = raw.get("format", {})
    todo_cfg = raw.get("todos", {})
    if not isinstance(fmt, dict) or not isinstance(todo_cfg, dict):
        raise ConfigError("Config sections [format] and [todos] must be tables")
    return fmt, todo_cfg


def _validate_formats(date_format: str, datetime_format: str) -> None:
    for key, value in (("format.date", date_format), ("format.datetime", datetime_format)):
        if "%Z" in value or "%z" in value:
            raise ConfigError(f"{key} must not contain %Z or %z; zone is appended automatically")
    try:
        datetime(2026, 1, 2, 3, 4).strftime(date_format)
        datetime(2026, 1, 2, 3, 4).strftime(datetime_format)
    except ValueError as exc:
        raise ConfigError(f"Invalid strftime directive: {exc}") from exc
    for key, value in (("format.date", date_format), ("format.datetime", datetime_format)):
        if not has_year(value) and _YEAR_BOUND.search(value.replace("%%", "")):
            raise ConfigError(
                f"{key} without a year must not contain %j, %U, %W or %V; they need the year"
            )


def _parse_working_days(raw_days: object) -> frozenset[int]:
    if not isinstance(raw_days, list) or not raw_days:
        raise ConfigError("todos.working_days must be a non-empty list of weekdays")
    working: set[int] = set()
    for item in raw_days:
        key = str(item).strip().lower()
        if key not in WEEKDAYS:
            raise ConfigError(f"Invalid weekday {item!r}; use mon..sun")
        working.add(WEEKDAYS[key])
    return frozenset(working)


def _parse_holidays(raw: object) -> tuple[frozenset[date], frozenset[tuple[int, int]]]:
    """TOML dates or "YYYY-MM-DD" for one day, "MM-DD" for every year."""
    if not isinstance(raw, list):
        raise ConfigError("todos.holidays must be a list of dates")
    once: set[date] = set()
    yearly: set[tuple[int, int]] = set()
    for item in raw:
        # A TOML datetime prints with a time, so it fails the pattern.
        text = str(item)
        match = re.fullmatch(r"(\d{4}-)?(\d\d)-(\d\d)", text, re.ASCII)
        try:
            if not match:
                raise ValueError
            if match[1]:
                once.add(date.fromisoformat(text))
            else:
                day = date(2000, int(match[2]), int(match[3]))  # a leap year allows 02-29
                yearly.add((day.month, day.day))
        except ValueError as exc:
            raise ConfigError(
                f"Invalid todos.holidays date {text!r}; use YYYY-MM-DD or MM-DD"
            ) from exc
    return frozenset(once), frozenset(yearly)


def _parse_count(todo_cfg: dict[str, object], key: str, default: int) -> int:
    value = todo_cfg.get(key, default)
    if not isinstance(value, int) or isinstance(value, bool):
        raise ConfigError(f"todos.{key} must be an integer")
    if value < 0:
        raise ConfigError(f"todos.{key} must be >= 0")
    return value


def load_config(data_dir: Path, config_path: Path | None = None) -> Config:
    path = config_path.expanduser() if config_path else data_dir / "config.toml"
    if config_path and not path.is_file():
        raise ConfigError(f"Config file not found: {path}")
    raw = _read_config_file(path)
    fmt, todo_cfg = _config_sections(raw)

    date_format = str(fmt.get("date", "%Y-%m-%d"))
    datetime_format = str(fmt.get("datetime", "%Y-%m-%d %H:%M"))
    timezone_name = str(fmt.get("timezone", "local"))
    _validate_formats(date_format, datetime_format)

    default_priority = str(todo_cfg.get("default_priority", "normal"))
    if default_priority not in {"low", "normal", "high"}:
        raise ConfigError("todos.default_priority must be low, normal, or high")

    due_days = _parse_count(todo_cfg, "default_due_working_days", 0)
    plan_days = _parse_count(todo_cfg, "default_plan_working_days", 2)
    limit = _parse_count(todo_cfg, "max_per_workday", 5)
    working = _parse_working_days(todo_cfg.get("working_days", ["mon", "tue", "wed", "thu", "fri"]))
    done_entry = todo_cfg.get("done_entry", True)
    if not isinstance(done_entry, bool):
        raise ConfigError("todos.done_entry must be true or false")
    holidays, yearly = _parse_holidays(todo_cfg.get("holidays", []))
    return Config(
        data_dir=data_dir,
        date_format=date_format,
        datetime_format=datetime_format,
        default_priority=default_priority,
        default_due_working_days=due_days,
        default_plan_working_days=plan_days,
        max_per_workday=limit,
        done_entry=done_entry,
        working_days=working,
        holidays=holidays,
        yearly_holidays=yearly,
    ).with_zone(timezone_name)
