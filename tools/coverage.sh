#!/usr/bin/env bash
# Coverage floor. Runs the whole test suite with a coverage profile, prints
# each package's statement coverage and the total, and fails when the total
# drops below the floor in tools/coverage-floor. Raise the floor when
# coverage goes up; don't lower it to make a change pass. See
# docs/development/architecture.md#testing.
#
#   tools/coverage.sh [PROFILE]   PROFILE defaults to cover.out
set -euo pipefail

cd "$(dirname "$0")/.."

profile=${1:-cover.out}
floor=$(tr -d '[:space:]' < tools/coverage-floor)

go test -coverprofile="$profile" ./...
total=$(go tool cover -func="$profile" | awk '/^total:/ { sub("%", "", $NF); print $NF }')

if awk -v t="$total" -v f="$floor" 'BEGIN { exit !(t < f) }'; then
  echo "::error::Coverage is ${total}% of statements, below the floor of ${floor}% (tools/coverage-floor)."
  echo "Add tests for the new code. See docs/development/architecture.md#testing."
  exit 1
fi
echo "Coverage: ${total}% of statements (floor ${floor}%)."
