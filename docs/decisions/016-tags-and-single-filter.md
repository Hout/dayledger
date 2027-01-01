# ADR-016: Tags extracted from text; one filter for all reads; rename rewrites text

## Status

Accepted

## Date

2026-12-28

## Context

Tags are written inline as `#hashtags`. `list`, `search` and `todos` each grew their own filters, which disagreed on how text and tags combine. Renaming a tag cannot work on the tag tables alone, since text is the origin of tags and re-extracting it would bring the old name back.

## Decision

- Tags match `(?<!\w)#([\w-]+)`, are lowercased and deduped per entity, and are stored in `entry_tags` and `todo_tags`.
- All text and tag filtering goes through `store.Match`:
  - conditions AND together, and several tags require all of them;
  - `untagged` rejects included tags;
  - todos match on their own line's tags;
  - filter names are lowercased but not validated, so every stored tag stays filterable.
- `tag rename` is the one operation that rewrites `#tags` inside stored text (bodies and `todos.text`, soft-deleted included), after an automatic backup. Past events are never rewritten. A rename that would add or remove another tag is refused. `--merge` joins into an existing tag.
- Search ignores case beyond ASCII.

## Alternatives Considered

### Tag aliases instead of rewriting

- Rejected: the stored text would keep showing the old name.

## Consequences

- One place defines filtering semantics.
- A merge cannot be undone by renaming back, hence the backup.

## References

Commits `97913b0`, `5125208`, `4388293`, `3fb0270`.
