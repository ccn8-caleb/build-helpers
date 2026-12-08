### Added

- **`bh changelog tag [COMMIT]`** tags a release `v<version>` (or `<--tag-prefix>v<version>`),
  annotated with its changelog title, and pushes the tag; `--check` is the version gate, failing
  when the version is already released on another commit. It replaces build-helpers' own
  `tools/release-tag.sh`.
- **`--units GLOB` on `check`, `release` and `tag`** releases modules one by one: every matching
  directory with a `VERSION` file has its own version, `CHANGELOG.md`, `changes/` and tags
  (`modules/aws/eks/v0.1.3`). A pull request needs a change file in each unit it changes, and a
  release bumps and tags only the units that changed.

### Changed

- **`bh changelog release` reads plain `VERSION` files** (only `x.y.z`), takes `--tag-prefix`, and
  creates the entry for an unreleased version that has none yet, such as a first release.
