from __future__ import annotations

from datetime import date

import pytest

from dayledger.day import (
    Section,
    day_conflicts,
    latest_day,
    merge_day,
    parse_day,
    render_day,
)
from dayledger.errors import ConflictError, InputError

DAY = date(2026, 12, 28)
NEXT = date(2026, 12, 29)
HEAD = "# 2026-12-28\n\n"
TEXT = HEAD + "## 09:15 #1\nTook the bus.\n\nStill here.\n\n## 14:30\nLunch\n"


def test_parse_day() -> None:
    assert parse_day(TEXT, DAY) == [
        Section("09:15", 1, "Took the bus.\n\nStill here.", 3, DAY),
        Section("14:30", None, "Lunch", 8, DAY),
    ]


def test_render_round_trips() -> None:
    assert render_day(parse_day(TEXT, DAY), DAY) == TEXT


def test_date_headings_split_days() -> None:
    text = TEXT + "\n# 2026-12-29\n\nnight\n\n## 00:10 #2\nx\n"
    sections = parse_day(text, DAY)
    assert [(s.day, s.time, s.body) for s in sections[2:]] == [
        (NEXT, None, "night"),
        (NEXT, "00:10", "x"),
    ]
    assert render_day(sections, DAY) == text
    assert latest_day(text) == NEXT
    assert latest_day("## 09:00\nx\n") is None


def test_text_without_date_heading_belongs_to_the_file_day() -> None:
    assert parse_day("## 09:00 #1\na\n", DAY)[0].day == DAY


def test_impossible_date_heading_is_rejected() -> None:
    with pytest.raises(InputError, match="Line 1"):
        parse_day("# 2026-13-01\nx\n", DAY)


def test_other_headings_are_text() -> None:
    assert parse_day("## 09:00\n# Ideas\n# 2026-12-29 plans\n", DAY)[0].body == (
        "# Ideas\n# 2026-12-29 plans"
    )


def test_text_before_first_header_is_a_section() -> None:
    assert parse_day("\nHello\n## 10:00\nx", DAY)[0] == Section(None, None, "Hello", 2, DAY)
    assert parse_day(" \n\n", DAY) == []
    assert render_day([], DAY) == "# 2026-12-28\n"


def test_header_lookalike_in_body_is_escaped() -> None:
    body = "## 10:00 standup\n\\## 11:00\n## Notes\n# 2026-12-30"
    text = render_day([Section("09:00", 1, body, 1, DAY)], DAY)
    assert "\n\\## 10:00 standup\n\\\\## 11:00\n## Notes\n\\# 2026-12-30\n" in text
    assert parse_day(text, DAY)[0].body == body


@pytest.mark.parametrize("header", ["## 14:30 #4x", "## 14:30 lunch", "## #12"])
def test_damaged_header_is_rejected(header: str) -> None:
    with pytest.raises(InputError, match="Line 2"):
        parse_day(f"a\n{header}\n", DAY)


def test_repeated_entry_id_is_rejected() -> None:
    with pytest.raises(InputError, match="#1 appears twice"):
        parse_day("## 09:00 #1\na\n## 10:00 #1\nb\n", DAY)


BASE = HEAD + "## 09:00 #1\none\n\n## 10:00 #2\ntwo\n"


def test_merge_takes_both_sides() -> None:
    mine = BASE.replace("one", "one mine") + "\n## 12:00\nnew\n"
    current = BASE.replace("two", "two theirs") + "\n## 11:00 #3\nadded\n"
    merged = {s.entry_id: s.body for s in parse_day(merge_day(BASE, mine, current, DAY), DAY)}
    assert merged == {1: "one mine", 2: "two theirs", None: "new", 3: "added"}


def test_merge_keeps_each_entry_on_its_day() -> None:
    mine = BASE + "\n# 2026-12-29\n\nnight\n"
    current = BASE + "\n## 11:00 #3\nadded\n\n# 2026-12-29\n\n## 00:05 #4\nlate\n"
    merged = parse_day(merge_day(BASE, mine, current, DAY), DAY)
    assert [(s.day, s.body) for s in merged] == [
        (DAY, "one"),
        (DAY, "two"),
        (DAY, "added"),
        (NEXT, "night"),
        (NEXT, "late"),
    ]


def test_merge_deletions() -> None:
    first = HEAD + "## 09:00 #1\none\n"
    assert merge_day(BASE, first, BASE, DAY) == first
    assert merge_day(BASE, BASE, first, DAY) == first


@pytest.mark.parametrize(
    ("mine", "current"),
    [
        (BASE.replace("one", "mine"), BASE.replace("one", "theirs")),
        (BASE.replace("two", "mine"), "## 09:00 #1\none\n"),
        ("## 09:00 #1\none\n", BASE.replace("two", "theirs")),
    ],
    ids=["both", "deleted elsewhere", "deleted here"],
)
def test_merge_conflict(mine: str, current: str) -> None:
    with pytest.raises(ConflictError, match="#"):
        merge_day(BASE, mine, current, DAY)


def _entry(*lines: str, time: str = "09:00") -> str:
    return HEAD + f"## {time} #1\n" + "".join(f"{line}\n" for line in lines)


TODO = "TODO[261228-1]: Book MOT plan:2026-12-30"


@pytest.mark.parametrize(
    ("base", "mine", "theirs", "merged"),
    [
        (
            [TODO],
            [TODO.replace("MOT", "MOT #car")],
            [TODO.replace("12-30", "12-31")],
            ["TODO[261228-1]: Book MOT #car plan:2026-12-31"],
        ),
        (
            [TODO],
            [f"{TODO} prio:high"],
            [TODO.replace("plan:2026-12-30", "due:2027-01-04 plan:2026-12-30")],
            ["TODO[261228-1]: Book MOT due:2027-01-04 plan:2026-12-30 prio:high"],
        ),
        (
            [TODO],
            ["TODO[261228-1]: Book MOT"],
            [TODO.replace("Book", "Plan")],
            ["TODO[261228-1]: Plan MOT"],
        ),
        (["a", TODO], ["a mine", TODO], ["a", TODO.replace("12-30", "12-31")],
         ["a mine", TODO.replace("12-30", "12-31")]),
        (["a", "b", "c"], ["A", "b", "c"], ["a", "b", "C"], ["A", "b", "C"]),
        (["TODO: x"], ["TODO: x", "more"], [TODO], [TODO, "more"]),
    ],
    ids=["text and plan", "prio and due", "cleared token", "line and field", "lines", "new id"],
)  # fmt: skip
def test_merge_within_an_entry(
    base: list[str], mine: list[str], theirs: list[str], merged: list[str]
) -> None:
    texts = _entry(*base), _entry(*mine), _entry(*theirs)
    assert day_conflicts(*texts, DAY) == []
    assert merge_day(*texts, DAY) == _entry(*merged)


@pytest.mark.parametrize(
    ("base", "mine", "theirs"),
    [
        ([TODO], [TODO.replace("12-30", "12-31")], [TODO.replace("12-30", "12-29")]),
        ([TODO, "a"], ["a"], [TODO.replace("12-30", "12-31"), "a"]),
        (["a"], ["a", "mine"], ["a", "theirs"]),
        ([TODO], [f"{TODO} prio:high prio:low"], [TODO.replace("12-30", "12-31")]),
    ],
    ids=["same field", "removed and changed", "both append", "bad tokens"],
)
def test_merge_within_an_entry_conflicts(
    base: list[str], mine: list[str], theirs: list[str]
) -> None:
    with pytest.raises(ConflictError, match="#1"):
        merge_day(_entry(*base), _entry(*mine), _entry(*theirs), DAY)


def test_merge_takes_a_changed_time_and_a_changed_body() -> None:
    base = _entry("a")
    merged = merge_day(base, _entry("b"), _entry("a", time="10:00"), DAY)
    assert merged == _entry("b", time="10:00")
