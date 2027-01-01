# ADR-021: Typed expected failures with fixed exit codes

## Status

Accepted

## Date

2026-12-28

## Context

Scripts call dayledger and need to tell bad input from a missing record or a database problem. Expected failures printed as stack traces looked like bugs.

## Decision

- `internal/errs` defines kinds: `Input`, `NotFound`, `Ambiguous` and `Database`.
- Exit codes: `1` for input or config errors, `2` for not found or ambiguous, `3` for database errors (lock, corruption, schema version).
- Expected failures print one message, never a trace.
- Rejected inputs:
  - an empty body;
  - conflicting text sources (argument, `--text`, `--editor`). Stdin is read only when none is given;
  - invalid config directives;
  - a missing IANA zone;
  - a nonexistent local time;
  - non-UTF-8 or NUL text;
  - a `--config` path that does not exist.
- Unknown config keys warn.
- Options are named as typed. Output that cannot be written, or a closed pipe, exits 1. Ctrl-C at a yes/no question counts as "no".
- Editor text is kept when a save fails.

## Consequences

- Error messages are part of the interface and are covered by snapshot tests ([ADR-023](023-snapshot-and-recorded-tests.md)).

## References

Commits `e0fe34c`, `cfad1f8`, `8c86367`, `4f75ae4`, `8a54211`, `21bdf7d`, `a4503a8`, `1894d91`, `80b8720`.
