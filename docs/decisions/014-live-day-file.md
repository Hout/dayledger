# ADR-014: `day --live` keeps a file that follows outside changes

## Status

Superseded by [ADR-025](025-browser-page.md); `day --live` was removed, and with it this file.

## Date

2026-12-29 (outside changes added 2026-12-30)

## Context

In `day --live` the text stays open in an editor for hours, and every save is applied. Meanwhile other commands change todos, and the program may crash with unsaved text on disk. Editors such as VSCodium reload or warn on outside changes in their own ways, so the program cannot know which version a save started from unless the file says so.

## Decision

- The live file lives in `days/` (`0700`), with mode `0600`. It is removed only when its text is stored.
- Next to it, `.YYYY-MM-DD.base` (`0600`) holds, as JSON, the versions written to the file, so a leftover file is merged rather than applied over later changes.
- The file's first line, `<!-- journal rev N: keep this line -->`, names the version the editor's text started from. A save is merged from that version, never assumed to be from the newest. It is refused if the line is missing or unknown while several versions exist.
- Outside changes are written into the file only while the file on disk is fully stored, so unsaved typing is never overwritten. A save made while the file is being refreshed is kept.
- Saves merge by line and by todo field.

## Alternatives Considered

### Assume a save comes from the last written version

- Rejected: an editor that did not reload would overwrite outside changes.

### Lock the file

- Rejected: editors do not respect advisory locks.

## Consequences

- Editors need the documented handling of save conflicts (VSCodium: choose Overwrite after outside changes).
- Change detection uses the change log ([ADR-017](017-trigger-fed-change-log.md)).

## References

Commits `aa4a8a0`, `02e8003`, `adcb88b`, `93bd111`, `7f3885c`, `f2c9a03`. Its guide `docs/day-live.md` was removed with the command (see git history).
