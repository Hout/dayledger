#!/usr/bin/env bash
# Print the released-only changelog (no Unreleased section) to stdout.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
git cliff --offline | awk '/^## \[Unreleased\]/{s=1;next} /^## \[/{s=0} !s'
