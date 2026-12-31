### Fixed

- **`bh release cleanup` on EKS.** It now looks for the cluster in the ECR registry's region, as `deploy`
  does and the docs say. Before, it used the `aws` CLI's region, so it could fail to find the cluster.
  `--region` still wins.
