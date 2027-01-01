"""Write expected results of the Python functions for the Go tests.

Run from the repository root: uv run --project legacy python internal/parity/golden.py
"""

import json
import random
import re
import textwrap
from dataclasses import asdict
from datetime import date, datetime, timedelta
from pathlib import Path

from dayledger import config, day, parse, todos
from dayledger.errors import JournalError

RNG = random.Random(20261231)
TODAY = date(2026, 12, 28)


def outcome(call):
    """The result, or the message of the expected failure."""
    try:
        return {"ok": call()}
    except JournalError as exc:
        return {"error": str(exc)}


def write(package, name, cases):
    path = Path("internal") / package / "testdata" / f"{name}.json"
    path.parent.mkdir(exist_ok=True)
    lines = ",\n".join(json.dumps(case, ensure_ascii=False) for case in cases)
    path.write_text(f"[\n{lines}\n]\n", encoding="utf-8")


def soup(pieces, low=0, high=12):
    return "".join(RNG.choice(pieces) for _ in range(RNG.randint(low, high)))


def text_cases():
    pieces = list("aZé#_- '\"\\\t") + ["ΟΔΟΣ", "İ", "ß", "ﬁ", "\n", "\r\n", "\r", "\v", "\f"]
    pieces += ["\x1c", "\x1f", "\x85", "\xa0", "\u2028", "\u200b", "\x00", "\x7f", "𝔘", "٣", "Σ "]
    for _ in range(400):
        text = soup(pieces)
        yield {
            "text": text,
            "lines": text.splitlines(),
            "strip": text.strip(),
            "lower": text.lower(),
            "casefold": text.casefold(),
            "repr": repr(text),
        }


FORMATS = [
    "%Y-%m-%d",
    "%d-%m-%Y",
    "%d/%m/%y",
    "%d-%m",
    "%m.%d",
    "%d %B %Y",
    "%a %d %b",
    "%A %e %h",
    "%-d %-m %Y",
    "%_d-%0m-%Y",
    "%Y-%j",
    "%x",
    "%c",
    "%F",
    "%D",
    "%G-W%V-%u",
    "%Y %U %w",
    "%Y %W %a",
    "%d%m%y",
    "%%d %d-%m-%Y",
    "%C%y %g",
    "%f",
    "%n%t",
    "Q %d, %Y",
    "%Y-%m-%d %H:%M",
    "%d-%m-%Y %H.%M.%S",
    "%I:%M %p %d-%m-%Y",
    "%k %l %Y",
    "%X %x",
    "%r %F",
    "%R %T %Y-%m-%d",
    "%H:%M",
    "%d-%m %H:%M",
]


def format_cases():
    for _ in range(40):
        moment = datetime(1999, 1, 1) + timedelta(seconds=RNG.randrange(60 * 365 * 86400))
        for fmt in FORMATS:
            out = moment.strftime(fmt)
            inputs = [out, out.lower(), out.replace("0", "", 1), out + " ", out.replace(" ", "  ")]
            for text in {RNG.choice(inputs), out}:
                try:
                    parsed = datetime.strptime(text, fmt).isoformat()
                except ValueError, KeyError, IndexError, re.error:
                    parsed = ""
                yield {
                    "format": fmt,
                    "moment": moment.isoformat(),
                    "out": out,
                    "text": text,
                    "parsed": parsed,
                    "hasYear": config.has_year(fmt),
                }


def near_cases():
    for _ in range(600):
        today = date(2023, 1, 1) + timedelta(days=RNG.randrange(3000))
        text = f"{RNG.randint(1, 31):02}-{RNG.randint(1, 12):02}"
        if RNG.random() < 0.1:
            text = "29-02"
        try:
            found = config.strptime_near(text, "%d-%m", today).date().isoformat()
        except config.NotNearError as exc:
            found = str(exc)
        except ValueError:
            found = ""
        yield {"today": today.isoformat(), "text": text, "found": found}


def datetime_cases():
    for zone in ("Europe/Amsterdam", "America/Havana", "Australia/Lord_Howe", "UTC"):
        cfg = config.Config(data_dir=Path()).with_zone(zone)
        texts = [
            "2026-03-29 02:30",
            "2026-03-29 03:00",
            "2026-10-25 02:30",
            "2026-10-25T02:30:00",
            "2026-03-08 00:30",
            "2026-10-04 02:15",
            "2026-04-05 01:45",
            "2026-12-28",
            "2026-12-28T09:15:00+05:00",
            "2026-12-28T09:15:00.5Z",
            "2026-12-28 09:15:59-0930",
            "0001-01-01 00:00",
            "0001-01-02T00:00:00Z",
            "9999-12-31T23:00:00",
            "28-12-2026",
            f"2026-12-28 09:15 {zone}",
            "2026-02-30 10:00",
            "2026-12-28T25:00",
        ]
        for text in texts:

            def call():
                return config.utc_iso(cfg.parse_datetime(text, TODAY))  # noqa: B023

            yield {"zone": zone, "text": text, **outcome(call)}
        for on in (
            "2026-03-08",
            "2026-03-29",
            "2026-09-06",
            "2026-10-25",
            "0001-01-01",
            "9999-12-31",
        ):
            bounds = cfg.local_day_bounds_utc(date.fromisoformat(on))
            yield {"zone": zone, "day": on, "bounds": [item or "" for item in bounds]}


LINE_PIECES = [
    "TODO",
    "todo",
    "DONE",
    "close",
    "CANCEL",
    "Cancelled",
    "BLOCKED",
    "unblocked",
    "[",
    "]",
    "261228-1",
    "261228-12",
    "261228-0",
    "2612-1",
    ":",
    " ",
    "  ",
    "\t",
    "- ",
    "* ",
    "\xa0",
    "call",
    " due:fri",
    " plan:",
    "prio:high",
    " Priority:low",
    " #Car",
    "#",
    "x#y",
    " due: two",
    " months",
    "é",
    "\n",
    "\n",
    "\n",
]


def parse_cases():
    for _ in range(1500):
        lines = [
            soup(["", "", "- ", "* ", "  "], 1, 1)
            + RNG.choice(
                [
                    "TODO:",
                    "todo:",
                    "TODO[261228-1]:",
                    "DONE[261228-2]",
                    "BLOCKED[261228-3]:",
                    "UNBLOCKED[261228-3]",
                    "",
                    "CANCEL[261228-4]:",
                ]
            )
            + soup(LINE_PIECES, 0, 5)
            for _ in range(RNG.randint(1, 4))
        ]
        text = RNG.choice(["\n", "\r\n"]).join(lines) + RNG.choice(["", "\n"])
        entry = parse.parse_entry(text)
        yield {
            "text": text,
            "tags": list(entry.tags),
            "todos": [asdict(item) for item in entry.todos],
            "closings": [asdict(item) for item in entry.closings],
            "blockers": [asdict(item) for item in entry.blockers],
            "fields": [
                outcome(lambda: list(parse.split_todo_fields(item.text)))  # noqa: B023
                for item in entry.todos
            ],
            "ignored": parse.ignored_lines(text),
            "annotated": parse.annotate_body(
                text,
                {t.line_index: f"261228-{n + 7}" for n, t in enumerate(entry.todos)},
                {t.line_index: "new" for t in entry.todos[:1]},
            ),
            "renamed": parse.rename_tag(text, "car", "bus"),
        }


BODY_LINES = [
    "alpha",
    "beta",
    "gamma",
    "",
    "TODO[261228-1]: call #car due:fri",
    "TODO[261228-2]: book",
    "TODO[261228-1]: call #car due:mon",
    "TODO[261228-1]: ring #car due:fri prio:high",
    "TODO: new one",
    "DONE[261228-2]: ok",
    "\\## 10:00",
    "\\# 2026-12-28",
]


def random_body():
    return [RNG.choice(BODY_LINES) for _ in range(RNG.randint(1, 5))]


def mutate(sections):
    out = []
    for when, number, body in sections:
        choice = RNG.random()
        if choice < 0.08:
            continue
        body = list(body)
        if choice < 0.6:
            for _ in range(RNG.randint(1, 2)):
                action = RNG.choice(["add", "drop", "change"])
                at = RNG.randrange(len(body) + 1)
                if action == "add":
                    body.insert(at, RNG.choice(BODY_LINES))
                elif action == "drop" and body:
                    body.pop(min(at, len(body) - 1))
                elif body:
                    body[min(at, len(body) - 1)] = RNG.choice(BODY_LINES)
        if RNG.random() < 0.08:
            when = "11:11"
        out.append((when, number, body))
    if RNG.random() < 0.2:
        out.append((RNG.choice(["23:00", None]), None, random_body()))
    return out


def render(sections):
    lines = ["# 2026-12-28", ""]
    for when, number, body in sections:
        if when:
            lines.append(f"## {when}" + (f" #{number}" if number else ""))
        lines += [*body, ""]
    return "\n".join(lines)


def merge_cases():
    on = TODAY
    for _ in range(2500):
        base = [(f"{9 + n}:00", n + 1, random_body()) for n in range(RNG.randint(1, 3))]
        texts = [render(base), render(mutate(base)), render(mutate(base))]
        yield {
            "base": texts[0],
            "mine": texts[1],
            "current": texts[2],
            "conflicts": outcome(
                lambda: [asdict(c) for c in day.day_conflicts(*texts, on)]  # noqa: B023
            ),
            "merged": outcome(lambda: day.merge_day(*texts, on)),  # noqa: B023
            "preferred": outcome(lambda: day.merge_day(*texts, on, prefer_mine=True)),  # noqa: B023
        }


def section_cases():
    pieces = [
        "# 2026-12-28",
        "# 2026-12-29",
        "# 2026-13-01",
        "## 09:00 #1",
        "## 9:00",
        "## 10:00 #2",
        "## #3",
        "## 10:00x",
        "\\## 10:00",
        "\\\\# 2026-12-28",
        "## Title",
        "text",
        "",
        "  ",
    ]
    for _ in range(800):
        text = "\n".join(RNG.choice(pieces) for _ in range(RNG.randint(0, 7)))

        def sections():
            found = day.parse_day(text, TODAY)  # noqa: B023
            return {
                "sections": [
                    {
                        **asdict(s),
                        "day": s.day.isoformat(),
                        "time": s.time or "",
                        "entry_id": -1 if s.entry_id is None else s.entry_id,
                    }
                    for s in found
                ],
                "rendered": day.render_day(found, TODAY),
            }

        latest = day.latest_day(text)
        yield {"text": text, "latest": latest.isoformat() if latest else "", **outcome(sections)}


VALUES = [
    "none",
    "today",
    "TOMORROW",
    "day-after-tomorrow",
    "mon",
    "Friday",
    "sun",
    "3d",
    "2w",
    "2m",
    "1y",
    "3-workdays",
    "three-days",
    "in-one-week",
    "a-year",
    "an-m",
    "twelve-months",
    "0d",
    "9999y",
    "9999w",
    "+1w",
    "-2d",
    "soon",
    "2027-01-04",
    "04-01",
    "29-02",
    "13m",
]


def date_cases():
    base = config.Config(
        data_dir=Path(), holidays=frozenset({date(2027, 1, 4)}), yearly_holidays=frozenset({(1, 1)})
    )
    from dataclasses import replace

    for fmt in ("%Y-%m-%d", "%d-%m"):
        cfg = replace(base, date_format=fmt)
        for today in (
            TODAY,
            date(2026, 12, 31),
            date(2027, 1, 31),
            date(2028, 2, 29),
            date(9999, 12, 30),
        ):
            for value in VALUES:

                def resolve():
                    found, notes = todos.resolve_day("due", value, today, cfg)  # noqa: B023
                    return [found.isoformat() if found else "", notes]

                yield {
                    "format": fmt,
                    "today": today.isoformat(),
                    "value": value,
                    "resolved": outcome(resolve),
                    "note": todos.spaced_date_note(f"x plan: {value} #t", today, cfg) or "",
                }


def plan_cases():
    for _ in range(500):
        limit = RNG.choice([0, 1, 2, 3])
        cfg = config.Config(
            data_dir=Path(), max_per_workday=limit, holidays=frozenset({date(2026, 12, 31)})
        )
        items = []
        for number in range(RNG.randint(0, 12)):
            on = TODAY + timedelta(days=RNG.randint(-3, 7))
            due = on + timedelta(days=RNG.randint(0, 5)) if RNG.random() < 0.4 else None
            items.append(
                todos.Item(f"261228-{number + 1}", on, due, RNG.choice(["low", "normal", "high"]))
            )
        keep = frozenset(i.id for i in items if RNG.random() < 0.15)
        unfinished = RNG.random() < 0.3
        today = TODAY + timedelta(days=RNG.choice([0, 0, 5]))
        plan = todos.make_plan(items, today, cfg, keep=keep, unfinished=unfinished)
        yield {
            "limit": limit,
            "today": today.isoformat(),
            "items": [
                [i.id, i.day.isoformat(), i.due.isoformat() if i.due else "", i.priority]
                for i in items
            ],
            "keep": sorted(keep),
            "unfinished": unfinished,
            "moves": [[m.id, m.old.isoformat(), m.new.isoformat()] for m in plan.moves],
            "conflicts": [[i, d.isoformat()] for i, d in plan.conflicts],
            "changed": [
                [d.isoformat(), a, b, lim or 0] for d, a, b, lim in todos.changed_days(plan, cfg)
            ],
        }


write("pytext", "text", text_cases())
write("strftime", "formats", format_cases())
write("config", "near", near_cases())
write("config", "datetimes", datetime_cases())
write("parse", "entries", parse_cases())
write("day", "merges", merge_cases())
write("day", "sections", section_cases())
write("todos", "dates", date_cases())
write("todos", "plans", plan_cases())


def wrap_cases():
    pieces = [
        "a",
        "word",
        "-",
        "with-hyphen",
        " ",
        "  ",
        "\t",
        "é",
        "\xa0",
        "longlonglonglonglong",
        "…",
    ]
    for _ in range(800):
        text = soup(pieces, 0, 14)
        width = RNG.randint(8, 40)
        hang = RNG.randint(0, 6)
        lines = textwrap.wrap(
            text,
            width=width,
            initial_indent="  ",
            subsequent_indent=" " * hang,
            replace_whitespace=False,
            break_on_hyphens=False,
        )
        yield {"text": text, "width": width, "hang": hang, "lines": lines}


write("watch", "wraps", wrap_cases())
