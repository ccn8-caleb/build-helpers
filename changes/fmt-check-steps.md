### Changed

- **`bh tf fmt-check` prints one line when it passes** (`==> infra: ok`) instead of echoing the
  `terraform fmt` command, like `validate-all` and `test-all`. A failure still shows terraform's
  diff, indented under `==> infra: FAILED`, and the fix. `-v` (`--verbose`) streams the output.
