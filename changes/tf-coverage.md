### Added

- **`bh tf coverage [ROOT...]` measures Terraform test coverage**, which Terraform has no tool
  for: every directory with `.tf` files needs tests, and every variable `validation` rule needs a
  test run that triggers it (`expect_failures`). Each directory is one line with its counts, gaps
  are listed under it, and any gap fails the command. It reads files only, so it needs no
  terraform or network.
