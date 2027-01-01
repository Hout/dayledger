# ADR-022: Rewrite in Go as one self-contained binary

## Status

Accepted

## Date

2026-12-31

## Context

The first version was written in Python. Installing it needed a matching interpreter and an environment on every machine. The goal was a program that can be copied and run as-is on different operating systems. Existing journals, configs and trust lists had to keep working unchanged.

## Decision

- Port dayledger to Go. `go build` produces one binary, `bin/dayledger`.
- Use `modernc.org/sqlite`, a pure-Go SQLite with no cgo, so the binary needs no system SQLite or C toolchain.
- Other dependencies: `spf13/cobra`, `BurntSushi/toml`, `x/text`, `x/term`. New dependencies need the owner's approval.
- Where stored data and journals depend on Python behaviour, reproduce it in dedicated packages instead of changing the data: `internal/pytext` (strings), `internal/strftime` (strftime directives in the C locale), `internal/difflib` (merge and conflict diffs) and `internal/pathy` (pathlib path handling).
- Port in stages (pure logic, storage, CLI), each checked against results recorded from the Python version, then cut over.
- Do not port the web page, its JSON API (`serve`) or `demo`. They remain at tag `legacy-python`.

## Alternatives Considered

### Keep Python

- Rejected: needs an interpreter and environment on every machine, which a single binary avoids.

## Consequences

- Journals, config and trust list carry over unchanged. Stricter parsing changes a few behaviours (documented in README, "Changes from the Python version").
- The Python-compatibility packages must stay as long as existing data depends on them. Fixed internal dates use Go's `time` package; `strftime` remains for formats the user configures.
- Linux and macOS are tested. Windows is untested, and the owner check and file modes do not apply there.

## References

Commits `be1f2eb`, `a36a371`, `b26697c`, `b6dcb41`, `ad390d1`, `ad2795f`, `0a4abca`, `508f17c`. Tag `legacy-python`.
