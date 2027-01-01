# ECS helpers

`bh ecs` deploys a new image to an Amazon ECS service and waits until it's actually running. When
a rollout fails, it shows you why the tasks stopped. It also scales services, which is how
pre-environments are switched off when idle. Source: `tasks/ecs/`.

All three commands call the `aws` CLI, which must already be signed in (environment credentials,
OIDC or a login action), and use its region unless you pass `--region`.

## Deploy an image

[`bh ecs deploy`](/reference/bh/ecs/deploy/) rolls a service out with a new image:

```sh
bh ecs deploy -c prod -s api -i 123456789012.dkr.ecr.us-east-1.amazonaws.com/api:main__1a2b3c4d-42
```

**How it works**

1. `aws ecs describe-services` finds the task definition the service runs now.
2. `aws ecs describe-task-definition` fetches it, with its tags.
3. The image of one container is replaced, and the fields ECS won't accept back
   (`taskDefinitionArn`, `revision`, `status`, `registeredAt`, …) are removed. Everything else
   (CPU, memory, environment, sidecars, tags) stays exactly as it was.
4. `aws ecs register-task-definition` registers that as a new revision. The JSON goes through a
   temporary file, not the command line.
5. `aws ecs update-service --task-definition <new> --force-new-deployment` starts the rollout.
6. Unless you pass `--wait=false`, it then [waits for the rollout](#how-waiting-works).

**Which container:** with one container in the task definition, that one. With several (an app
plus a log router, say), the one named like the service, or the one given with `--container`
(`CONTAINER_NAME`). If neither matches, it stops before changing anything and lists the
containers.

**Output:** the new task definition ARN on stdout. Progress goes to stderr:

```text
api: repo/api:main__0f9e8d7c-41 -> repo/api:main__1a2b3c4d-42
api: registered api:18
api: waiting for ECS to start the deployment
api: 0/2 running, 2 pending
  event: (service api) has started 2 tasks: (task 7c1e...) (task 9b2f...).
api: 2/2 running, 0 pending
```

## How waiting works

`deploy` (and [`bh ecs wait`](/reference/bh/ecs/wait/), for rollouts started elsewhere, such as by
Terraform) polls `describe-services` every 10 seconds and follows the deployment of the new task
definition:

| What ECS shows | Result |
| --- | --- |
| `rolloutState: COMPLETED` | Done, exit `0` |
| No rollout state (some deployment types), and the deployment is the only one left with all its tasks running | Done, exit `0` |
| `rolloutState: FAILED` (the [deployment circuit breaker](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/deployment-circuit-breaker.html) stopped it) | Failed, exit `1`, with ECS's reason |
| The deployment is no longer the primary one, or it's gone after having appeared | Rolled back, exit `1` |
| The deployment hasn't appeared yet | Still starting. Gives up after 2 minutes |
| The service is draining or inactive | Failed, exit `1` |
| A status read fails (AWS doesn't answer, say) | Tried again at the next check. Gives up after 5 in a row, exit `1` |
| `--timeout` (default `15m`) passes | Gave up, exit `1` |

While waiting, new **service events** are printed as they appear ("unable to place a task",
"failed container health checks", …), along with the running and pending counts whenever they
change. Events from before the deploy aren't repeated.

**When it fails,** it lists up to five recently stopped tasks of the new revision with their
`stoppedReason` and each container's exit code and reason:

```text
Recently stopped tasks:
  4f2a9c...: Essential container in task exited
    container api: exit code 1
  8d1b7e...: CannotPullContainerError: pull image manifest has been retried 5 time(s)
    container api
```

That is usually the actual error: a crash on start, a failing health check, or an image that can't
be pulled. You no longer have to go to the ECS console to find out why a deploy didn't work.

Turning on the deployment circuit breaker (with rollback) on your services makes failures
quicker to detect. Without it, ECS keeps retrying failing tasks and the deploy only fails at
`--timeout`.

## Scale a service

[`bh ecs scale --count N`](/reference/bh/ecs/scale/) sets the desired count and waits until that many
tasks are running (or, for `0`, until they've all stopped):

```sh
bh ecs scale -c staging -s api-prestaging --count 0
```

Scaling doesn't start a deployment, so the wait compares the service's running count with `N`. If
something else changes the desired count while it waits, it fails rather than waiting for a number
that won't come.

## Pipeline variables

| Variable | Flag | Meaning |
| --- | --- | --- |
| `CONTAINER_CLUSTER` | `--cluster`, `-c` | ECS cluster name or ARN |
| `CONTAINER_SERVICE` | `--service`, `-s` | ECS service name or ARN |
| `CONTAINER_NAME` | `--container` | Container to update, for task definitions with several |

The region comes from the `aws` CLI's configuration (`AWS_REGION`, the profile) unless you pass
`--region`.

**Completion:** with [shell completion](../guides/shell-completion.md) set up, `--cluster` completes
from `aws ecs list-clusters` and `--service` from the services of the cluster already typed. It
gives up quietly after 2 seconds if AWS can't be reached.
