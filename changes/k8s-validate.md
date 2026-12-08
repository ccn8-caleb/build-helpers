### Added

- **`bh k8s validate [FILE|DIR...]`:** validates manifests against the Kubernetes API schemas with
  `kubeconform -strict`. Kustomize directories are rendered with `kubectl kustomize` first, and
  other `.yaml` files are checked as they are. `--kubernetes-version` pins the schemas,
  `--schema-location` and `--ignore-missing-schemas` handle custom resources. Every failure is
  listed, and finding no manifests fails.
