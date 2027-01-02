# ADR-008: Closing lines in text act once; closing writes an entry

## Status

Accepted

## Date

2026-12-28 (`DONE` entry added 2026-12-30, todo text in it, `CANCELLED` entry and no setting 2027-01-01)

## Context

Users close todos while writing, often days after the todo was created and in a different entry. If a closing line were applied on every save of the entry, editing an old entry would re-close a todo that was reopened since.

## Decision

- `DONE[id]` (alias `CLOSE`) and `CANCELLED[id]` (alias `CANCEL`) lines, with an exact ID, close that todo.
- They act once: when the entry is added, or when an edit adds a status and ID that the stored body does not have.
- The status change runs in the same transaction as the entry write.
- Completing or cancelling a todo through `Store.EditTodo` (for example `todo edit --status done`) writes a `DONE[id]` or `CANCELLED[id]` entry in the same transaction, always. The entry carries the note, or without one the todo text, as `DONE[id]: text`. Closing lines go through `applyTodoEdit`, so they never write a second entry.

## Alternatives Considered

### Re-apply status lines on every save

- Rejected: old text would override newer state ([ADR-007](007-todo-text-is-canonical.md)).

### Close only through the CLI

- Rejected: closing from the text being written is the main workflow.

## Consequences

- The journal records when and where a todo was closed, whichever way it was closed.
- Reopening a todo is not undone by old closing lines.
- The todo text in such an entry is a copy from the closing time and is not re-rendered. Where such a line acts again (moved to another entry), the text is added to the history as a note.

## References

Commits `1bffbee`, `148395b`, `98819b1`, `89ac5c7`, `0340fd5`.
