### Added

- **`bh tf coverage [ROOT...]` measures Terraform test coverage**, which Terraform has no tool
  for: every directory with `.tf` files needs tests, and every variable `validation` rule needs a
  test run that triggers it (`expect_failures`). Each directory is one line with its counts, gaps
  are listed under it, and any gap fails the command. It reads files only, so it needs no
  terraform or network.

### Changed

- **Installing `bh` needs Go 1.26 or newer** (was 1.22). 1.26 is the oldest Go release that still
  gets security fixes, and the fix for an infinite loop in `golang.org/x/text` (GO-2026-5970), which
  `bh tf coverage` reaches through the HCL parser, needs Go 1.25 or newer. Releases are built with a
  patched toolchain as a result.
