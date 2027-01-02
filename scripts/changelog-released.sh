#!/usr/bin/env bash
# Print the released-only changelog (no Unreleased section) to stdout.
# On a release commit whose tag does not exist yet (release PR), build as if it were tagged.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
args=(--offline)
if [[ "$(git log -1 --format=%s)" =~ ^Release\ (v[0-9]+\.[0-9]+\.[0-9]+)$ ]] \
  && ! git rev-parse -q --verify "refs/tags/${BASH_REMATCH[1]}" >/dev/null; then
  args+=(--tag "${BASH_REMATCH[1]}")
fi
git cliff "${args[@]}" | awk '/^## \[Unreleased\]/{s=1;next} /^## \[/{s=0} !s'
