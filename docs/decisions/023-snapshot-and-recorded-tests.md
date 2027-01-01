# ADR-023: Snapshot tests, recorded expectations, a pinned clock and a 90% coverage gate

## Status

Accepted

## Date

2026-12-31 (coverage gate since 2026-12-28)

## Context

dayledger's behaviour depends on dates, zones and the current day. Tests that read the real clock failed on some days or in CI runners set to UTC. The Go port had to match the Python version exactly. A side-by-side parity harness did that during the port, but needs both implementations.

## Decision

- `internal/snapshot` runs commands against the built program and compares output, database rows and file modes with `testdata/`. After an intended change: `go test ./internal/snapshot -update`, then review the diff.
- The snapshots were recorded from the code that passed the parity harness, which they replaced.
- `internal/*/testdata/*.json` holds expected results recorded from the Python version. They are edited by hand when behaviour changes on purpose.
- The clock is read only through `internal/clock`. The `snapshot` build tag fixes it from `DAYLEDGER_NOW`. Tests use `t.TempDir()`, `--dir`/`--config`/`--at`, and `t.Setenv` for `XDG_STATE_HOME` and `TZ`.
- `mise run check` runs gofmt, vet, golangci-lint, Prettier, and the tests with a 90% statement coverage gate. CI runs it.

## Alternatives Considered

### Keep the parity harness

- Rejected after cutover: it required the Python code, which was removed.

## Consequences

- Behaviour changes show up as reviewable diffs in `testdata/`.
- Tests that depend on the system's zone history (such as Amsterdam before 1970) are avoided, because tzdata differs between macOS and Ubuntu.

## References

Commits `5c50f2b`, `cab76a7`, `b35a861`, `f4ccd87`, `a36a371`, `46f18c2`, `47d0970`.
