# ADR-017: A trigger-fed change log, polled through `data_version`

## Status

Accepted

## Date

2026-12-30

## Context

`todos --watch` and `day --live` must notice changes made by other processes. SQLite has no cross-process push. `sqlite3_update_hook` sees only its own connection. File watchers are not portable, and file size and mtime do not reliably change on commit. Brokers (NATS, Redis, Postgres NOTIFY) need a daemon, and a short-lived CLI cannot hold a subscription anyway.

## Decision

- Schema v5 adds `change_log` (`seq` AUTOINCREMENT, `kind` entry/todo, `entity_id`, `op` insert/update, changed `fields`, `at`) and a one-row `change_meta` (`epoch`, `pruned_through`).
- The log is filled only by persistent triggers on `entries` and `todos`, so no writer can skip it, including a manual `sqlite3` shell.
- Triggers keep the last `ChangeLogKeep` (5000) rows and set `pruned_through`.
- Every backup gets a new `epoch`.
- A consumer keeps an `(epoch, seq)` cursor in memory and re-reads everything when `Store.Poll` reports `all`: a new epoch, a rewound `seq` or a cursor below `pruned_through`.
- `PRAGMA data_version` is only a wake-up hint. It can bump without a logical change.
- A database file replaced on disk is detected by file identity (`os.SameFile`), and the consumer reconnects.

## Alternatives Considered

### Message broker

- Rejected: needs a daemon, still needs a reconcile read, and adds nothing beyond latency.

### Watching the `-wal` or main file

- Rejected: unreliable signal, and no portable API.

### Event sourcing

- Rejected: overweight, and it conflicts with [ADR-007](007-todo-text-is-canonical.md).

## Consequences

- Views re-query instead of patching deltas. That is cheap at journal scale.
- A new column that views show needs a migration that recreates the trigger to include it.
- The journal must be on a local disk. A host-shared folder silently showed no changes in testing.

## References

Commits `2470b0b`, `847669b`. Research: `reports/SQLite event stream alternatives.md` (local, untracked).
