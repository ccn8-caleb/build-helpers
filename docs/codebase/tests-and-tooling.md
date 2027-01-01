# Tests, scripts and workflows

Everything that checks, builds and releases `bh`. The strategy behind the tests is in
[Architecture](../development/architecture.md#testing).

## internal/clitest

`internal/clitest/clitest.go` lets a test run a command the way a pipeline does, against fake tools.

- [`New`](/code/internal/clitest/#func-new) empties the environment and points `PATH` at an empty
  directory, so a test can't reach a real cloud CLI. Everything is put back afterwards.
- [`Env.On`](/code/internal/clitest/#func-env-on) adds an answer: when `aws` is called with these words,
  print this and exit with that. Each answer is a small directory of files. The first that matches is
  used, and one marked `Once` is then removed, which is how a test describes a rollout that changes over
  time.
- `fake` is the shell script behind every fake tool (`install` puts it in place). It records the call
  and its stdin, then looks for an answer. A call nothing matches fails loudly, with exit code 127.
- [`Env.Run`](/code/internal/clitest/#func-env-run) runs the command through `cli.Execute`, and returns
  the exit code, stdout and stderr. `RunStdin` adds stdin.
- `MustCall`, `MustNotCall` and `Expect` check what happened, and print every call made when they fail.
  `Calls` and `Called` return the calls themselves.

It changes the process's environment, so tests that use it can't run in parallel with each other, and it
needs a POSIX shell. `internal/clitest/clitest_test.go` tests the fakes themselves.

## testenv

The real-cloud tests: they create an environment, release to it with `bh`, and destroy it. They cost
money and are only run by hand. Setup and costs are in
[Reference environments](../guides/reference-environments.md).

### `testenv/e2e/e2e_test.go`

`TestMain` builds `bh` once. `TestAWS` and `TestAzure` then read the environment's Terraform outputs
(`outputs`, which skips the test if there are none), build and push two images (`buildImages`, `push`),
and call `scenarios` for each target. Those are four deploys, good and bad, and a cleanup, configured
only through pipeline variables. Two checks matter most:

- `notTimedOut`: a bad deploy has to fail because `bh` recognised the problem, not because time ran
  out.
- `wantCount`: the pre-environment has to be at 1 or 0 according to the cloud or the cluster, whatever
  `bh` printed. Each `target` has a `count` command that reads it (`deploymentCount` for both
  clusters).

`scaledBack` is the check after a failed canary: the log says so, and the count is 0.

The cleanup runs while the good canary is still up. After a failed canary there would be nothing left
for it to scale down.

On Container Apps, `rejectedImage` then deploys an image Azure refuses at update time, to the
pre-environment and to the main app. Each must have its previous image again, and the main app must
still scale. `unfinishedUpdate` scales the pre-environment to 0 while Azure is still updating it: after a
canary whose time ran out, and during an update something else started.

`kubeconfig` and `applyManifest` prepare a cluster, `otherRegion` picks a region the EKS cluster isn't
in, and `run` and `with` are helpers.

### `testenv/e2e/aca_test.go`

What only Container Apps can show, after the scenarios. Two use the pre-environment. `pinnedTraffic` pins
its traffic to its current revision, where `bh` must refuse to deploy unless it gets `--allow-no-traffic`,
then runs the command `bh` suggests and deploys again. `scalePinned` has `bh` scale such an app to 0,
which must fail, and compares the minimum of each revision (`pinnedApp`). `stillRunning` counts their
replicas at the very end, then runs the commands `bh` prints to stop them.

The rest uses the main app. `waitApart` deploys and waits as two commands. `twoContainersScaling` adds a
sidecar and a scale rule through `az rest`, then compares the app's template (`acaTemplate`) before and
after each deploy: only one image may differ. The sidecar is the first container, so a deploy that took the
first one would be caught. `load` is the light traffic that makes the app scale out. `idleAndWake` runs
after everything else but `stillRunning`, once the app has had time to go idle.

`acaShow`, `acaLatest`, `acaReplicas` and `revisionReplicas` read the app with `az`, and `acaChange` changes
it. `eventually` repeats a check until it's true or its time is up.

### `testenv/e2e/local_test.go`

`TestLocal` runs `scenarios` on the kind cluster that `make e2e-local` creates, with the images loaded into
it instead of pushed. `autoscaler` then installs metrics-server, puts autoscalers on both deployments
(`testenv/k8s/autoscalers.yaml`), and checks that `bh` and the autoscaler don't undo each other's replica
counts.

### `testenv/e2e/gitops_test.go`

`gitops` installs infra-nexus's GitOps layer on a cluster, then checks it from outside: HTTP must
redirect, and HTTPS must answer with a value from the cloud's secret store. `mapOutput` and
`pinnedCluster` prepare the settings and pin the commit. `waitForFlux` waits for every Kustomization
the cluster has, so the test doesn't depend on infra-nexus's names for them. `gatewayAddress` waits for
the load balancer, and `retryGet` keeps trying while DNS catches up.

`publicCertificate` runs after that, on AKS only. It patches Flux's gateway Kustomization twice: first for
the hostname, and, once that resolves, for the Let's Encrypt staging certificate.

### The rest of `testenv`

| File | What it is |
| --- | --- |
| `testenv/e2e/doc.go` | The package comment. The tests are behind the `e2e` build tag, so `go test ./...` never runs them |
| `testenv/e2e/images/good/Dockerfile` | An image that works |
| `testenv/e2e/images/crash/Dockerfile` | An image that prints an error and exits with code 3 |
| `testenv/k8s/app.yaml` | The deployment and its pre-environment that both clusters run |
| `testenv/k8s/autoscalers.yaml` | A HorizontalPodAutoscaler for each of them, for the local test |
| `testenv/delete-load-balancers.sh` | Before an EKS cluster is destroyed: stops Flux, then deletes the Gateways and load balancers, which Terraform doesn't know about and which would block deleting the network |
| `testenv/delete-task-definitions.sh` | After an ECS environment is destroyed: deletes the task definition revisions `bh` registered |
| `testenv/.gitignore` | Leaves out Terraform's state and the infra-nexus checkout |
| `testenv/aws/.terraform.lock.hcl`, `testenv/azure/.terraform.lock.hcl`, `testenv/bootstrap/aws/.terraform.lock.hcl`, `testenv/bootstrap/azure/.terraform.lock.hcl` | Left over from when the environments' Terraform was in this repository. It's in [infra-nexus](https://github.com/ccn8-caleb/infra-nexus) now, and nothing reads these |

### `testenv/cmd/baoenv/main.go`

Runs a command with short-lived cloud credentials from an OpenBao server, for running the tests
without your own sign-in. `newBao` and `call` are a small API client. `run` gets the credentials,
puts them in the command's environment (`AWSEnv`, `AzureEnv`, `environ`), runs it (`runCommand`) and
always revokes them afterwards (`revoke`), though AWS credentials stay valid until they expire.
`cleared` lists variables that would point the tools at other credentials. On Azure, `azLogin` signs
`az` in within a temporary directory, retrying while the new secret takes effect.

It isn't part of `bh`, and nobody else needs it to work on this repository.
`testenv/cmd/baoenv/main_test.go` tests it against a fake server.

## Makefile

`Makefile` has a target for each development task:

| Target | What it does |
| --- | --- |
| `build`, `install`, `clean` | Build `bin/bh`, install it, remove build output |
| `check` | `vet`, then `cover`: the main CI checks. `test` runs the tests without coverage, and `fmt` formats the code |
| `docs`, `docs-export` | Preview this site, or export it to `_site/` |
| `testenv-fetch`, `testenv-check` | Fetch infra-nexus at the commit in `NEXUS_REF`; validate it and compile the real-cloud tests. No cloud account needed |
| `e2e-local` | The release scenarios and the autoscaler checks on a throwaway kind cluster. Free |
| `testenv-aws-up`, `e2e-aws-test`, `testenv-aws-down` (and `azure`) | Create an environment, test it, destroy it. **Billed** |
| `e2e-aws`, `e2e-azure` | All three, destroying the environment even if the tests fail (`testenv-aws-cycle` does the work). With `E2E_SECRETS=openbao`, under [`baoenv`](#testenvcmdbaoenvmaingo). **Billed** |

## tools

`tools/coverage.sh` runs every test with coverage, and fails if the total is below the number in
`tools/coverage-floor`.

## .github/workflows

| Workflow | Runs on | What it does |
| --- | --- | --- |
| `.github/workflows/docs.yml` | Every push and pull request to `development` and `master` | **check** runs the change-file check, formatting, vet, tests and `testenv-check`, through the `bh` being checked. On `master` only, **build** and **deploy** publish this site, and **tag** tags the release |
| `.github/workflows/release.yml` | A pull request from `development` into `master` | Turns the change files into a version and changelog entry, commits that to `development`, comments with the entry, and checks the result. See [Releasing](../development/releasing.md#cutting-a-release) |
| `.github/workflows/e2e.yml` | By hand | The real-cloud tests. It signs in through OIDC, with no stored secrets, and destroys the environment in a step that always runs |

Each workflow can only read the repository by default. A job that needs more, such as the one that
pushes the tag, asks for it itself.
