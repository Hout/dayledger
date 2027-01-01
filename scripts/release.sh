#!/usr/bin/env bash
# VERSION=v0.4.0 mise run release
# Regenerates CHANGELOG.md with the new version, commits it and tags it. Local only; never pushes.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

version="${VERSION:-}"
[[ "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "VERSION must look like v1.2.3" >&2; exit 1; }
[[ -z "$(git status --porcelain)" ]] || { echo "working tree not clean" >&2; exit 1; }
[[ "$(git branch --show-current)" == "main" ]] || { echo "not on main" >&2; exit 1; }
! git rev-parse -q --verify "refs/tags/$version" >/dev/null || { echo "tag $version exists" >&2; exit 1; }

mise run check
git cliff --offline --tag "$version" -o CHANGELOG.md
git --no-pager diff -- CHANGELOG.md

read -r -p "Commit and tag $version? [y/N] " answer
[[ "$answer" == "y" ]] || { git checkout -- CHANGELOG.md; echo "aborted"; exit 1; }

# --no-verify: the check just ran, and a changelog hook would fail before the tag exists.
git add CHANGELOG.md
git commit --no-verify -m "Release $version"
git tag -a "$version" -m "Release $version"
echo "Created $version locally. Push commit and tag yourself when ready."
