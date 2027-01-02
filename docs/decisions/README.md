# Architecture decision records

These ADRs describe the Go code base, reconstructed from git history on 2026-12-31. Commit SHAs in them refer to the pre-squash history (see [ADR-027](027-single-trunk-and-history-archive.md)), which is not in this repository. Decisions specific to the Python tooling (ruff, ty, uv, pip setup) are left out. The web page, its API and `demo` were not ported ([ADR-022](022-rewrite-in-go.md)) and have no ADRs.

Do not edit an accepted ADR's decision. Write a new ADR that supersedes it, and set the old one's status to `Superseded by ADR-NNN`.

| ADR                                                 | Decision                                                      |
| --------------------------------------------------- | ------------------------------------------------------------- |
| [001](001-local-first-sqlite-journal.md)            | One local SQLite file per journal, in `./data`                |
| [002](002-one-connection-immediate-transactions.md) | One connection per command, `BEGIN IMMEDIATE` for every write |
| [003](003-canonical-storage-and-time-zones.md)      | Canonical UTC/ISO storage; format only at the boundary        |
| [004](004-schema-migrations-with-backup.md)         | Versioned migrations, each preceded by a backup               |
| [005](005-soft-delete-and-append-only-history.md)   | Soft-delete entries; append-only todo history                 |
| [006](006-todo-id-format.md)                        | Todo IDs `YYMMDD-N`, entry IDs `#N`                           |
| [007](007-todo-text-is-canonical.md)                | `todos.text` is canonical; entry body is a snapshot           |
| [008](008-status-lines-act-once.md)                 | Closing lines act once; closing writes an entry               |
| [009](009-blocked-as-reason.md)                     | Blocked is a nullable reason on an open todo                  |
| [010](010-planned-day-and-working-days.md)          | Planned day separate from due date; working days              |
| [011](011-relative-dates-count-from-saving.md)      | Relative dates count from the day of saving                   |
| [012](012-yearless-dates-nearest-occurrence.md)     | A date without a year means the nearest occurrence            |
| [013](013-day-as-one-text.md)                       | Edit a whole day as one text, saved in one transaction        |
| [014](014-live-day-file.md)                         | `day --live` file that follows outside changes (superseded)   |
| [015](015-todo-field-tokens-in-text.md)             | Todo fields as trailing tokens in editor text only            |
| [016](016-tags-and-single-filter.md)                | Tags from text; one filter; rename rewrites text              |
| [017](017-trigger-fed-change-log.md)                | Trigger-fed change log, polled through `data_version`         |
| [018](018-trust-discovered-journals.md)             | Use a discovered journal only when trusted and owned          |
| [019](019-private-files-and-safe-backups.md)        | Private file modes; backups via a private temp directory      |
| [020](020-escape-output-not-storage.md)             | Escape dangerous characters on output, never in storage       |
| [021](021-error-kinds-and-exit-codes.md)            | Typed expected failures with fixed exit codes                 |
| [022](022-rewrite-in-go.md)                         | Rewrite in Go as one self-contained binary                    |
| [023](023-snapshot-and-recorded-tests.md)           | Snapshot tests, pinned clock, 90% coverage gate               |
| [024](024-secret-scanning.md)                       | Secret scanning with gitleaks in pre-commit and CI            |
| [025](025-browser-page.md)                          | Edit the day in a browser page served on this machine         |
| [026](026-generate-changelog-from-git.md)           | One generated CHANGELOG.md from tags and commit subjects      |
| [027](027-single-trunk-and-history-archive.md)      | One trunk; pre-squash history kept in a separate archive      |
| [028](028-undo-and-redo.md)                         | Undo and redo restore the exact earlier journal               |
| [029](029-entry-subjects.md)                        | An entry has one optional subject; day text groups by it      |
