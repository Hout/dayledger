# ADR-003: Store canonical UTC and ISO dates; format only at the boundary

## Status

Accepted

## Date

2026-12-28

## Context

Users set date and time formats and a time zone in `config.toml`, and may change them later or travel. If stored values followed the config, a config change would corrupt or reinterpret existing data. Local times are also ambiguous: in a DST fold an hour occurs twice, and in a DST gap it does not exist.

## Decision

- Timestamps are stored as UTC ISO strings ending in `Z`.
- `local_date`, `todos.due` and `todos.scheduled` are stored as `YYYY-MM-DD`.
- `entries.tz` stores a resolved IANA identifier or `UTC`, never `"local"`.
- Formatting and parsing with the configured formats happen only at the I/O boundary, through `Config`.
- An ambiguous local time means its first occurrence. A nonexistent local time is rejected (`config.Instant`). This applies uniformly to `--at`, `--from`/`--to`/`--date` and due dates.
- One exception: when DST skips midnight, a `--from`/`--to` day bound uses the day's first valid instant.
- A missing IANA zone and the directives `%Z`/`%z` in configured formats are rejected.

## Alternatives Considered

### Store local times with an offset

- Rejected: comparing and sorting across zone changes gets harder, and the config would no longer be the only place where presentation is decided.

## Consequences

- Changing `format.*` or `timezone` never touches stored data. Entries keep their own zone for display.
- Every parse path needs a reference day and zone, so callers pass `today` ([ADR-011](011-relative-dates-count-from-saving.md)).
- Tests cover the DST gap and fold for Europe/Amsterdam in 2026 and a zone change on read.

## References

Commits `97913b0`, `841e6ab`, `46eb1f5`, `6246403`, `e15c249`, `0ee4ac4`.
