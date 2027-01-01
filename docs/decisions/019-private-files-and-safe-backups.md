# ADR-019: Private file modes and backups written through a private temp directory

## Status

Accepted

## Date

2026-12-28

## Context

A journal holds personal notes. With a default umask, new files are world-readable. A backup target given on the command line could be a symlink to another file, or SQLite could open an existing target and leave it with its old permissions. A journal inside a git repository is easily committed by accident.

## Decision

- New journal and backup directories are `0700`, and new databases and backups `0600`.
- Modes of existing files and directories are never changed.
- A backup is written in a private temp directory and renamed into place, so `--force` yields a new `0600` file. SQLite never opens the target path.
- Only a newly created journal directory gets a `.gitignore` containing `*`.

## Alternatives Considered

### `chmod` existing journals

- Rejected: changing the modes of files the user set up is surprising. The README documents the commands instead.

## Consequences

- Journals made by earlier versions keep their old modes until the user tightens them.
- These modes do not apply on Windows.

## References

Commits `3ee0aee`, `3ad7c41`, `e868779`.
