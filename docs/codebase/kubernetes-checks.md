# Kubernetes checks and Jobs

The half of `tasks/kubernetes` that waits, runs Jobs and checks manifests. Deploying is on
[Deploy targets](deploy-targets.md#taskskubernetes-deploys), and what the commands do is in
[Kubernetes helpers](../helpers/kubernetes.md).

## The group and rollout waits

`tasks/kubernetes/kubernetes.go` has the group's `Command` and `bh k8s rollout-wait`.

`rolloutWaitCmd` starts one `kubectl rollout status` per resource, all at once. Each runs in its own
goroutine, with its output captured by `execx.Combined`. A mutex guards the printing, so each
resource's output appears as one block, and the list of failures. All of them finish before the
command fails.

Its `--namespace` and `--context` are its own flags. Unlike the other commands' they don't read
`KUBE_NAMESPACE` and `KUBE_CONTEXT`.

Three helpers: `kubectlScope` builds the namespace and context arguments for the whole package,
`normalizeWorkload` makes `deploy/api` and `deployment.apps/api` the same, so completion doesn't
suggest what you've already typed, and `indent` indents output.

`tasks/kubernetes/kubernetes_test.go` covers `normalizeWorkload` and the image rules below.

## Completion

`tasks/kubernetes/complete.go` asks the cluster for names. `kubectlNames` gives up after 1.5 seconds
and returns nothing on any error, so Tab never hangs. `filterPrefix` keeps what matches so far.

## Jobs

`tasks/kubernetes/job.go` is `bh k8s job-run`: create a Job, wait for it, show its logs.

[`Client.RunJob`](/code/tasks/kubernetes/#func-client-runjob) is the flow:

1. `kubectl create --dry-run=client` reads the manifest, so `bh` needs no YAML parser here and accepts
   whatever `kubectl` does. [`SingleJob`](/code/tasks/kubernetes/#func-singlejob) checks that there's
   exactly one Job in it.
2. A Job with a fixed name is deleted first, since a Job's spec can't be changed in place.
3. The Job is created, and `waitJob` waits for it with the
   [loop the deploys use](foundations.md#internalworkloadwaitgo).
   [`JobProgress`](/code/tasks/kubernetes/#func-jobprogress) judges it by its conditions rather than
   its counts, because a failed pod may still be retried. A pod that can't start (`FatalReasons`)
   ends the wait at once, unless `--fail-fast=false`.
4. On success, `succeededLogs` returns the logs for stdout. On failure, `failedLogs` prints the last
   lines of up to three pods.

Pods are found by the Job's UID, not its name, so pods left from an earlier run of the same Job don't
count. `started` skips pods that never ran, which have no logs, and `exitSummary` says how a failed
pod's containers ended.

`tasks/kubernetes/job_test.go` covers the plain functions.

## Image references

`tasks/kubernetes/images.go` is `bh k8s image-lint`.
[`LintImages`](/code/tasks/kubernetes/#func-lintimages) reads YAML as **text**, line by line,
looking for `image:`. That gives exact line numbers, and works on Helm templates, which aren't valid
YAML; templated values are skipped. [`CheckImage`](/code/tasks/kubernetes/#func-checkimage) judges
one reference: a digest is always fine, and otherwise it needs a tag other than `latest`.
`yamlFiles` finds the files, and a [`Finding`](/code/tasks/kubernetes/#type-finding) prints as
`file:line: image: problem`.

## Manifest validation

`tasks/kubernetes/validate.go` is `bh k8s validate`, which runs `kubeconform`.

- [`FindManifests`](/code/tasks/kubernetes/#func-findmanifests) sorts what it finds into three
  lists: a directory with a kustomization file is rendered and checked whole, and its own files
  aren't checked one by one, since patches aren't complete objects. A Kustomize Component can't be
  rendered alone, so it's only counted. Any other YAML file is checked as it is. `isKustomization`
  and `isComponent` tell them apart.
- `validateCmd` runs each Kustomize directory as a [step](steps-and-reports.md#internalsteps), then all
  the plain files as one more, and fails only after all of them.
- `kubeconformArgs` builds the flags. It names kubeconform's default schema location explicitly,
  because giving any other one would replace it.
- [`ValidCount`](/code/tasks/kubernetes/#variables) picks the counts from kubeconform's summary line.

`tasks/kubernetes/validate_test.go` covers finding files, the flags and the output.

## Custom resource schemas

`tasks/kubernetes/crdschema.go` is behind `validate --crd`. Kubeconform knows only the built-in kinds,
so [`CRDSchemas`](/code/tasks/kubernetes/#func-crdschemas) turns CustomResourceDefinitions into JSON
schemas:

1. It splits each file at its `---` lines, and `writeCRDSchemas` skips the documents that aren't CRDs.
2. It writes a schema for each version, in the layout
   [`CRDSchemaLocation`](/code/tasks/kubernetes/#func-crdschemalocation) describes to kubeconform.

`strictSchema` is the interesting part. A CRD's schema lets unknown fields through, so a misspelt field
would pass. This closes every object that lists its properties, unless the CRD says it takes others,
and does the same for nested ones. It also turns Kubernetes' own extensions into plain JSON schema. It
leaves `allOf`, `anyOf`, `oneOf` and `not` alone: their branches add rules about fields declared
elsewhere, so closing them would reject valid resources. `copyMap` keeps it from changing its input.

`tasks/kubernetes/crdschema_test.go` covers the conversion.

## Command tests

`tasks/kubernetes/command_test.go` runs the group's commands, deploys included, against a fake
`kubectl`.
