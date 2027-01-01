# Release helpers

`bh release` ships a container image from a pipeline in three steps, configured once through
pipeline variables:

```sh
bh release push      # log in, push the built image under the generated tag (and any others)
bh release deploy    # deploy that image to its service and wait until it's running
bh release cleanup   # scale a pre-environment back to 0 tasks
```

It's a thin layer over the building blocks: [`bh docker`](docker.md) for the image,
[`bh ecs`](ecs.md) for Amazon ECS, [`bh aca`](aca.md) for Azure Container Apps and
[`bh kubernetes`](kubernetes.md) for Kubernetes. Use those directly when you need something `release` doesn't
do. Source: `tasks/release/`.

It works the same in GitLab CI/CD and GitHub Actions. See the
[GitLab CI/CD guide](../guides/gitlab-ci.md) for a complete pipeline, and the
[reference environments](../guides/reference-environments.md) for minimal Terraform for every
target, used by `bh`'s own real-cloud tests.

## Deploy targets

| Target | Status | Where it deploys |
| --- | --- | --- |
| `ecs` | Supported | An Amazon ECS service |
| `aca` | Supported | An Azure Container App |
| `k8s` | Supported | A Kubernetes deployment: on AKS or EKS, or any cluster in a kubeconfig context |

The target comes from `DEPLOY_TARGET` (`--target`) or, when that's unset, from what the pipeline
already sets:

| Registry | `CONTAINER_CLUSTER` | Target |
| --- | --- | --- |
| Any, with `KUBE_CONTEXT` set | any | `k8s`, in that context |
| Amazon ECR | any | `ecs` (EKS needs `DEPLOY_TARGET=k8s`: both have a cluster and a service) |
| Azure Container Registry | set | `k8s` (AKS) |
| Azure Container Registry | not set | `aca` |
| Anything else (ghcr.io, Docker Hub, …) | any | Set `DEPLOY_TARGET` |

**Kubernetes credentials.** With `KUBE_CONTEXT` set, `bh` uses that context from the job's
kubeconfig, which suits runners that already have cluster access. Without one, it fetches the AKS or
EKS cluster's credentials (`CONTAINER_CLUSTER`, plus `CONTAINER_GROUP` for AKS) into a temporary
kubeconfig, used only for this command and deleted afterwards. See
[AKS and EKS credentials](kubernetes.md#aks-and-eks-credentials). For EKS the region comes from the
private ECR registry unless `--region` is set. ECR Public (`public.ecr.aws`) has no region, so with it,
set `--region` or the `aws` CLI's own region (`AWS_REGION`).

## Pipeline variables

The whole release is configured by these, typically as project or job variables. Every one is also
a flag.

| Variable | Flag | Used by | Meaning |
| --- | --- | --- | --- |
| `DOCKER_REGISTRY_URI` | `--registry`, `-r` | push, deploy | Registry: `123456789012.dkr.ecr.us-east-1.amazonaws.com`, `ghcr.io/acme` |
| `SOURCE_IMAGE` | `--source` (`-s` on push) | push (required), deploy | The image built in the job; also the default for `DEST_IMAGE` |
| `DEST_IMAGE` | `--name`, `-n` | push, deploy | Repository name under the registry |
| `TAG` | `--tag`, `-t` | push, deploy | Comma-separated tags. `auto` (the default) is the [generated tag](docker.md#generated-tags). Deploy uses the first |
| `HOST_PROVIDER` | `--provider`, `-p` | all | Optional check: must match the registry. Picks the target for cleanup when there's no registry |
| `DEPLOY_TARGET` | `--target` | deploy, cleanup | `ecs`, `aca` or `k8s`; usually [worked out](#deploy-targets) |
| `CONTAINER_CLUSTER` | `--cluster`, `-c` | deploy, cleanup | ECS, AKS or EKS cluster. With an Azure registry, setting it means AKS |
| `CONTAINER_GROUP` | `--group`, `-g` | deploy, cleanup | Azure resource group, for Container Apps and AKS |
| `CONTAINER_SERVICE` | `--service`, `-s` | deploy, cleanup | ECS service, container app or Kubernetes deployment name |
| `KUBE_CONTEXT` | `--context` | deploy, cleanup | kubeconfig context to deploy in; setting it means `k8s` |
| `KUBE_NAMESPACE` | `--namespace` | deploy, cleanup | Kubernetes namespace (default: the context's) |
| `CONTAINER_NAME` | `--container` | deploy | Container to update, when there are several |
| `DEPLOYMENT_MODE` | `--mode` | deploy | `stable` (default) or [`canary`](#canary-pre-environments) |
| `DOCKER_REGISTRY_USERNAME` / `DOCKER_REGISTRY_PASSWORD` | `--username` | push | Only for registries that aren't on a cloud provider |

Cloud credentials aren't on the list on purpose. The `aws` CLI reads its own (`AWS_*` variables,
a profile, or OIDC), so `bh` never handles them. See [Log in to a registry](docker.md#log-in-to-a-registry).

## Push

[`bh release push`](/reference/bh/release/push/) is [`bh docker push`](docker.md#push-an-image) with
`--login` on: it logs in to the registry and pushes `SOURCE_IMAGE` as
`<registry>/<DEST_IMAGE>:<tag>` for every tag. It prints the pushed references.

## Deploy

[`bh release deploy`](/reference/bh/release/deploy/) builds the image reference the same way push
did and deploys it, then waits for the rollout. It prints the deployed image reference.

- **ECS:** [`bh ecs deploy`](ecs.md#deploy-an-image), including the
  [wait](ecs.md#how-waiting-works) and the stopped-task reasons on failure.
- **Container Apps:** [`bh aca deploy`](aca.md#deploy-an-image), including the
  [wait](aca.md#how-waiting-works) and the revision's system logs on failure.
- **Kubernetes:** [`bh kubernetes deploy`](kubernetes.md#deploy-an-image), including the
  [wait](kubernetes.md#how-waiting-works), failing fast on pods that can't pull their image or keep
  crashing, with the crashed container's last logs.

**No tag handoff.** With `TAG=auto`, the deploy job computes the same generated tag the build job
pushed, because both come from the same pipeline's branch, commit and pipeline number. Nothing
needs passing between jobs. This applies to a manual production job started hours later too, as
long as it's in the same pipeline.

**Only `DEST_IMAGE` is needed** to deploy (or `SOURCE_IMAGE`, which it defaults to), so deploy-only
jobs don't need to know how the image was built.

## Canary pre-environments

A pre-environment (pre-staging, pre-production) is a copy of a service that runs the new image
before the real one does, and sits at 0 tasks the rest of the time so it costs nothing.

With `DEPLOYMENT_MODE=canary`, `deploy`:

1. scales the service to `--canary-count` tasks (default `1`) if it isn't already;
2. deploys and waits as usual;
3. **if the deploy fails, scales the service back to 0**, so a broken pre-environment doesn't keep
   restarting failing tasks.

On Container Apps, "scaling" is the minimum replica count. It's set in the same update as the image,
so the new revision starts with replicas whose health can be checked, and it goes back to 0 if the
deploy fails. If Azure rejects the image outright, `bh` puts the previous one back first, because Azure
would otherwise reject the change to 0 as well ([details](aca.md#deploy-an-image)). If Azure is still
updating the app when the deploy fails, `bh`
[waits for that](aca.md#when-azure-is-still-updating-the-app) before it sets the minimum to 0.

If the app's traffic is pinned to an older revision, `deploy` fails without deploying, in either mode
([details](aca.md#when-the-apps-traffic-is-pinned)).

When you're done with it (typically after the real deploy), [`bh release cleanup`](/reference/bh/release/cleanup/)
scales it to 0. On ECS and Kubernetes it waits until the tasks or pods have stopped. On Container Apps it sets the minimum
replicas to 0 (if it isn't already) and waits until the new revision is provisioned, even if its image
never started, so cleanup works right after a failed canary. The app scales to zero when idle and
isn't billed for usage, but a request can still start it, because
[Container Apps can't fully stop an app](aca.md#scale-an-app). If the app has other revisions that keep running,
cleanup fails and shows how to stop them ([details](aca.md#scaling-with-several-active-revisions)).

`cleanup` doesn't need the registry. It chooses the target as `deploy` does, and takes the cloud from
`HOST_PROVIDER`, or from `DOCKER_REGISTRY_URI` when that isn't set. An EKS cluster's region comes from
`--region`, then from a private ECR registry in `DOCKER_REGISTRY_URI`, then from the `aws` CLI's
configuration.

## Exit codes

| Code | Meaning |
| --- | --- |
| `0` | Pushed, deployed and running, or cleaned up |
| `1` | A push, login or rollout failed, the cloud or the cluster returned an error, or something keeps running after a cleanup. The log says why |
| `2` | Settings are missing or contradictory: no cluster or service, an unknown target, `HOST_PROVIDER` not matching the registry, a bad tag |
