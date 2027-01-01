# ADR-009: Blocked is a nullable reason on an open todo

## Status

Accepted

## Date

2026-12-30

## Context

Users needed to mark a todo as stuck ("waiting for the signing cert from ops") from today's text, and to see which todos are blocked and since when. A `#blocked` tag in prose became an entry tag, did not reach the todo, and nothing ever removed it.

## Decision

- Schema v4 adds `todos.blocked TEXT CHECK (blocked IS NULL OR status = 'open')`, which holds the reason.
- Text lines `BLOCKED[id]: reason` and `UNBLOCKED[id]` set and clear it. Closing a todo clears it.
- The lines act once, like closing lines, but are compared by line and count (`newBlockers`), so block, unblock and block again works in one entry over successive edits. Two new status lines for one todo in one save are refused.
- A reworded `BLOCKED` line updates the reason only while its old reason is still current.
- Every change writes a `blocked` or `unblocked` event. The block's start date is read from these events.
- `todo show` lists the creating entry and every entry and todo that mentions the ID.

## Alternatives Considered

### A `blocked` status

- Rejected: the `todos` table would have to be rebuilt, and every filter on `'open'` reviewed. A blocked todo can still be completed.

### A magic `#blocked` tag

- Rejected: copying the tag onto the todo would rewrite user text and cause conflicts in open editors.

### A `blocked:` token on the `TODO` line

- Rejected: a stale `TODO` line elsewhere in the same `day` save, without the token, would clear the block again.

### Todo-to-todo dependency links

- Deferred: they cannot express external blockers such as people or events, and need a link table and merge rules.

## Consequences

- `todos --blocked` lists blocked todos.
- Old entries were not backfilled.
- Completing a follow-up todo does not unblock; only `UNBLOCKED` or closing does.

## References

Commits `76f4ab4`, `0dfb35c`, `1d919c1`. Research: `reports/Linking blockers to journal todos.md` (local, untracked).
