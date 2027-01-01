# ADR-012: A date without a year means the nearest occurrence

## Status

Accepted

## Date

2026-12-31

## Context

Users may configure a date format without a year, such as `%d-%m`. Taking the current year breaks at year end: "05-01" typed on 31 December became 360 days ago. Prefer-future turns yesterday into next year, and prefer-past turns next week into last year.

## Decision

- A configured format without a year is read as the occurrence nearest a reference day (`config.ParseNear`): at most 183 days away (`YearWindowDays`), and on a tie the later date wins.
- A date with no occurrence inside the window (29 February outside a leap window) is an input error that asks for `YYYY-MM-DD`.
- `Config.ParseDate` also accepts ISO `YYYY-MM-DD` when the configured format does not fit.
- Callers pass `today` (default: the clock in the configured zone).
- Editor text writes such dates as ISO, so a resave does not move a stored date into another year.

## Alternatives Considered

### Current year

- Rejected: wrong near year end.

### Prefer future for deadlines, prefer past for history filters

- Rejected: one rule is simpler, and past-date refusal and warnings ([ADR-010](010-planned-day-and-working-days.md), [ADR-011](011-relative-dates-count-from-saving.md)) already catch a date that lands in the past.

### Ties stay in the current year

- Rejected: most typed dates are deadlines and plans, and a later date never triggers the past-date refusal.

## Consequences

- No typed date is ever more than 183 days from today.
- `--from` and `--to` are resolved independently, so a pair near the window edge can come out inverted.

## References

Commits `3b441ac`, `ec8ce2f`, `c298a88`. Research: `reports/Yearless date parsing options.md` (local, untracked).
