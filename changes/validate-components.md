### Fixed

- **`bh k8s validate` no longer fails on Kustomize Components.** A directory whose kustomization
  file is `kind: Component` can't be rendered with `kubectl kustomize` on its own, so it's skipped
  (with its own files) and checked in the overlays that use it. The run says how many it skipped.
