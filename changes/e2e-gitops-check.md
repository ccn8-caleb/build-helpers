### Added

- **The real-cloud tests check infra-nexus's GitOps layer.** On EKS and AKS, after the release
  scenarios, the test bootstraps Flux at the pinned infra-nexus commit, waits for it to install
  Envoy Gateway, cert-manager, external-secrets and podinfo, then checks from outside the cluster
  that HTTP redirects to HTTPS and that podinfo answers over HTTPS, with the certificate checked
  against the cluster's private CA, with a message read from the cloud's secret store. The
  environments come from infra-nexus as of its external-secrets change (`NEXUS_REF`), which adds
  the secrets, their stores and the identities that read them; re-apply the bootstraps from it.

### Changed

- **The EKS test node is a `t3.large`,** since the GitOps layer needs more pods than a
  `t3.medium` takes. `make testenv-aws-down` deletes the load balancers Kubernetes created before
  destroying (`testenv/delete-load-balancers.sh`), so none is left behind and the VPC deletes.
