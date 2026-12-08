### Changed

- **`bh tf validate-all`, `bh tf test-all` and `bh k8s validate` print a line per directory.** A
  passing directory is `==> modules/aws/eks: ok (3 passed)` instead of all of terraform's or
  kubeconform's output; a failing one still shows its full output, indented under
  `==> ...: FAILED`. `-v` (`--verbose`) prints everything as it happens, as before. In GitHub
  Actions, each passing directory's output is kept in a collapsed log group.
