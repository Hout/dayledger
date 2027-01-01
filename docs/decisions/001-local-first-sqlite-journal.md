# ADR-001: One local SQLite file per journal, in `./data`

## Status

Accepted

## Date

2026-12-28 (location changed 2026-12-30)

## Context

dayledger is a personal journal with todos. It must work without accounts, a hosted service or a running daemon, and the data must stay on the user's disk. Entries, tags, todos and todo history are relational (todos belong to entries, events belong to todos) and need transactions.

## Decision

Store everything in one SQLite database, `dayledger.db`, inside a journal directory. Config (`config.toml`), backups (`backups/`) and `--live` day files (`days/`) live in the same directory.

The journal directory is `data/` in the current working directory. Parent folders are not searched. `--dir PATH` or `DAYLEDGER_DIR` names the directory explicitly.

## Alternatives Considered

### Walk up from the current directory to the git root (previous behaviour)

- Used `.dayledger/`, found in the current directory or an ancestor up to the git root, never above home.
- Replaced on 2026-12-30: the journal now sits in a visible `data/` folder next to where the command runs. A `.dayledger/` from before is ignored until renamed and trusted.

### Several files (plain Markdown per day)

- Not chosen. Cross-entity rules (ID allocation, history, soft delete) need transactions and constraints that a set of text files cannot give.

## Consequences

- One file to back up and restore. `export` writes Markdown, but only one way.
- The journal must live on a local disk: SQLite WAL does not work over network file systems.
- A journal found in the current directory may come from a cloned repository, so it needs a trust check ([ADR-018](018-trust-discovered-journals.md)).

## References

Commits `97913b0`, `fcc7627`.
