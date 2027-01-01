# ADR-029: An entry has one optional subject; the day text groups entries by it

## Status

Accepted

## Date

2027-01-01

## Context

Entries that belong together (a project, a person, a topic) end up spread over a day in time order, and over many days. Tags cannot group them: an entry with several tags would be in several groups, and a tag name cannot hold spaces.

## Decision

- Schema v7 adds a nullable `entries.subject`: one line, at most 100 characters, no control characters, not starting with `#`. `""` is stored as NULL. Todos have no subject of their own.
- In day text a subject is a `## Subject` heading, and the entries of the group have `### HH:MM #ID` headers, as in Markdown nesting under the `# date` heading. A `## HH:MM #ID` entry ends the group and has no subject; a `###` entry with no heading above it is stored without one. Text after the time on a header, such as `## 09:15 Garage`, is a damaged header. A subject cannot start with `#` or a time, or its heading would read as an entry header. A body line starting `## ` is written with a `\` before it, like a line that looks like a header. Renaming a heading changes the subject of its entries on that day only; a heading without entries is dropped on save.
- A subject is stored with the spelling of the first entry that has it (`Store.subjectFor`), so `subject a` joins `Subject A`. Filters ignore case.
- `daySections` groups each day with `day.Group`: entries without a subject first, then each subject at its earliest entry, with time order inside a group. `DayText` and the text compared with `base` in `SaveDay` use the same order, so `dayledger day` and the browser page agree. Dates are never mixed.
- The merge treats the subject as a field of its own beside time and body (`pick`): a change on one side wins, different changes clash.
- The browser page shows the headings as text, only styled. It regroups when a save or a sync brings the server's order, not while typing, and puts the cursor back in its entry if the entry moved (`locate` and `resolve` in `web/src/blocks.js`).
- CLI: `add --subject`, `entry edit --subject` (`''` removes), `list` and `search` with `--subject` and `--by-subject`, and `subjects`. `--json` entries have a `subject` field. The Markdown export appends ` - Subject` to an entry heading.
- Migration 6 adds the column and recreates the triggers of `entries` that list its columns: the change log one, and `undo_entries_*`. The migration to v6 now uses the v6 column list (`undoTablesV6`), so it no longer changes when a column is added.

## Alternatives Considered

### Group by `#tag`

- Rejected: several tags put an entry in several groups, and tag names have no spaces.

### The subject on the entry header (`## HH:MM #ID Subject`)

- Tried first and dropped: the page had to draw headings beside the text, which broke cursor movement and clicks, and the day text was not plain Markdown.

### A subject table with IDs

- Rejected: renaming and merging subjects is not needed yet, and a text column keeps undo and the change log unchanged.

## Consequences

- A day with subjects does not read top to bottom by time; an entry typed at the bottom moves into its group when saved.
- Older versions of dayledger cannot open a migrated database; the automatic backup `backups/dayledger-pre-v7-*.db` restores one, but not entries written since.
- A later command to rename or merge subjects would have to rewrite `entries.subject` like `tag rename` does, with a backup.
- Subjects of entries removed by undo leave no trace; they are part of the row images.
