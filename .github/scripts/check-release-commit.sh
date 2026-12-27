#!/usr/bin/env bash
# Stops a release unless the commit is on origin/main and CI passed on it there.
# The release workflow runs it on the tagged commit. By hand, after a git fetch:
#   .github/scripts/check-release-commit.sh [commit]   (default: HEAD)
set -euo pipefail

commit=$(git rev-parse --verify "${1:-HEAD}^{commit}")

if ! git merge-base --is-ancestor "$commit" origin/main; then
  echo "✗ $commit isn't on main · tag a commit on main" >&2
  exit 1
fi

passed=$(gh run list --workflow ci.yml --branch main --event push --commit "$commit" \
  --status success --json url --jq '.[].url')
if [ -z "$passed" ]; then
  echo "✗ CI hasn't passed on $commit · wait for it and re-run this job, or tag another commit" >&2
  exit 1
fi

echo "✓ $commit is on main and CI passed: $passed"
