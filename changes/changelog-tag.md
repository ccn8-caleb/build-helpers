### Added

- **`bh changelog tag [COMMIT]`** tags a release `v<version>`, annotated with its changelog title,
  and pushes the tag; `--check` is the version gate, failing when the version is already released
  on another commit. It replaces build-helpers' own `tools/release-tag.sh`, so other repositories
  can tag their releases the same way.

### Changed

- **`bh changelog release` reads plain `VERSION` files** (only `x.y.z`), for repositories with no
  Go or JavaScript code to hold the version, and creates the entry for an unreleased version that
  has none yet, such as a first release.
