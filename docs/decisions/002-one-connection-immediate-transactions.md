# ADR-002: One connection per command, `BEGIN IMMEDIATE` for every write

## Status

Accepted

## Date

2026-12-28

## Context

Several dayledger processes can run at once on one journal: a CLI `add`, a `day --live` session and `todos --watch`. Todo IDs are allocated from `MAX(ordinal) + 1`, so two writers that read before they write could allocate the same ID. A deferred SQLite transaction that upgrades from read to write can fail with `SQLITE_BUSY` without waiting for the busy timeout.

## Decision

- Each CLI command opens one SQLite connection (`SetMaxOpenConns(1)` in `internal/store/store.go`).
- Every write runs in `BEGIN IMMEDIATE`, so it takes the write lock before it reads. This covers `add`, `todo edit`, `todo postpone`, `plan --apply`, `entry edit`, `entry delete`, `entry restore`, `tag rename` and `day` saves.
- `PRAGMA busy_timeout = 5000`, `PRAGMA foreign_keys = ON`, WAL journal mode.
- ID allocation and inserts happen in the same transaction, as do the status changes from closing and blocker lines.
- `Store.transaction` checks the schema version again under the write lock.
- A locked database is recognised by SQLite's result code, not by the word "locked" in the message.

## Alternatives Considered

### Deferred transactions with retry

- Rejected: retry logic would sit in every writer, and a read-then-write upgrade can still fail.

### A long-running server process that owns the database

- Rejected: needs a daemon, which the local-first design avoids ([ADR-001](001-local-first-sqlite-journal.md)).

## Consequences

- Concurrent writers queue for up to 5 s and then fail with exit code 3.
- Tests cover parallel subprocess adds and the busy timeout.
- A process that holds a write transaction must not open a second connection to write. `backupBeforeMigration` uses a second connection only to read.

## References

Commits `97913b0`, `6a5fd1e` (schema check under the lock), `0178f4d` (result-code detection).
