### Changed

- **The AWS reference environment is built from terraform-nexus's modules.** `testenv/aws` and
  `testenv/bootstrap/aws` use its network, ECS Fargate, EKS and GitHub OIDC role modules, pinned
  to `v0.1.0`. They create the same resources with the same names. The bootstrap's `moved`
  blocks keep the existing role. `terraform init` in them now needs to reach github.com.
