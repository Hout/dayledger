# ADR-006: Todo IDs `YYMMDD-N`, entry IDs `#N`

## Status

Accepted

## Date

2026-12-28

## Context

Users type todo IDs by hand in text (`DONE[261228-1]`, `BLOCKED[…]`) and on the command line. The IDs must be short, stable, readable and unique without a central counter that the user has to look up.

## Decision

- Entries use the stable integer `entries.id`, shown as `#N`, never reused.
- Todos use `^\d{6}-[1-9]\d*$`. `YYMMDD` comes from the entry's canonical `local_date`; `N` is `MAX(existing ordinals for that date) + 1`. Gaps are never filled.
- Lookup: an exact match wins, and a prefix match is accepted only when it is unique.
- An explicit `TODO[<id>]:` must match the entry's date prefix and be unique, and it reserves its ordinal. An explicit `N` is at most 999999. Stored ordinals over 9 digits are ignored when allocating.
- An entry's local date cannot change while it has todos.
- IDs match ASCII digits only. Lines with other digits are plain text.

## Alternatives Considered

### Global integer IDs for todos

- Rejected: they say nothing about when the todo was made, and they grow long.

### Gap-filling ordinals

- Rejected: a deleted or cancelled ID could come back with another meaning in old text.

## Consequences

- An ID tells the day a todo was written.
- Moving an entry with todos to another date is refused.
- Tests cover ID collisions and ambiguous prefixes.

## References

Commits `97913b0`, `2b94131`, `71365f6`.
