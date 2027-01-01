# ADR-004: Versioned migrations, each preceded by a backup

## Status

Accepted

## Date

2026-12-28

## Context

The schema grew from v1 to v5 (soft delete, planned day, blockers, change log). Users keep journals for years, and a failed or buggy migration must not cost data. Older binaries must not write to a schema they do not understand.

## Decision

- `PRAGMA user_version` holds the schema version (`SchemaVersion = 5` in `internal/store/schema.go`).
- The schema changes only through a migration, run inside the `BEGIN IMMEDIATE` upgrade transaction.
- Before migrating, a backup is written to `backups/dayledger-pre-vN-<stamp>.db` under the write lock. If the backup fails, the migration does not run.
- A database with a version above the supported one fails hard and asks the user to upgrade dayledger.
- Constraints are explicit: foreign keys, `NOT NULL`, `CHECK`.

## Alternatives Considered

### Migrate without a backup

- Rejected: a migration that rebuilds a table is the riskiest write the program does.

### Ignore a newer version

- Rejected: an older binary would write rows that break newer invariants.

## Consequences

- Every migration leaves a backup file. Users clean them up themselves.
- A new column that views show also needs the change-log trigger recreated ([ADR-017](017-trigger-fed-change-log.md)).
- Tests cover a version mismatch and every migration step, including v1→v2.

## References

Commits `9000b50` (backup before migrating), `6a5fd1e`, `0dfb35c`, `847669b`.
