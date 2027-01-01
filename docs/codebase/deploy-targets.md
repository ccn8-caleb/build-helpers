# Deploy targets

Three packages put an image on a platform and wait until it runs: `tasks/ecs` (Amazon ECS),
`tasks/aca` (Azure Container Apps) and `tasks/kubernetes`. The rules each one waits by are in
[ECS helpers](../helpers/ecs.md#how-waiting-works),
[Container Apps helpers](../helpers/aca.md#how-waiting-works) and
[Kubernetes helpers](../helpers/kubernetes.md#how-waiting-works).

## The shape they share

Know one and you know all three:

| Part | ECS | Container Apps | Kubernetes |
| --- | --- | --- | --- |
| **Client**: runs the CLI, decodes its JSON | [`ecs.Client`](/code/tasks/ecs/#type-client) (`aws`) | [`aca.Client`](/code/tasks/aca/#type-client) (`az`) | [`kubernetes.Client`](/code/tasks/kubernetes/#type-client) (`kubectl`) |
| **Choose the container** | [`SetImage`](/code/tasks/ecs/#func-setimage) | [`SelectContainer`](/code/tasks/aca/#func-selectcontainer) | Inside `Deploy` |
| **Judge a rollout** from one snapshot | [`Progress`](/code/tasks/ecs/#func-progress) | [`Progress`](/code/tasks/aca/#func-progress) | [`Progress`](/code/tasks/kubernetes/#func-progress) |
| **Wait**: say what to look at each time round | [`Client.Wait`](/code/tasks/ecs/#func-client-wait) | [`Client.Wait`](/code/tasks/aca/#func-client-wait) | [`Client.Wait`](/code/tasks/kubernetes/#func-client-wait) |
| **Explain a failure** | `logStoppedTasks` | `logSystemLogs` | `explain` |

Three choices run through all of them:

- **The client's `Run` field is a function.** `NewClient` sets it to the real CLI. A test, or your own
  program, can set it to anything that returns the same JSON.
- **Judging is separate from waiting.** `Progress` takes a description and returns a state and a line
  of text, with no calls and no clock. The hard cases, such as a rollback, are plain test inputs.
- **Explaining never hides the failure.** If the logs can't be read, that's logged, and the original
  error is still the one returned.

The wait loop itself is shared: each `Wait` fills in a
[`workload.Waiter`](foundations.md#internalworkloadwaitgo) with what its platform needs, and that polls,
logs, gives up and explains the same way for all of them. Each package's `State` is the shared one under
its own name.

## tasks/ecs

### `tasks/ecs/ecs.go`

The commands: `deployCmd`, `scaleCmd` and `waitCmd`, each creating a client with `--timeout` on its
context. [`Target`](/code/tasks/ecs/#type-target) and
[`AddTargetFlags`](/code/tasks/ecs/#func-addtargetflags) are exported for `bh release`.
`RequireTarget` is separate because `release` checks those flags itself.

The end of the file is completion. `awsNames` runs a quick `aws` query, and gives no suggestions if
anything goes wrong. It uses the CLI's own region, not `--region`.

### `tasks/ecs/client.go`

From top to bottom:

1. **The client.** `aws` is the one place a call is made: it adds the region and JSON output, and
   decodes the answer.
2. **Reading.** [`Service`](/code/tasks/ecs/#type-service), `Deployment` and `Event` hold only the
   fields `bh` uses. A task definition is different: `TaskDefinition` keeps it as raw JSON, because it
   gets registered again, and a field `bh` had never heard of would otherwise be lost.
3. **Changing.** `Register` writes the definition to a temporary file, since it can be longer than an
   argument may be. `UpdateService` points the service at it, or sets its count. `RegisterInput`
   removes the fields AWS returns but won't accept, and `SetImage` replaces the image.
4. **Judging.** `Progress` follows the deployment of one task definition. `Missing` is a state only
   ECS has, because "ECS doesn't list it" means *not yet* just after an update and *rolled back* later.
   `ScaleProgress` compares counts, since scaling starts no deployment.
5. **Waiting.** `Wait` also prints service events. `EventIDs` marks the ones from before the deploy as
   seen, so old events aren't repeated.
6. **Explaining.** `StoppedTasks` finds the new revision's stopped tasks, and `logStoppedTasks` prints
   why each one stopped, within 30 seconds of its own.
7. **The whole flow.** [`Deploy`](/code/tasks/ecs/#func-client-deploy) describes the service, copies
   its task definition with the new image, registers it, updates the service and waits. `deployCheck`
   remembers whether the deployment has appeared, which settles the two meanings of `Missing`.
   [`Scale`](/code/tasks/ecs/#func-client-scale) sets the count and waits.

### Tests

`tasks/ecs/ecs_test.go` drives the client through rollouts with canned answers.
`tasks/ecs/command_test.go` runs the commands against a fake `aws`.

## tasks/aca

### `tasks/aca/aca.go`

The commands, built like ECS's. `target` holds the flags all three share and creates their client;
[`AddGroupFlag`](/code/tasks/aca/#func-addgroupflag) is exported for `bh release`. `waitCmd` looks up
the latest revision first, then waits for that one. `noTrafficWarning` is what `deployCmd` prints for
`--allow-no-traffic`, unless the flag or variable that hides it is set.

### `tasks/aca/client.go`

1. **The client.** `az` makes every call but one: `logSystemLogs` reads lines of JSON rather than one
   document, so it calls `Run` itself.
2. **Reading.** [`App`](/code/tasks/aca/#type-app), `Revision`, `Replica` and `ReplicaContainer`, with
   `GetApp`, `GetRevision` and `ListReplicas`. `settled` is `GetApp` for deciding on a change: it waits
   while Azure is updating the app (`waitSettled`), because until then the app shows its old values.
3. **Changing.** [`Update`](/code/tasks/aca/#type-update) describes a change, and its `Args` turns that
   into an `az` command line. `SelectContainer` always names the container, since which one `az` picks
   by itself isn't documented. [`NewRevisionTraffic`](/code/tasks/aca/#func-newrevisiontraffic) works out
   from the app's traffic rules how many requests a new revision would get.
4. **Judging.** A [`Goal`](/code/tasks/aca/#type-goal) says how much a wait asks for. A deploy wants
   `Healthy`. Scaling up wants `Ready`. Scaling to zero only wants `Provisioned`, because it may be
   switching off a broken image that never becomes ready.
5. **Waiting.** Each time round, `Wait` reads the app and the revision, then the replicas, which
   show a bad image about 10 minutes before Azure gives its verdict (not when scaling to zero, and a
   replica list that can't be read is ignored).
   [`ReplicaProblems`](/code/tasks/aca/#func-replicaproblems) finds the stuck containers. The reason
   is only in a sentence, so `WaitingReason` reads it from there, and a sentence it can't read
   counts as no signal. Those in `FatalReasons` end the wait; `startingReasons` are normal and not printed.
6. **Explaining.** `logSystemLogs` reads the app's last 100 entries, and
   [`FormatSystemLog`](/code/tasks/aca/#func-formatsystemlog) keeps this revision's and puts each on one
   line, with the help of `oneLine`. A line it can't read is shown as it is, so a change in Azure's
   format never hides the cause.
7. **The whole flow.** [`Deploy`](/code/tasks/aca/#func-client-deploy) can set the minimum replicas in the
   same update as the image, so that a canary starts with something to check. It stops before changing
   anything if the new revision would get no traffic, unless `AllowNoTraffic` is set. If the update fails
   and the app is now `Failed`, Azure rejected it and will reject every later one as well, so `putBack`
   applies the previous image and minimum again. It goes by the state alone, because the app still shows
   its old image, and names both values, because Azure remembers the rejected ones. Like `ship`'s
   scale-down, it has a time limit of its own (`putBackTimeout`).
   [`SetMinReplicas`](/code/tasks/aca/#func-client-setminreplicas) changes nothing if the count is already
   right. At 0, `othersRunning` then looks for other active revisions that keep the app running, and fails with
   the commands that stop them.

### Tests

`tasks/aca/aca_test.go` drives the client with `fakeAZ`, which can also reject an image the way Azure was
recorded doing it, and hold on to it for later updates. `tasks/aca/command_test.go` runs the commands.
`tasks/aca/testdata/replicas-crash.json` and `tasks/aca/testdata/replicas-missing-image.json` are
replica lists of a crashing container and of an image that doesn't exist.

## tasks/kubernetes: deploys

The package has two halves. This one changes a cluster. The other, with the group's `Command`, is on
[Kubernetes checks and Jobs](kubernetes-checks.md).

### `tasks/kubernetes/deploycmd.go`

`deployCmd`, `scaleCmd` and `kubeconfigCmd`. [`Scope`](/code/tasks/kubernetes/#type-scope) (namespace
and context) and [`AddScopeFlags`](/code/tasks/kubernetes/#func-addscopeflags) are exported for
`bh release`, which needs `-n` for something else and so asks for no short form. `deployTarget` adds the
deployment's name and the timeout.

### `tasks/kubernetes/deploy.go`

1. **The client.** `kubectl` makes a call and decodes it, and `scoped` builds a command line for output
   that isn't JSON (logs). Both add the kubeconfig, namespace and context.
2. **Reading.** [`Deployment`](/code/tasks/kubernetes/#type-deployment), `Pod` and `ContainerStatus`.
3. **Judging.** `Progress` follows the rules of `kubectl rollout status`, with one addition: if the
   container's image is no longer the one deployed, something else changed it, and that's a failure.
   It takes the generation of the change, so that a status from before it isn't mistaken for success.
   `ScaleProgress` is the same for a replica count.
4. **Finding problems.** [`PodProblems`](/code/tasks/kubernetes/#func-podproblems) looks only at pods
   running the *new* image, so an old pod that was already crashing doesn't fail the deploy. A reason
   in `FatalReasons` ends the wait when `FailFast` is on.
5. **Waiting.** `stuck` logs each new problem, and ends the wait at a fatal one; the Job wait uses it
   too. `Wait` also keeps the latest problems, which `explain` prints on failure along with the last log
   lines of the first container that crashed.
6. **The whole flow.** [`Deploy`](/code/tasks/kubernetes/#func-client-deploy) chooses the container,
   scales first if asked, sets the image, reads the new generation and waits.
   [`Scale`](/code/tasks/kubernetes/#func-client-scale) sets the count and waits.

### `tasks/kubernetes/credentials.go`

Gets access to an AKS or EKS cluster without touching your own kubeconfig.
[`CredentialsCommand`](/code/tasks/kubernetes/#func-credentialscommand) builds the `aws` or `az`
command, [`KubeloginCommand`](/code/tasks/kubernetes/#func-kubelogincommand) builds the one that
lets a pipeline sign in to an Entra ID cluster without a person, and
[`FetchCredentials`](/code/tasks/kubernetes/#func-fetchcredentials) runs them. To support another
managed Kubernetes service, add a case to `CredentialsCommand`.

### Tests

`tasks/kubernetes/deploy_test.go` covers judging, problems, the deploy flow and the credentials
commands.

## Adding a target

1. Create a package with the parts in [the table above](#the-shape-they-share). Start from the one
   whose platform is most like yours.
2. Give it its own commands, so it's useful without `bh release`.
3. Add it to `bh release`: a file in `tasks/release/` with its
   [`target`](images-and-releases.md#tasksreleasetargetgo), an entry in `targets`, and its rule in
   `ResolveTarget`. The commands and canary mode need no change. If it needs a setting the others don't
   have, add that to `targetFlags`, and name the target in the help of `--target`.
4. Add a scenario to the [real-cloud tests](tests-and-tooling.md#testenv).
