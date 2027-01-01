# ADR-024: Scan for secrets in pre-commit and CI with gitleaks

## Status

Accepted

## Date

2026-12-31

## Context

The repository is public. A credential committed once stays in history even after it is removed.

## Decision

- `gitleaks` is pinned in `mise.toml`, with an allowlist in `.gitleaks.toml`.
- `mise run secrets:staged` runs as a prek pre-commit hook (`prek install` once per clone).
- `mise run secrets` scans the full git history. CI runs it as a separate job with full history.

## Alternatives Considered

### CI only

- Rejected: by then the secret is already in a commit.

## Consequences

- Each clone must run `prek install` to get the hook.
- False positives go into `.gitleaks.toml`.

## References

Commit `319e3ce`.
