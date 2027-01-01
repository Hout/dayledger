from __future__ import annotations

from datetime import date
from pathlib import Path

import pytest

from dayledger.config import Config
from dayledger.db import connect
from dayledger.errors import InputError
from dayledger.parse import annotate_body, extract_tags, parse_entry
from dayledger.todos import add_working_days, default_due, validate_explicit_id
from tests.conftest import invoke


def test_parse_entry_and_annotations() -> None:
    text = (
        "Took the #Bus and #bus #car\nTODO: Call the garage #CAR\n- todo[261228-9]: Book dentist\n"
    )
    parsed = parse_entry(text)
    assert parsed.tags == ("bus", "car")
    assert len(parsed.todos) == 2
    assert parsed.todos[0].line_index == 1
    assert parsed.todos[0].id is None
    assert parsed.todos[0].text == "Call the garage #CAR"
    assert parsed.todos[1].id == "261228-9"
    assert parsed.todos[1].text == "Book dentist"
    annotated = annotate_body(text, {1: "261228-1"})
    assert "TODO[261228-1]: Call the garage #CAR" in annotated
    assert "- todo[261228-9]: Book dentist" in annotated


def test_extract_tags_unicode_and_numbers() -> None:
    assert extract_tags("#café #123 #a-b #a-b") == ("café", "123", "a-b")
    assert extract_tags("##heading") == ("heading",)


def test_working_days() -> None:
    mon_fri = Config(data_dir=Path(".")).is_working_day
    assert add_working_days(date(2026, 12, 28), 2, mon_fri) == date(2026, 12, 30)
    assert add_working_days(date(2026, 12, 25), 2, mon_fri) == date(2026, 12, 29)
    assert add_working_days(date(2026, 12, 26), 2, mon_fri) == date(2026, 12, 29)
    assert add_working_days(date(2026, 12, 28), 0, mon_fri) == date(2026, 12, 28)
    sun_thu = Config(data_dir=Path("."), working_days=frozenset({6, 0, 1, 2, 3})).is_working_day
    assert add_working_days(date(2026, 12, 28), 2, sun_thu) == date(2026, 12, 30)


def test_default_due_zero() -> None:
    cfg = Config(data_dir=Path("."), default_due_working_days=0)
    assert default_due(date(2026, 12, 28), cfg) is None


def test_explicit_id_validation() -> None:
    validate_explicit_id("261228-1", "261228")
    with pytest.raises(InputError):
        validate_explicit_id("261229-1", "261228")
    with pytest.raises(InputError):
        validate_explicit_id("261228-0", "261228")
    with pytest.raises(InputError):
        validate_explicit_id("abc", "261228")


@pytest.mark.parametrize("ordinal", ["1234567", "9" * 5000, "1\u0661"], ids=["7", "5000", "uni"])
def test_explicit_id_ordinal_is_bounded(ordinal: str) -> None:
    validate_explicit_id("261228-999999", "261228")
    with pytest.raises(InputError):
        validate_explicit_id(f"261228-{ordinal}", "261228")


def test_oversized_stored_ordinal_does_not_block_the_date(
    journal: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    args = ("add", "--at", "2026-12-28T09:00:00+01:00")
    assert invoke(*args, "TODO: one", journal=journal, monkeypatch=monkeypatch)[0] == 0
    # As stored by earlier versions, which accepted any number of digits.
    conn = connect(journal / "dayledger.db")
    conn.execute("PRAGMA foreign_keys = OFF")
    conn.execute("UPDATE todos SET id = ?", ("261228-" + "9" * 4300,))
    conn.close()
    code, out, err = invoke(*args, "TODO: two", journal=journal, monkeypatch=monkeypatch)
    assert code == 0, err
    assert "[261228-1]" in out
