# Azure Container Apps helpers

`bh aca` deploys a new image to an Azure Container App and waits until its new revision is
running and healthy. When a deploy fails, it shows the revision's system logs, which usually name
the actual problem. It also sets an app's minimum replica count, which is how pre-environments are
scaled to zero. Source: `tasks/aca/`.

All three commands call the `az` CLI, which must already be signed in (`az login` with a service
principal, OIDC with a federated token, or the `azure/login` action) with the right subscription
selected.

## Deploy an image

[`bh aca deploy`](/reference/bh/aca/deploy/) updates one container of an app to a new image:

```sh
bh aca deploy -g myapp-rg -a myapp-api -i myregistry.azurecr.io/myapp-api:main__1a2b3c4d-42
```

**How it works**

1. `az containerapp show` reads the app's containers and current revision, once Azure isn't
   [still updating the app](#when-azure-is-still-updating-the-app).
2. It picks the container to update: `--container` (`CONTAINER_NAME`), else the only container,
   else the one named like the app. If none of those applies, it stops before changing anything and
   lists the containers. `bh` always names the container for `az`, because which container
   `--image` changes when there are several isn't documented.
3. `az containerapp update --container-name <c> --image <image>` changes the image, which creates a
   new revision. In the default single-revision mode, Container Apps moves traffic to it once it's
   ready and deprovisions the old one. In multiple-revision mode, your
   [traffic rules](#when-the-apps-traffic-is-pinned) decide.
4. Unless you pass `--wait=false`, it [waits for the new revision](#how-waiting-works).

If the image is already the one running and nothing else changes, Azure may not create a revision.
`deploy` then says so and follows the current one.

**If Azure rejects the image,** `deploy` puts the previous one back. Azure checks some images while it
updates the app, for example one in a registry the app can't pull from, and then the update in step 3
fails:

```text
ERROR: Failed to provision revision for container app 'myapp-api'. Error details: … Field 'template.containers.myapp-api.image' is invalid with details: 'Invalid value: "ghcr.io/other/api:1": … DENIED: requested access to the resource is denied'
myapp-api: Azure rejected the update; putting myregistry.azurecr.io/myapp-api:main__0f9e8d7c-41 back, with min replicas 1
myapp-api: back on myregistry.azurecr.io/myapp-api:main__0f9e8d7c-41
```

The old revision keeps running throughout. But Azure remembers the rejected image and adds it to every
later update, so without this even a change to the replica count would fail with the same error, until
someone deployed a good image. Reading the app doesn't show it: the image and replica count look
unchanged, and only the app's `provisioningState` is `Failed`. So when the update fails and the app is
`Failed`, `deploy` updates it once more with the image and the minimum replica count it had before. It
still exits `1`.

- If the update failed for another reason (`az` couldn't reach Azure, say) and the app isn't `Failed`,
  `deploy` changes nothing more.
- If putting the image back fails too, `deploy` says so. To clear the app yourself, deploy an image
  that Azure accepts.
- A tag that doesn't exist in the app's own registry isn't rejected here. Azure accepts the update, and
  the new revision then fails to start ([How waiting works](#how-waiting-works)).

**Output:** the revision name on stdout. Progress goes to stderr:

```text
myapp-api: myregistry.azurecr.io/myapp-api:main__0f9e8d7c-41 -> myregistry.azurecr.io/myapp-api:main__1a2b3c4d-42
myapp-api: new revision myapp-api--x7k2p9q
myapp-api: revision myapp-api--x7k2p9q: Provisioning, Processing, health None, 0 replicas
myapp-api: revision myapp-api--x7k2p9q: Provisioned, Running, health Healthy, 1 replicas
```

### When the app's traffic is pinned

In multiple-revision mode an app has traffic rules. They send requests to the latest revision, to revisions
by name, or to a mix. If they only name revisions, a new one is started and healthy, but gets no requests:
the old version stays live. So `deploy` checks the rules first, and if the new revision would get nothing, it
changes nothing and exits `1`:

```text
bh aca deploy: myapp-api: not deployed: the app's traffic is pinned to myapp-api--0000017 (100%), so a new revision would get none. To deploy without traffic on purpose, use bh aca deploy --allow-no-traffic. To send all traffic to the latest revision, now and after every deploy, run: az containerapp ingress traffic set --name myapp-api --resource-group myapp-rg --revision-weight latest=100
```

`bh` doesn't move the traffic itself, since somebody may have pinned it on purpose, to hold back a bad
version for example. The suggested command moves it **at once** to the latest revision there is now, so check
that one first. Going back to single-revision mode
(`az containerapp revision set-mode --mode single`) works too.

- **Traffic split between the latest revision and others:** `deploy` goes ahead and says what share the new
  revision gets.
- **An app without ingress** has no traffic rules, so there's nothing to check.

`bh release deploy` refuses in the same way, and has no flag to allow it. Scaling a pinned app to 0 doesn't stop
it either ([below](#scaling-with-several-active-revisions)). `bh aca wait` doesn't look at traffic.

### Deploy without traffic on purpose

To try a new version before anybody gets it, keep the traffic on the current revision and pass
`--allow-no-traffic`:

```sh
bh aca deploy -g myapp-rg -a myapp-api -i "$IMAGE" --allow-no-traffic
```

`deploy` starts the revision, waits until it's healthy as usual, and leaves the traffic where it is. Give the
revision a label (`az containerapp revision label add`) to get an address for it, try it there, then move the
traffic with `az containerapp ingress traffic set`.

Whenever you use the flag, `bh` prints on stderr what to look out for:

```text
Warning: with --allow-no-traffic, a deploy can succeed although nobody gets the new version.
  - Left in a pipeline, it hides that the traffic is pinned to an old revision.
  - bh doesn't move the traffic. When you do, naming a revision pins the app again.
  - Old revisions stay active. One with a minimum of 1 or more replicas keeps running, and
    costing money, until you deactivate it.
To never show this again, set BH_HIDE_NO_TRAFFIC_WARNING=true in your shell profile or CI variables.
```

The variable hides the warning for good; `--hide-no-traffic-warning` hides it for one command. The line saying
what share of the traffic the new revision gets is always logged. To stop an old revision, use
`az containerapp revision deactivate`.

## How waiting works

`deploy` (and [`bh aca wait`](/reference/bh/aca/wait/), for revisions created elsewhere) polls the
app and the revision every 10 seconds. Container Apps has no single "rollout finished" field, so
`bh` combines the documented ones:

| What Azure shows | Result |
| --- | --- |
| Revision `provisioningState` is `Provisioned`, the app's `latestReadyRevisionName` is this revision, and it's neither `Degraded` nor `Unhealthy` | Done, exit `0` |
| Revision `provisioningState` is `Failed` | Failed, exit `1`, with Azure's `provisioningError` |
| Revision `runningState` is `Failed`, or the app's `provisioningState` is `Failed` or `Canceled` | Failed, exit `1` |
| Revision `runningState` is `ActivationFailed` | Failed, exit `1`: Container Apps gave up starting the revision |
| A replica's container is waiting with `ImagePullBackOff`, `InvalidImageName`, `ErrImageNeverPull`, `CreateContainerConfigError`, `CreateContainerError` or `CrashLoopBackOff` | Failed at once, exit `1` (with `--fail-fast`, the default) |
| `Activating`, `Degraded` (at least one replica failed) or `Unhealthy` | Still waiting: replicas may still be starting |
| Anything else, including states the API reference doesn't list | Still waiting |
| A status read fails (Azure answers `503`, say) | Tried again at the next check. Gives up after 5 in a row, exit `1` |
| `--timeout` (default `15m`) passes | Gave up, exit `1` |

**A failed status read isn't a failed deploy.** Azure's API can be unavailable for a moment while the new
revision starts normally. `bh` then says so and carries on:

```text
myapp-api: couldn't read its status, trying again (1 of 5): az containerapp revision: exit status 1
```

Above it is what `az` printed, sometimes a long traceback. The read before the deploy isn't tried again, so a
mistyped app name fails at once.

**When it fails,** it prints the revision's last 30 system log entries. That's where Container Apps
reports image pull failures, failing probes and containers that exit on start. `az` only gives
system logs for a whole app and only as JSON (it rejects `--revision` and `--format text` with
`--type system`), so `bh` reads the app's last 100 entries
(`az containerapp logs show --type system --format json`), keeps those for the failed revision,
and prints each on one line as time, type, reason, replica and message. An entry without a revision
name is kept only if its message names the revision (Azure's "provisioning timed out" entries do;
`az`'s own "Connecting to the events collector" ones don't). A line it can't read as an entry is
printed as it is.

```text
Recent system logs for myapp-api--x7k2p9q:
  2026-12-03 05:22:45.1236119 +0000 UTC  Warning  ImagePullFail  myapp-api--x7k2p9q-6b7f8db754-89zcz  Image myregistry.azurecr.io/myapp-api:main__1a2b3c4d-42 not found in registry. …
  2026-12-03 05:33:49.647136 +0000 UTC  Warning  ContainerTerminated  myapp-api--x7k2p9q-d4c5d4dfc-bwc5q  Container 'myapp-api' was terminated with exit code '3' and reason 'ProcessExited'
```

Why not watch the system logs instead of the replicas? They report a failed pull or a crash a few
seconds sooner, but only for the whole app, through a slower call, and in a format the API doesn't
describe. The replica list is documented and scoped to the revision, so it decides; the logs
explain.

**A bad image fails at once, from the replicas' state.** A revision whose image can't be pulled,
or whose containers keep exiting, stays `Activating` (or `Degraded`, `Unhealthy`) while Container
Apps retries, because those states also appear while replicas are still starting. Azure only marks
it `ActivationFailed` when it gives up: about 10 minutes after the deploy in the
[real-cloud tests](../guides/reference-environments.md). (`ActivationFailed` isn't in the API
reference's list of running states, but it's what Azure reports.)

So while it waits, `bh` also reads the revision's replicas
(`az containerapp replica list --revision <revision>`), the way the Kubernetes wait reads pods.
Each container problem is printed once, as it appears:

```text
myapp-api: revision myapp-api--x7k2p9q: Provisioned, Activating, health None, 1 replicas
  replica myapp-api--x7k2p9q-6df866b88d-lm8zj, container myapp-api: CrashLoopBackOff (5 restarts)
```

- The API documents each container's `runningState` (`Running`, `Waiting`, `Terminated`) and
  `restartCount`. Why a container is waiting is only in the free text of `runningStateDetails`
  ("Container is waiting with reason: ImagePullBackOff on …"), so `bh` reads the reason from
  there. A waiting container whose text doesn't have that shape is no signal, as is a replica list
  that fails or is empty (a revision at zero replicas has none).
- The reasons that fail the wait are those the [Kubernetes wait](kubernetes.md) treats as fatal.
  Other reasons, such as a first `ErrImagePull` that the platform retries, are only printed.
  `PullingImage`, `ContainerCreating`, `PodInitializing` and `Unknown` aren't printed at all:
  a new replica's container passes through them while it starts (`Unknown` between pull
  attempts).
- With `--fail-fast=false`, problems are printed but the wait goes on to `ActivationFailed` or
  `--timeout`. Keep `--timeout` (default `15m`) above Azure's 10 minutes then, or a bad image ends as
  "gave up waiting", without Azure's verdict.
- Scaling to zero doesn't read replicas: it only waits for the revision to be provisioned.

## When Azure is still updating the app

An update can go on after the `az` that started it: another pipeline's, one started with `--no-wait`, or
one whose `az` was stopped because a time limit passed. Until Azure is done, the app's
`provisioningState` is `InProgress` and reading it gives the image and replica count from **before** the
update. Acting on those goes wrong: scaling to 0 would find "already 0", and Azure would then finish
setting it to 1.

So `deploy`, `scale` and `wait` first wait until the app isn't `InProgress`:

```text
myapp-api: waiting for Azure to finish an update that's still running
```

- The wait counts towards `--timeout`. If Azure is still busy then, the command exits `1` without changing
  anything.
- **When `deploy`'s own time runs out during its update,** it stops `az`, waits up to 5 more minutes for
  Azure to finish, and puts the previous image back only if Azure rejected the new one. Azure usually needs
  less than 30 seconds.

## Scale an app

[`bh aca scale --min-replicas N`](/reference/bh/aca/scale/) sets the app's minimum replica count
(`az containerapp update --min-replicas N`) and waits until the resulting revision is ready. At
**0** it only waits until the revision is provisioned: after a failed canary, the revision still
has the image that never started, and an app at zero doesn't need it to. If the minimum is already
`N`, `scale` changes nothing.

```sh
bh aca scale -g myapp-rg -a myapp-api-prestaging --min-replicas 0
```

**Container Apps can't fully stop an app.** The maximum replica count can't be 0, there's no stop
command, and revisions can only be deactivated in multiple-revision mode. The documented way to
idle an app is a minimum of **0**: it scales to zero when there's no traffic and isn't billed for
usage while at zero, but a request (or another scale rule) starts it again. Scaling in to zero
happens after a 300-second cool-down, which `scale` doesn't wait for.

A replica-count change is a revision-scope change, so it creates a new revision. Setting the count it
already has doesn't.

### Scaling with several active revisions

In multiple-revision mode old revisions stay active, and Azure can't change a revision that exists. So a new
count only applies to the new, latest revision. In the [real-cloud tests](../guides/reference-environments.md)
the revision with the traffic kept its replica after the app was scaled to 0, and so did one without any traffic
but with a minimum of 1.

`scale --min-replicas 0` and `bh release cleanup` therefore fail (exit `1`) if other active revisions have a
minimum of 1 or more. The latest revision is at 0 by then. They name the others and print the commands that stop
them:

```text
bh aca scale: myapp-api: the latest revision is at 0, but the app keeps running: other revisions have a minimum of their own
  myapp-api--0000012: minimum 1, 100% of the traffic
  myapp-api--0000013: minimum 1, 0% of the traffic
To stop them, run:
  az containerapp ingress traffic set --name myapp-api --resource-group myapp-rg --revision-weight latest=100
  az containerapp revision deactivate --name myapp-api --resource-group myapp-rg --revision myapp-api--0000012
  az containerapp revision deactivate --name myapp-api --resource-group myapp-rg --revision myapp-api--0000013
```

- **Keep the order.** If you deactivate the revision that has the traffic first, the app answers `404`.
- **Check the latest revision first** if anybody uses the app: it gets all requests, and its first answer can
  take most of a minute while it starts from 0.
- `bh` runs none of these itself, for those two reasons.
- **For a pre-environment, use single-revision mode** (the default). Azure then stops old revisions by itself,
  and cleanup has nothing left to report.

Scaling to 1 or more doesn't fail. If the traffic is pinned elsewhere, `scale` says that the revision with the
traffic keeps its own minimum.

## Pipeline variables

| Variable | Flag | Meaning |
| --- | --- | --- |
| `CONTAINER_GROUP` | `--group`, `-g` | The app's resource group |
| `CONTAINER_SERVICE` | `--app`, `-a` | The container app's name |
| `CONTAINER_NAME` | `--container` | Container to update, for apps with several |
| `BH_HIDE_NO_TRAFFIC_WARNING` | `--hide-no-traffic-warning` | `true` hides the [`--allow-no-traffic` warning](#deploy-without-traffic-on-purpose) |

The first three are also what [`bh release`](release.md) uses, so one set of pipeline variables
works for both.
