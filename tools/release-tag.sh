#!/usr/bin/env bash
# Release tags. Every commit on master is a release, tagged v<Version>, so
# `go install …/cmd/bh@latest` (which resolves to the newest tag) always
# installs what's on master. See docs/development/releasing.md.
#
#   tools/release-tag.sh check  [COMMIT]   fail if v<Version> already tags a different commit
#   tools/release-tag.sh create [COMMIT]   tag COMMIT as v<Version> and push the tag
#
# COMMIT defaults to HEAD. Both are safe to re-run: if v<Version> already
# points at COMMIT, there's nothing to do. `create` needs push access, and
# uses the git committer identity from the environment.
set -euo pipefail

cd "$(dirname "$0")/.."

mode=${1:-}
if [[ $mode != check && $mode != create ]]; then
  echo "usage: $0 check|create [COMMIT]" >&2
  exit 2
fi
commit=${2:-$(git rev-parse HEAD)}

version_file=internal/version/version.go
ver=$(sed -nE 's/^const Version = "([^"]+)"$/\1/p' "$version_file")
stage=$(sed -nE 's/^const Stage = "([^"]*)"$/\1/p' "$version_file")
if [[ ! $ver =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "::error::Couldn't read Version from $version_file (got '$ver')"
  exit 1
fi
tag="v$ver"

# The commit the tag points at on origin, if it exists. ls-remote lists an
# annotated tag twice; the peeled "^{}" line (the commit) comes last.
existing=$(git ls-remote origin "refs/tags/$tag" "refs/tags/$tag^{}" | tail -n1 | cut -f1)

case "$existing" in
  "")
    echo "$tag is a new release."
    ;;
  "$commit")
    echo "$tag already tags ${commit:0:7}; nothing to do."
    exit 0
    ;;
  *)
    echo "::error::$tag was already released on ${existing:0:7}. Every change to master is a release:" \
      "prepare it with bh changelog release, which the Prepare release workflow runs on the" \
      "development -> master pull request (docs/development/releasing.md)."
    exit 1
    ;;
esac

case "$mode" in
  check)
    ;;
  create)
    title=$(sed -nE "s/^## \[$ver\] — [0-9-]+ — (.+)$/\1/p" CHANGELOG.md | head -n1)
    if [[ -z $title ]]; then
      echo "::error::CHANGELOG.md has no '## [$ver] — date — title' entry"
      exit 1
    fi
    # A local tag of the same name (e.g. when run from a full clone) is
    # reused if it's the right commit, and never overwritten if it isn't.
    local_commit=$(git rev-parse -q --verify "refs/tags/$tag^{commit}" || true)
    if [[ -z $local_commit ]]; then
      git tag -a "$tag" "$commit" -m "bh $ver${stage:+ $stage}: $title" \
        -m "Release notes: https://github.com/ccn8-caleb/build-helpers/blob/$tag/CHANGELOG.md"
    elif [[ $local_commit != "$commit" ]]; then
      echo "::error::A local tag $tag points at ${local_commit:0:7}, not ${commit:0:7}. Delete it (git tag -d $tag) and re-run."
      exit 1
    fi
    git push origin "refs/tags/$tag"
    echo "Tagged ${commit:0:7} as $tag and pushed it."
    ;;
esac
