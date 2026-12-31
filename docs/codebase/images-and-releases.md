# Images and releases

`tasks/docker` names, tags and pushes images. `tasks/release` combines it with the
[deploy targets](deploy-targets.md) into one pipeline workflow. What the commands do is in
[Docker helpers](../helpers/docker.md) and [Release helpers](../helpers/release.md).

## tasks/docker

The package separates **deciding** from **doing**. The functions that decide (`ParseRegistry`,
`PlanLogin`, `TagName`, `ExpandTags`) run nothing, so you can call and test them without Docker or a
cloud.

### `tasks/docker/registry.go`

Everything about registries, with no side effects:

- [`ParseRegistry`](/code/tasks/docker/#func-parseregistry) turns a URI into a
  [`Registry`](/code/tasks/docker/#type-registry). The host alone shows which cloud it is, along with
  the ECR region or the Azure registry's name. ECR Public has no region, so `Region` is empty for it.
  `--provider` is only a check on the host: if they disagree, that's an error, except `generic`, which
  asks for a plain username and password.
- [`PlanLogin`](/code/tasks/docker/#func-planlogin) returns a
  [`LoginPlan`](/code/tasks/docker/#type-loginplan): the login command and, if it needs a password,
  either the password or the command that prints a short-lived one.
- [`CIRegistryCredentials`](/code/tasks/docker/#func-ciregistrycredentials) finds the credentials
  GitLab and GitHub give a job for their own registries.

To support another cloud's registry, add a provider constant, its host in `ParseRegistry` and
`expectedHost`, and its login in `PlanLogin`.

### `tasks/docker/docker.go`

The group's `Command`, and logging in. `loginFlags.login` is shared by `bh docker login` and
`push --login`. In order, it:

1. parses the registry
2. takes the password from `DOCKER_REGISTRY_PASSWORD`, or from stdin with `--password-stdin`
3. for a registry that isn't one of the clouds', falls back to the CI platform's own credentials if
   neither a username nor a password was given
4. makes the plan, and carries it out with `runLogin`

`runLogin` passes a password only through stdin, because `execx` logs every argument. `loginCmd` is
the command, and `providerFlag` and `registryFlag` add flags that other commands share. `getenv` is a
variable so tests can replace it.

### `tasks/docker/tag.go`

Generated tags such as `feature-login__1a2b3c4d-42`. The build job and the deploy job each work the
tag out for themselves, so nothing has to be passed between them. That only works if the same
pipeline always gives the same tag:

- [`TagName`](/code/tasks/docker/#func-tagname) builds it from
  [`TagInputs`](/code/tasks/docker/#type-taginputs), and
  [`ValidateTag`](/code/tasks/docker/#func-validatetag) checks it against Docker's rules.
- [`TagFlags.Resolve`](/code/tasks/docker/#func-tagflags-resolve) finds the inputs: flags first, then
  the CI variables, then git. Only a local build can be marked `-dirty`. In CI, steps often change
  files before the build, and the tag would differ from job to job.

`gitOutput` and `first` are helpers, and `tagNameCmd` is `bh docker tag-name`.

### `tasks/docker/push.go`

- **Names.** `SourceRef` adds `:latest` to a bare local name, `DefaultName` takes the repository name
  from the source image, and `lastSegment` keeps a port in the host from being read as a tag.
- **[`ExpandTags`](/code/tasks/docker/#func-expandtags)** replaces `auto`, drops repeats and checks each
  tag. The generated tag comes from a function, so git only runs if `auto` is used.
- **[`ImageFlags`](/code/tasks/docker/#type-imageflags)** are the flags that name an image.
  `Register` adds them, for pushing or for deploying, and `Resolve` turns them into an
  [`Image`](/code/tasks/docker/#type-image). `bh release deploy` uses the same two, which is why it
  finds the image `push` pushed.
- **[`NewPushCmd`](/code/tasks/docker/#func-newpushcmd)** builds the push command. `bh release push`
  is the same command with login on by default. Each reference is printed to stdout once it's pushed.
- **`completeLocalImages`** completes `--source`, and gives up quietly after 1.5 seconds.

### Tests

`tasks/docker/docker_test.go` covers the deciding functions, and `tasks/docker/command_test.go` runs
the commands against fake `docker`, `aws`, `az`, `gcloud` and `git`.

## tasks/release

Three commands, kept thin on purpose
([decision 001](../decisions/001-ship-containers-with-layered-bh-commands.md)): the package decides
*which* building block to call and with what, and the building blocks do the work.

### `tasks/release/release.go`

The commands, and what they need for any target.

**Choosing the target.** [`ResolveTarget`](/code/tasks/release/#func-resolvetarget) is a plain function
that returns `ecs`, `aca` or `k8s`. An explicit `DEPLOY_TARGET` wins. Then a kubeconfig context means
Kubernetes. Otherwise the registry's cloud decides.

**Shared settings.** `targetFlags` holds what deploy and cleanup need for any target:

- `register` takes the flags from the target packages (`ecs.AddTargetFlags`, `aca.AddGroupFlag`,
  `kubernetes.AddScopeFlags`), then rewrites the help of the ones several targets share. `ecs.Target`
  carries the service name for all three.
- `resolve` picks the target, then runs its `check`.

**Commands.** `pushCmd` is Docker's push with other help. `deployCmd` resolves the image and the target
before it changes anything, then opens the target's service and ships the image to it. `cleanupCmd`
opens the service and scales it to 0. Neither knows which target it's working with.

### `tasks/release/target.go`

What the commands know about a target. `targets` lists them, and each `target` has:

| Field | What it does |
| --- | --- |
| `name` | Its `DEPLOY_TARGET` value |
| `check` | Makes sure its settings are all there, naming both the flag and the variable for one that's missing |
| `open` | Connects, and returns a `service` |

A `service` is the one thing a release changes. It has `deploy`, `toZero`, and `close`, which removes
anything `open` left on disk.

**`ship`** is the deploy for every target, and holds the one rule of canary mode that doesn't depend on
the platform. The service is a pre-environment that sits at 0 tasks, so `deploy` scales it up, and if
the deploy fails, `ship` scales it back to 0. It uses a fresh context for that (`zeroTimeout`, five
minutes), because the deploy's may be the one that just timed out. If scaling back fails too, that's
logged, and the deploy's own error is still the one returned.

### `tasks/release/ecs.go`, `tasks/release/aca.go` and `tasks/release/k8s.go`

A target each: its `check`, its `open`, and a function that makes the `service` from a client, which is
what tests call with a fake one. They differ in how a canary is scaled up, and in what 0 means:

| Target | Scaled up | Scaled to 0 |
| --- | --- | --- |
| ECS | Before the deploy, by its own call | The service's desired count |
| Container Apps | In the same update as the image | The minimum replicas |
| Kubernetes | Before the image changes, inside `Client.Deploy` | The deployment's replicas |

`k8s.go` also gets access to the cluster. `kubeClient` uses the kubeconfig context if there is one. If
not, it fetches the AKS or EKS credentials into a temporary directory, which `close` deletes.
`managedCluster` describes that AKS or EKS cluster. For EKS the region is `--region`, or else the private ECR
registry's. Cleanup can run without a registry, and then it's the `aws` CLI's own.

### Tests

`tasks/release/release_test.go` covers `ResolveTarget`, the settings each target needs, `ship`, and
canary mode with fake clients. `tasks/release/command_test.go` runs the commands. The
[real-cloud tests](tests-and-tooling.md#testenv) run them against AWS and Azure.
