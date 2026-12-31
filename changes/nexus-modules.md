### Changed

- **The real-cloud tests use infra-nexus's platform modules** (`NEXUS_REF`), where Flux reconciles each
  module and app on its own. The GitOps check waits for all of them, whatever they're called. It now
  fails, rather than skips, when the pinned commit has no GitOps configuration for a cluster.
- **Azure's Container Apps start from an image in Microsoft's registry,** so ECR Public's rate limit can't
  stop the environment from being created. The bootstrap identities haven't changed since the last pin.
- **The AKS test node is a `Standard_D4s_v4`.** AKS's own pods leave too little CPU on a `Standard_D2s_v4`
  for the GitOps layer. It needs 4 vCPUs of DSv4 quota.
