### Changed

- **The reference environments' Terraform moved to terraform-nexus.** `testenv/` no longer holds
  Terraform: `make testenv-*` and `make e2e-*` fetch terraform-nexus's `environments/bh-e2e` at the
  commit pinned in the Makefile (`NEXUS_REF`) into `testenv/.nexus`, and run it there. The
  environments create the same resources with the same names. The bootstraps are applied from a
  terraform-nexus clone; existing bootstrap state has to be copied there first (see the
  reference environments guide). `delete-task-definitions.sh` moved to `testenv/`.
