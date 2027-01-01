# ADR-007: `todos.text` is canonical; the entry body is a rendered snapshot

## Status

Accepted

## Date

2026-12-28

## Context

A todo appears in two places: as a row in `todos`, and as a `TODO[id]: …` line inside its entry's body. Both can be edited (`todo edit --text`, `entry edit`, `day`). If both were treated as truth, the todo state would depend on which edit came last, and re-parsing old bodies could resurrect or cancel todos.

## Decision

- `todos.text` is the source of truth. `entries.body` holds an annotated snapshot that is regenerated from `todos` on `entry edit` and `todo edit --text`. It is never re-parsed as the source of todo state.
- An editor edit (`EditorBase` set) is a change request against the snapshot the editor started from (`Store.applyTodoLines`):
  - a new `TODO:` line creates a todo;
  - a changed `TODO[id]:` line updates that todo;
  - a line may disappear only if a closing line names its ID. A missing line never cancels or deletes.
- An editor save is refused when the entry changed in the meantime, and the editor text is kept.
- Todo text is a single line.

## Alternatives Considered

### Parse the body on every read

- Rejected: a typo in old prose would change todo state, and stored history would no longer explain the state.

### Event sourcing

- Rejected as too heavy for a personal journal.

## Consequences

- The editor shows todos in place, but deleting a line is not a way to cancel a todo.
- Conflicts are visible (refused saves with a diff) rather than silently resolved.

## References

Commits `198f329`, `4a4a909`, `c46c3d9`, `3a2072e`, `996ac36`, `9d37af7`.
