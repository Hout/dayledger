# ADR-029: An entry has one optional subject; the day text groups entries by it

## Status

Accepted

## Date

2027-01-01

## Context

Entries that belong together (a project, a person, a topic) end up spread over a day in time order, and over many days. Tags cannot group them: an entry with several tags would be in several groups, and a tag name cannot hold spaces.

## Decision

- Schema v7 adds a nullable `entries.subject`: one line, at most 100 characters, no control characters, not starting with `#`. `""` is stored as NULL. Todos have no subject of their own.
- The subject is written on the entry header in day text: `## HH:MM #ID Subject`, or `## HH:MM Subject` for a new entry. A header line with other text after the time, such as `#tag`, is still a damaged header. Removing the subject from the header removes it from the entry.
- A subject is stored with the spelling of the first entry that has it (`Store.subjectFor`), so `subject a` joins `Subject A`. Filters ignore case.
- `daySections` groups each day with `day.Group`: entries without a subject first, then each subject at its earliest entry, with time order inside a group. `DayText` and the text compared with `base` in `SaveDay` use the same order, so `dayledger day` and the browser page agree. Dates are never mixed.
- The merge treats the subject as a field of its own beside time and body (`pick`): a change on one side wins, different changes clash.
- The browser page draws a heading above each group (a CodeMirror block widget, never text). It regroups when a save or a sync brings the server's order, not while typing, and puts the cursor back in its entry if the entry moved (`locate` and `resolve` in `web/src/blocks.js`).
- CLI: `add --subject`, `entry edit --subject` (`''` removes), `list` and `search` with `--subject` and `--by-subject`, and `subjects`. `--json` entries have a `subject` field. The Markdown export appends ` - Subject` to an entry heading.
- Migration 6 adds the column and recreates the triggers of `entries` that list its columns: the change log one, and `undo_entries_*`. The migration to v6 now uses the v6 column list (`undoTablesV6`), so it no longer changes when a column is added.

## Alternatives Considered

### Group by `#tag`

- Rejected: several tags put an entry in several groups, and tag names have no spaces.

### `## Subject` headings above the entries in day text

- Rejected: `## Subject` is valid body text today, so stored entries could be read differently without new escaping; the heading would also have to be saved and merged.

### A subject table with IDs

- Rejected: renaming and merging subjects is not needed yet, and a text column keeps undo and the change log unchanged.

## Consequences

- A day with subjects does not read top to bottom by time; an entry typed at the bottom moves into its group when saved.
- Older versions of dayledger cannot open a migrated database; the automatic backup `backups/dayledger-pre-v7-*.db` restores one, but not entries written since.
- A later command to rename or merge subjects would have to rewrite `entries.subject` like `tag rename` does, with a backup.
- Subjects of entries removed by undo leave no trace; they are part of the row images.
