# ADR-028: Undo and redo restore the exact earlier journal

## Status

Accepted. Amends [ADR-005](005-soft-delete-and-append-only-history.md).

## Date

2027-01-01

## Context

A wrong save, status change or bulk operation could only be repaired by hand, and entry text has no history. Undo should put the whole journal back as it was, and remember what it took away so that it can be redone.

## Decision

- Schema v6 adds `actions`, `action_changes`, `action_recording` and `reserved_ids`. Triggers on `entries`, `entry_tags`, `todos`, `todo_tags` and `todo_events` store each changed row before and after, while `action_recording` names the action.
- One write transaction (`Store.write`) is one action. An action that changed nothing is dropped. The last `UndoKeep` (100) are kept, and a new action drops what could be redone.
- `undo` and `redo` put the row images back directly, in one transaction. Text is never parsed again, so closing and blocker lines cannot act twice.
- A row that no longer matches its image was changed outside dayledger: the whole step is refused.
- Rows that undo removes, todos and history events included, are physically deleted. This is the one exception to ADR-005. Their entry and todo IDs go to `reserved_ids` and are never given out again.
- Each step sets a new `change_meta.epoch`, so that every view reads everything again.
- The browser page has Undo and Redo buttons (`GET /api/v1/history`, `POST /api/v1/undo` and `/redo`). They send the ID of the action they showed, and `Store.Step` refuses if it is no longer next.
- Config, the trust list, backups, exports and unsaved editor text are not part of the journal state. The browser page keeps typed text; keeping text whose entry was removed adds it as a new entry (`day.AsNew`).

## Alternatives Considered

### Reverse operations that add history

- Rejected: the journal would not return to its earlier state, and todos added to an entry would need a soft delete of their own.

### A database copy per action

- Rejected: every write would copy the whole journal.

## Consequences

- An undone action leaves no trace in todo history once it can no longer be redone.
- The database, and its backups, hold up to 100 actions of earlier text.
- A new column on a logged table needs a migration that recreates the triggers and adds it to `undoTables`.
- Writes from outside dayledger are not recorded.
