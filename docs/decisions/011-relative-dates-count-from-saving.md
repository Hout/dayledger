# ADR-011: Relative dates count from the day of saving; date warnings never refuse

## Status

Accepted

## Date

2026-12-30

## Context

`due: friday` or `plan: +2d` written in an entry back-dated with `--at`, or in a day text edited after midnight, was counted from the entry date. The result was a date in the past or one the user did not mean. Colloquial values ("next week", "two months") and clamped dates (31 → 30) also surprised users.

## Decision

- Relative `due:`/`plan:` tokens count from the day of saving, never from the entry date. Callers pass `today` to `store`; no code reads the clock except through `internal/clock`.
- `SaveDay` remembers the day each `TODO` line was first saved (`Dated`), so text resent after midnight keeps its dates.
- Colloquial values are accepted. Surprising results (day number clamped, a day off, `due: two months` left as text) produce warnings that travel as `notes` to the CLI. A warning never refuses or moves a date.

## Alternatives Considered

### Count from the entry date

- Rejected: back-dated entries got deadlines in the past.

### Refuse surprising dates

- Rejected: interrupts writing. A warning lets the user fix it later.

## Consequences

- The same text saved on different days can give different dates, but only the first save of a line counts.
- Tests pin the clock instead of using the real one ([ADR-023](023-snapshot-and-recorded-tests.md)).

## References

Commits `b1cdc95`, `88cf59b`, `7b0b89d`, `a4503a8`.
