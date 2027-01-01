# ADR-018: Use a discovered journal only when trusted and owned

## Status

Accepted

## Date

2026-12-28

## Context

The journal is found in the current directory ([ADR-001](001-local-first-sqlite-journal.md)). A cloned repository or unpacked archive could ship a `data/` with a crafted `config.toml` (an editor command, for example) or a database that collects the user's notes.

## Decision

- A discovered journal that already exists must be on the trust list before its config or database is read.
- It must be owned by the current user. Ownership is checked again after creation.
- New journals are recorded on the list before they are created.
- `dayledger trust` adds the current journal and refuses one owned by another user.
- `--dir` and `DAYLEDGER_DIR` skip the check: naming a path is consent.
- The list is `$XDG_STATE_HOME/dayledger/trusted` (default `~/.local/state`). Trust is per path.

## Alternatives Considered

### Trust every journal found

- Rejected: anyone can plant a `data/` folder.

### Prompt on first use

- Rejected: does not work in scripts. An explicit command is clearer.

## Consequences

- Journals from earlier versions need `dayledger trust` once.
- Replacing a trusted folder with other content is not detected. Users remove its line.
- Tests isolate the list through `XDG_STATE_HOME`.
- The owner check does not apply on Windows.

## References

Commits `d903c30`, `fefa651`, `05bccec`.
