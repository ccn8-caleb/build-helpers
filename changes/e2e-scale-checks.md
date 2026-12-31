### Changed

- **The real-cloud tests check that pre-environments really scale back.** After a canary, a cleanup and
  both failed canaries, they read the count from the cloud or the cluster. `bh release cleanup` now runs
  while the canary is still up. Before, it ran last, when the pre-environment was already at 0.
- **The EKS tests run with `AWS_REGION` set to another region,** so they fail if `bh release` doesn't take
  the cluster's region from the registry.
