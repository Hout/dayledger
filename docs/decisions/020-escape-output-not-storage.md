# ADR-020: Escape control, bidi and zero-width characters on output, never in storage

## Status

Accepted

## Date

2026-12-28

## Context

Entry text can contain terminal escape sequences, bidi overrides and zero-width characters, typed or pasted. Printing them raw lets text rewrite the terminal or disguise what it says. Cleaning on input would change what the user wrote.

## Decision

- Stored text is never modified.
- Human-readable output goes through `app.echo` in `internal/cli`, never `fmt.Print`. JSON goes through `app.emitJSON`.
- Control characters, DEL, and bidi and zero-width characters are escaped, except ZWNJ/ZWJ, which scripts need.
- `export` is cleaned only when writing to a terminal.
- Serializers and escaping live in `internal/views`.
- The one raw output is the fixed screen control sequences of `internal/watch` (`todos --watch`, terminal only). Todo text there still goes through `views.Clean`.

## Alternatives Considered

### Strip on input

- Rejected: loses data, and stored text is the user's.

## Consequences

- A review rule: no direct prints in `internal/cli`.
- Exports to a file are byte-exact.

## References

Commits `ff50075`, `37312df`, `c551352`, `5a1f11c`.
