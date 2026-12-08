### Added

- **`bh tf test-all [ROOT]`:** runs `terraform init -backend=false` and `terraform test` in every
  directory under ROOT that has Terraform test files (`*.tftest.hcl` next to the `.tf` files or in
  `tests/`), keeps going after failures and lists every failing directory. Finding no tests at all
  fails, so a pipeline step can't pass by testing nothing.
