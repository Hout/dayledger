# ADR-005: Soft-delete entries; keep todo history append-only

## Status

Accepted. Amended by [ADR-028](028-undo-and-redo.md): undo removes the rows of the action it reverts.

## Date

2026-12-28

## Context

Todos are created from entries, and each todo has a timestamped history in `todo_events`. If deleting an entry physically removed it, the todos and their history would go with it, and an accidental delete could not be undone.

## Decision

- Deleting an entry sets `entries.deleted_at` (schema v2). Entries are never physically deleted.
- Every read path filters `deleted_at IS NULL`, including todos and tag counts. The only exceptions are `entry deleted`, `entry restore` and `tag rename`.
- `todo_events` references `todos` with `ON DELETE RESTRICT` and is append-only. Todos and events are never deleted.

## Alternatives Considered

### Hard delete with cascade

- Rejected: it loses history and cannot be undone.

### Hard delete into an archive table

- Rejected: two copies of the schema to keep in step, and foreign keys get complicated.

## Consequences

- `entry restore` brings back an entry with its todos.
- Every new query must remember the `deleted_at` filter. This is a review point.
- The database only grows. At journal scale that does not matter.

## References

Commits `97913b0`, `b4a4a99`.
