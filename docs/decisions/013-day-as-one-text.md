# ADR-013: Edit a whole day as one text, saved in one transaction

## Status

Accepted

## Date

2026-12-29

## Context

Writing through `add` and `entry edit` one entry at a time is slow when keeping a running log during the day. Users wanted to open a day in their editor, write freely and save. That text maps onto several entries and todos, which can change from elsewhere while the editor is open.

## Decision

- `dayledger day` renders a day as Markdown: `# YYYY-MM-DD` headings with `## HH:MM #ID` sections. `internal/day` parses, renders and three-way merges this text (per section, then line, then `TODO[id]` field). The package is pure.
- `Store.SaveDay` applies the whole text in one transaction. It:
  - refuses a stale `base`, a date outside the text's range and an entry moved to another date;
  - stamps headerless text with the current time;
  - soft-deletes only the entries the user confirmed.
- The range grows past midnight only for a text opened on today, or up to the dates in a leftover file. Date headings let a session continue past midnight.
- A section without `#ID` can only take over an entry added by the same `dayedit.Editor` (`Adoptable`), never an arbitrary entry.
- Conflicts are shown as diffs.

## Alternatives Considered

### Separate files per entry

- Rejected: loses the "one page per day" workflow.

### Last writer wins

- Rejected: silently loses outside changes.

## Consequences

- One save is atomic: either the whole day text applies or nothing does.
- The merge uses a port of Python's difflib (`internal/difflib`) so that it finds the same differences the original did.

## References

Commits `0453c64`, `1c96004`, `aa4a8a0`, `b1cdc95`, `02e8003`, `4879762`, `fa51721`. Guide: `docs/day-workflow.md`.
