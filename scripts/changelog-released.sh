#!/usr/bin/env bash
# Print the released-only changelog (no Unreleased section) to stdout.
# While the newest version in CHANGELOG.md has no tag yet (release PR, or merged but not tagged),
# build as if it were tagged, with the date already committed.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
args=(--offline)
top="$(sed -n 's/^## \[\([0-9][0-9.]*\)\] - \(.*\)$/\1 \2/p' CHANGELOG.md | head -n1)"
if [[ -n "$top" ]]; then
  ver="v${top%% *}"
  date="${top#* }"
  if ! git rev-parse -q --verify "refs/tags/$ver" >/dev/null; then
    args+=(--tag "$ver")
  fi
fi
out="$(git cliff "${args[@]}" | awk '/^## \[Unreleased\]/{s=1;next} /^## \[/{s=0} !s')"
if [[ -n "${ver:-}" ]]; then
  out="$(sed "s/^## \[${ver#v}\] - .*/## [${ver#v}] - ${date}/" <<<"$out")"
fi
printf '%s\n\n\n' "$out"
