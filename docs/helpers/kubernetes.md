# Kubernetes helpers

`bh kubernetes` (alias `k8s`) deploys new images and waits until they're running, with the reasons
when they aren't, scales deployments, fetches AKS and EKS credentials, gates on rollouts started
elsewhere, runs Jobs to completion, and catches unpinned container images and invalid manifests
before they ship. Source: `tasks/kubernetes/`.

## Deploy an image

[`bh kubernetes deploy`](/reference/bh/kubernetes/deploy/) sets the image of one container of a
deployment and waits for the rollout:

```sh
bh k8s deploy -n prod -d api -i ghcr.io/acme/api:main__1a2b3c4d-42
```

**How it works**

1. `kubectl get deployment` reads the pod template's containers.
2. It picks the container: `--container` (`CONTAINER_NAME`), else the only one, else the one named
   like the deployment. If none of those applies, it stops before changing anything and lists the
   containers. This is the same rule as [ECS](ecs.md) and [Container Apps](aca.md).
3. `kubectl set image deployment/<name> <container>=<image>` starts the rollout.
4. Unless you pass `--wait=false`, it [waits](#how-waiting-works).

**Output:** `<container>=<image>` on stdout. Progress goes to stderr:

```text
api: nginx:1.27-alpine -> nginx:1.28-alpine
api: 1/2 updated, 2 available, 2 old
api: 2/2 updated, 2 available
```

### How waiting works

It polls the deployment every 5 seconds and judges it the way `kubectl rollout status` does:

| What the deployment shows | Result |
| --- | --- |
| The controller has seen the change, every replica is updated and available, and no old ones are left | Done, exit `0` |
| The `Progressing` condition is `False` with `ProgressDeadlineExceeded` (the deployment's `progressDeadlineSeconds`, 10 minutes by default) | Failed, exit `1` |
| The container's image is no longer the one deployed (`kubectl rollout undo`, or another deploy) | Rolled back, exit `1` |
| A new pod is stuck in `ImagePullBackOff`, `InvalidImageName`, `ErrImageNeverPull`, `CreateContainerConfigError`, `CreateContainerError` or `CrashLoopBackOff` | Failed at once, exit `1` (with `--fail-fast`, the default) |
| A status read fails (the API server doesn't answer, say) | Tried again at the next check. Gives up after 5 in a row, exit `1` |
| `--timeout` (default `10m`) passes | Gave up, exit `1` |

While waiting, it prints each problem of a **new** pod (one running the new image) as it appears,
such as a first `ErrImagePull`. Old pods are ignored: they keep serving until the new ones are
ready. A first `ErrImagePull` is only reported, because kubelet retries it; once retries turn it
into `ImagePullBackOff`, the deploy fails.

**When it fails,** it lists the new pods' problems and the last 20 log lines of a container that
crashed (`kubectl logs --previous`), which usually names the cause:

```text
  pod api-5f47ff6f74-xcjgw, container api: CrashLoopBackOff (last exit code 3, 1 restarts): back-off 10s restarting failed container
Last logs of api-5f47ff6f74-xcjgw before it exited:
  starting
  FATAL: DATABASE_URL not set
bh kubernetes deploy: api: a new pod is in CrashLoopBackOff (1/2 updated, 2 available, 2 old)
```

With `--fail-fast=false` it reports problems but waits for the progress deadline or `--timeout`,
for apps that are expected to restart a few times while they start.

## Scale a deployment

[`bh kubernetes scale --replicas N`](/reference/bh/kubernetes/scale/) sets the replica count and
waits until exactly `N` are available, or for `0`, until every pod is gone. Unlike Container Apps,
a deployment at 0 replicas is fully stopped.

**With a HorizontalPodAutoscaler,** `deploy` changes only the image, so the autoscaler's replica count
stays. At 0 replicas Kubernetes stops autoscaling, so a deployment scaled to 0 stays there until something
scales it up again. Scaling to any other count outside the autoscaler's range doesn't last: the
autoscaler changes it back, and if `scale` is still waiting, it fails with "replicas changed to N by
something else".

## AKS and EKS credentials

[`bh kubernetes kubeconfig`](/reference/bh/kubernetes/kubeconfig/) fetches a managed cluster's
credentials into a **new** kubeconfig file and prints its path. Your own kubeconfig is never read or
changed:

```sh
export KUBECONFIG=$(bh k8s kubeconfig -p azure -g myapp-rg --cluster myapp-aks)
export KUBECONFIG=$(bh k8s kubeconfig -p aws --cluster myapp-eks --region eu-west-1)
```

| Provider | Command |
| --- | --- |
| `azure` (AKS) | `az aks get-credentials --resource-group <group> --name <cluster> --file <file> --overwrite-existing` |
| `aws` (EKS) | `aws eks update-kubeconfig --name <cluster> --kubeconfig <file> [--region <region>]` |

**AKS with Microsoft Entra ID sign-in:** for these clusters, `az` writes a kubeconfig that runs
`kubelogin` in device-code mode, which waits for a person to sign in. When the file mentions
`kubelogin`, `bh` runs `kubelogin convert-kubeconfig -l azurecli` on it, so `kubectl` uses the
Azure CLI's existing sign-in instead. `kubelogin` must then be installed in the job.

[`bh release`](release.md) does this itself when it's given a cluster but no kubeconfig context.

## Wait for rollouts

[`bh kubernetes rollout-wait KIND/NAME...`](/reference/bh/kubernetes/rollout-wait/) waits until each
workload has finished rolling out, or fails.

```sh
kubectl apply -f k8s/
bh k8s rollout-wait -n prod --timeout 10m deploy/api deploy/worker sts/db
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
bh kubernetes rollout-wait: 1 of 2 rollouts did not complete: deploy/worker
```

The command exits `1` if any rollout fails or times out, and `2` if an argument isn't `KIND/NAME`.

**Completion:** with [shell completion](../guides/shell-completion.md) set up, pressing Tab after
`rollout-wait` lists the live deployments, statefulsets and daemonsets from your cluster. It
respects any `-n` and `--context` you've already typed, and skips workloads already on the line.
`-n` and `--context` also complete from the cluster and your kubeconfig.

## Run a Job

[`bh kubernetes job-run FILE`](/reference/bh/kubernetes/job-run/) creates the Job in a manifest and
waits until it completes or fails: smoke tests after a deploy, database migrations, any one-off
task. `kubectl wait --for=condition=complete` can't do this on its own: it doesn't notice a
failed Job, so a failure only shows at its timeout, and it never prints why.

```sh
bh k8s job-run -n app tests/smoke.yaml
bh k8s job-run --timeout 15m migrate.yaml > migrate.log
```

**How it works**

- **One Job per file.** kubectl reads the file (`kubectl create --dry-run=client`), so YAML,
  JSON and several documents all work, but it must hold exactly one Job. Anything else exits `2`
  before something is created.
- **Namespace:** `-n` (or `KUBE_NAMESPACE`), else the manifest's own `metadata.namespace`, else
  the kubeconfig context's.
- **Reruns.** A Job's spec can't change after it's created, so a Job with a fixed
  `metadata.name` replaces the previous run: a Job of that name is deleted first (`kubectl
  delete job <name> --ignore-not-found --wait`). With `metadata.generateName`, each run is a new
  Job and nothing is deleted; clean those up with the Job's `ttlSecondsAfterFinished`.
- **Done** when Kubernetes sets the Job's `Complete` condition (or `SuccessCriteriaMet`);
  **failed** when it sets `Failed` (or `FailureTarget`): its `backoffLimit` retries or its
  `activeDeadlineSeconds` ran out. The reason and message are printed.
- **Its pods are found by the Job's UID** (`batch.kubernetes.io/controller-uid`), so pods of an
  earlier run with the same name are never mixed in.
- While it waits, every pod that fails is printed once with its exit codes, and so is every stuck
  container. With `--fail-fast` (the default) a pod that can't pull its image or has a bad
  container config (the same reasons as [deploy](#how-waiting-works)) fails the run at once,
  instead of at `--timeout` (default `10m`). The Job is left in the cluster to inspect.

**Output**

- On success, the **logs of the pod that succeeded go to stdout**, so a Job's output can be
  saved or piped. Progress goes to stderr.
- On failure, the last 30 log lines of up to three failed or stuck pods go to stderr.

```text
job/smoke: created
job/smoke: 1 active, 0/1 succeeded, 0 failed
  pod smoke-7xk2p failed (container check: exit code 1, Error)
job/smoke: 1 active, 0/1 succeeded, 1 failed
job/smoke: BackoffLimitExceeded: Job has reached the specified backoff limit (0 active, 0/1 succeeded, 2 failed)
Last logs of smoke-7xk2p:
  dial tcp 10.96.12.4:9898: connect: connection refused
bh kubernetes job-run: job/smoke: BackoffLimitExceeded: ...
```

The command exits `0` when the Job completes, `1` when it fails, times out or kubectl fails, and
`2` on bad usage (no file, a directory, a file without exactly one Job).

## Pipeline variables

| Variable | Flag | Used by | Meaning |
| --- | --- | --- | --- |
| `CONTAINER_SERVICE` | `--deployment`, `-d` | `deploy`, `scale` | Deployment name |
| `CONTAINER_NAME` | `--container` | `deploy` | Container to update, for pod templates with several |
| `KUBE_NAMESPACE` | `--namespace`, `-n` | `deploy`, `scale`, `job-run` | Namespace (default: the context's) |
| `KUBE_CONTEXT` | `--context` | `deploy`, `scale`, `job-run` | kubeconfig context (default: the current one) |
| `CONTAINER_CLUSTER`, `CONTAINER_GROUP`, `HOST_PROVIDER` | `--cluster`, `--group`, `--provider` | `kubeconfig` | The AKS or EKS cluster |

## Lint image references

[`bh kubernetes image-lint [FILE|DIR...]`](/reference/bh/kubernetes/image-lint/) scans YAML files
for container images that aren't pinned.

```sh
bh k8s image-lint k8s/
bh k8s image-lint --require-digest k8s/ charts/rendered.yaml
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
bh kubernetes image-lint: 2 image problem(s) in 4 file(s) scanned
```

## Validate manifests

[`bh kubernetes validate [FILE|DIR...]`](/reference/bh/kubernetes/validate/) checks manifests
against the Kubernetes API schemas with [kubeconform](https://github.com/yannh/kubeconform), so a
misspelt or misplaced field fails in the pipeline instead of at `kubectl apply`, or worse, gets
silently dropped. It needs `kubectl` and `kubeconform` on the `PATH`; no cluster is needed.

```sh
bh k8s validate --kubernetes-version 1.35.0 k8s/
bh k8s validate overlays/prod tests/smoke.yaml
```

**How it works**

- **Discovery** walks the paths (default `.`), skipping hidden directories:
  - A directory with a `kustomization.yaml` (or `kustomization.yml`, `Kustomization`) is rendered
    with `kubectl kustomize`, and the rendered output is validated. Its own files aren't
    validated one by one: patches aren't whole objects, so they'd fail. Its subdirectories are
    still walked, so a base and its overlays are each rendered.
  - A [Kustomize Component](https://kubectl.docs.kubernetes.io/guides/config_management/components/)
    (a kustomization file with `kind: Component`) can't be rendered on its own, so it isn't: it's
    checked in each overlay that uses it. Its own files are skipped too. A run that finds any says
    so after its result line:

    ```text
    all valid: 4 Kustomize director(ies), 1 manifest file(s)
    1 Kustomize component(s) not rendered on their own: they're checked in the overlays that use them
    ```

  - Every other `.yaml` or `.yml` file is validated as it is. Point the command at manifests
    only: other YAML (a kind cluster config, CI files) fails for lack of a schema.
- **Strict:** `kubeconform -strict`, so unknown fields are errors, not ignored.
- **Version:** `--kubernetes-version` picks the schemas. Pin it to your clusters' version: without
  it, kubeconform uses the newest schemas, which may accept fields your clusters don't have.
- **Custom resources** have no schema in the default location. Three ways to handle them:
  - `--crd PATH` (repeatable; a file, or a directory searched for `.yaml`/`.yml`) reads the
    CustomResourceDefinitions themselves, for instance the ones a Helm chart ships, and validates
    custom resources against their schemas. Other documents in those files are skipped; finding
    no CRD at all is an error. The schemas are as strict as the built-in ones: an object that
    lists its fields rejects any other, unless the CRD keeps unknown fields
    (`x-kubernetes-preserve-unknown-fields`) or declares `additionalProperties`. `int-or-string`
    fields take a string or an integer, `nullable` ones `null` too. Branches of `allOf`,
    `anyOf`, `oneOf` and `not` are kept as the CRD has them. Each resource also accepts
    `apiVersion`, `kind` and `metadata`, as the API server does. The schemas go into a
    temporary directory, removed afterwards.
  - `--schema-location` (repeatable, in kubeconform's syntax; the default location is kept)
    points at schemas you already have, such as the community CRD catalog.
  - `--ignore-missing-schemas` skips resources without a schema.

  ```sh
  bh k8s validate --crd vendor/gateway-api/standard-install.yaml k8s/
  ```

  A misspelt field in a custom resource then fails like one in a Deployment:

  ```text
  … HTTPRoute podinfo is invalid: … at '/spec/rules/0': additional properties 'backendRef' not allowed
  ```
- **Keeps going after failures,** then lists them. A Kustomize directory that doesn't render
  counts as a failure. Finding no manifests at all is a failure too:

```text
==> apps/podinfo (kustomize): FAILED
    + kubectl kustomize apps/podinfo
    + kubeconform -strict -summary -kubernetes-version 1.35.8 -
    stdin - Deployment podinfo is invalid: problem validating schema. Check JSON formatting: jsonschema validation failed with '…/v1.35.8-standalone-strict/deployment-apps-v1.json#' - at '/spec/template/spec/containers/0': additional properties 'imagePullPolice' not allowed
    Summary: 4 resources found parsing stdin - Valid: 3, Invalid: 1, Errors: 0, Skipped: 0
==> 1 manifest file(s): ok (1 valid)
bh kubernetes validate: 1 of 2 checks failed:
  apps/podinfo
```

Rendered output is read from stdin, so kubeconform names it `stdin`; the `==>` line says which
directory it came from.
- **Output:** each check is one line when it passes, with kubeconform's count
  (`==> apps/podinfo (kustomize): ok (4 valid)`), and its full output, indented, when it fails.
  `-v` prints everything as it happens. In GitHub Actions, passing checks' output is kept in
  collapsed log groups.

It exits `0` when everything is valid and `1` otherwise.
