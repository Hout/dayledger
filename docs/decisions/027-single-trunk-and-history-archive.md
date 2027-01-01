# ADR-027: One trunk; pre-squash history kept in a separate archive

## Status

Accepted

## Date

2027-01-01

## Context

The repository had 187 commits, several long-lived branches and a remote that no longer exists. The history is noisy (renames, a language rewrite) and 26 documents quote its SHAs. The project has one developer.

## Decision

- The current tree is squashed into one creation commit on `main`. `legacy-python` becomes a parentless snapshot commit of the last Python version.
- `main` is the only long-lived branch and always passes `mise run check`. Every change goes through a short-lived `feat/*` or `fix/*` branch and a pull request, because the `protect-main` ruleset (`.github/rulesets/`) requires one with passing `check` and `secrets` jobs. Merge with rebase or squash so history stays linear, then delete the branch.
- Releases are `vX.Y.Z` tags on `main` made by `mise run release`. A `release/0.x` branch is cut from a tag only when an old version needs a patch.
- Once pushed, `main` and tags are never rewritten; the `protect-main` and `protect-tags` rulesets forbid deleting or force-pushing them, and moving or deleting a tag.
- The old history is kept in a bare mirror (`dayledger-history.git`) and a git bundle outside this repository. SHAs quoted in the ADRs refer to it: `git -C <archive> show <sha>`.

## Alternatives Considered

### Keep the full history

- Rejected: noise, and commit subjects feed the changelog.

### Keep an `archive/*` branch or tag in this repository

- Rejected: one `git push --all` or `--tags` would publish it.

### git-flow with `develop`

- Rejected: extra merges with no benefit for one developer.

## Consequences

- `blame` and `bisect` stop at the creation commit; the archive answers older questions.
- Quoted SHAs do not resolve in this repository.

## References

ADR-022, ADR-026, `AGENTS.md`.
