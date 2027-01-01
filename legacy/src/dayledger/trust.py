"""Which journals found by directory search the user has agreed to use."""

from __future__ import annotations

import json
import os
from pathlib import Path

from .errors import InputError


def _trust_file() -> Path:
    state = os.environ.get("XDG_STATE_HOME", "")
    # The XDG spec says to ignore relative values.
    base = Path(state) if os.path.isabs(state) else Path.home() / ".local" / "state"
    return base / "dayledger" / "trusted"


def _entry(data_dir: Path) -> str:
    """One line per journal; JSON keeps a newline in a path from adding more."""
    return json.dumps(str(data_dir.resolve()))


def is_trusted(data_dir: Path) -> bool:
    try:
        text = _trust_file().read_text(encoding="utf-8")
    except FileNotFoundError:
        return False
    except (OSError, UnicodeDecodeError) as exc:
        raise InputError(f"Cannot read trust list {_trust_file()}: {exc}") from exc
    return _entry(data_dir) in text.splitlines()


def check_owner(data_dir: Path) -> None:
    """Refuse a journal, or a link to one, that another user put there."""
    getuid = getattr(os, "getuid", None)
    if getuid is None:
        return
    try:
        owners = {data_dir.lstat().st_uid, data_dir.stat().st_uid}
    except OSError as exc:
        raise InputError(f"Cannot inspect journal {data_dir}: {exc}") from exc
    if owners != {getuid()}:
        raise InputError(
            f"Journal at {data_dir} belongs to another user; use --dir if you mean to use it."
        )


def trust(data_dir: Path) -> None:
    if is_trusted(data_dir):
        return
    path = _trust_file()
    try:
        path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        # Appending one line at a time keeps concurrent first runs from losing entries.
        fd = os.open(path, os.O_WRONLY | os.O_APPEND | os.O_CREAT, 0o600)
        with open(fd, "w", encoding="utf-8") as handle:
            handle.write(_entry(data_dir) + "\n")
    except OSError as exc:
        raise InputError(f"Cannot write trust list {path}: {exc}") from exc
