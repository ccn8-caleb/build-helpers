# Kubernetes helpers

`ci kubernetes` (alias `k8s`) gates deployments on rollouts actually finishing, and catches
unpinned container images before they ship. Source: `tasks/kubernetes/`.

## Wait for rollouts

[`ci kubernetes rollout-wait KIND/NAME...`](/reference/ci/kubernetes/rollout-wait/) waits until each
workload has finished rolling out, or fails.

```sh
kubectl apply -f k8s/
ci k8s rollout-wait -n prod --timeout 10m deploy/api deploy/worker sts/db
```

**How it works**

- Every argument must be `KIND/NAME`. Short kinds work (`deploy`, `sts`, `ds`). Kinds that support
  rollouts are deployments, statefulsets and daemonsets.
- For each resource, it runs `kubectl rollout status KIND/NAME --timeout=<timeout>`, adding
  `-n <namespace>` and `--context <context>` when you set them. Without them, kubectl's current
  namespace and context are used.
- **All resources are waited on in parallel,** so total time is that of the slowest rollout, not
  the sum. `--timeout` (default `5m`) applies to each resource separately.
- Each resource's kubectl output is collected and printed as one indented block when it finishes,
  so parallel output doesn't interleave:

```text
==> deploy/api: ok
    deployment "api" successfully rolled out
==> deploy/worker: FAILED
    error: timed out waiting for the condition
ci kubernetes rollout-wait: 1 of 2 rollouts did not complete: deploy/worker
```

The command exits `1` if any rollout fails or times out, and `2` if an argument isn't `KIND/NAME`.

**Completion:** with [shell completion](../guides/shell-completion.md) set up, pressing Tab after
`rollout-wait` lists the live deployments, statefulsets and daemonsets from your cluster. It
respects any `-n` and `--context` you've already typed, and skips workloads already on the line.
`-n` and `--context` also complete from the cluster and your kubeconfig.

## Lint image references

[`ci kubernetes image-lint [FILE|DIR...]`](/reference/ci/kubernetes/image-lint/) scans YAML files
for container images that aren't pinned.

```sh
ci k8s image-lint k8s/
ci k8s image-lint --require-digest k8s/ charts/rendered.yaml
```

**Rules**

| Image reference | Default | With `--require-digest` |
| --- | --- | --- |
| `nginx` (no tag) | ✗ no tag (defaults to `:latest`) | ✗ not pinned to a digest |
| `nginx:latest` | ✗ uses `:latest` | ✗ not pinned to a digest |
| `nginx:1.27` | ✓ | ✗ not pinned to a digest |
| `nginx@sha256:…` or `nginx:1.27@sha256:…` | ✓ | ✓ |
| `registry.local:5000/team/app` | ✗ no tag (the `:5000` is a port, not a tag) | ✗ |

A digest always passes, whatever the tag, because it pins the exact image.

**How it works**

- Paths default to `.`. Directories are searched recursively for `.yaml` and `.yml` files,
  skipping hidden directories.
- It's a line scanner, not a YAML parser. It matches lines of the form `image: value` and
  `- image: value`, with optional quotes, and reports the file and line number. This means:
  - It works on any YAML, not just Kubernetes manifests: Compose files, Kustomize output, CI config.
  - Commented-out lines (`# image: ...`) are ignored.
  - **Templated values are skipped:** anything containing `{`, `}` or `$`, such as Helm's
    `{{ .Values.image }}` or `${IMAGE}`. To lint Helm charts, render them first
    (`helm template ... > rendered.yaml`) and lint the output.
  - Helm `values.yaml` files that split `repository:` and `tag:` into separate keys aren't checked,
    because there's no `image:` line with a full reference.
- Findings go to stdout, one per line, then a count on stderr and exit `1`:

```text
k8s/deploy.yaml:7: busybox: no tag (defaults to :latest)
k8s/deploy.yaml:12: envoyproxy/envoy:latest: uses :latest
ci kubernetes image-lint: 2 image problem(s) in 4 file(s) scanned
```
