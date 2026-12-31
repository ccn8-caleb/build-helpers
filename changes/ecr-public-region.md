### Fixed

- **`bh release deploy` and `cleanup` on EKS with images in ECR Public.** They looked for the cluster in
  `us-east-1`, wherever it was, because that's where `bh` logs in to `public.ecr.aws`. Now they use
  `--region` or the `aws` CLI's own region (`AWS_REGION`). If your cluster is in `us-east-1` and
  neither is set, set one.
