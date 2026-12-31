### Changed

- **The real-cloud tests use infra-nexus's platform modules** (`NEXUS_REF`), where Flux reconciles each
  module and app on its own. The GitOps check waits for all of them, whatever they're called. It now
  fails, rather than skips, when the pinned commit has no GitOps configuration for a cluster.
- **Azure's Container Apps start from an image in Microsoft's registry,** so ECR Public's rate limit can't
  stop the environment from being created. The bootstrap identities haven't changed since the last pin.
