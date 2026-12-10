### Added

- **`bh k8s validate --crd PATH`.** Validates custom resources against the schemas of the
  CustomResourceDefinitions you give it (a file, or a directory of them, such as a Helm chart's
  `crds/`), as strictly as built-in kinds: a misspelt or misplaced field fails instead of being
  skipped for lack of a schema. Repeatable; no network access or schema catalog needed.
