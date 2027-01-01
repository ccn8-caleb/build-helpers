### Fixed

- **A short outage no longer fails a good deploy.** While waiting for a deploy, a replica count or a
  Kubernetes Job, one status read that failed (Azure answering `503`, for example) ended the command with an
  error. It's now logged and tried again, and only 5 failures in a row end the wait. This applies to
  Container Apps, ECS and Kubernetes.
