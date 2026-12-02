# Docker helpers

`bh docker` logs in to container registries on any cloud, generates image tags that every job in a
pipeline agrees on, and pushes built images. It works the same in GitLab CI/CD, GitHub Actions and
on your machine. Source: `tasks/docker/`.

These are the building blocks for shipping containers. A later release adds `bh release`, which
runs them together with a deploy step from one set of pipeline variables.

## Pipeline variables

Every setting a pipeline would repeat in each job can come from an environment variable instead of
a flag. Set them once as CI/CD variables, and an explicit flag still overrides them.

| Variable | Flag | Used by | Meaning |
| --- | --- | --- | --- |
| `DOCKER_REGISTRY_URI` | `--registry` | `login`, `push` | Registry, optionally with a path: `123456789012.dkr.ecr.us-east-1.amazonaws.com`, `ghcr.io/acme` |
| `SOURCE_IMAGE` | `--source` | `push` | The locally built image, e.g. the name `docker compose build` gave it |
| `DEST_IMAGE` | `--name` | `push` | Repository name under the registry. Defaults to the source image's name |
| `TAG` | `--tag` | `push` | Tags to push, comma-separated. Defaults to `auto`, the [generated tag](#generated-tags) |
| `HOST_PROVIDER` | `--provider` | `login`, `push` | Optional check: `aws`, `azure`, `gcp` or `generic`. Detected from the registry otherwise |
| `DOCKER_REGISTRY_USERNAME` | `--username` | `login`, `push` | Username, for registries that aren't on a cloud provider |
| `DOCKER_REGISTRY_PASSWORD` | none | `login`, `push` | Password for those registries. Read from the environment only, never a flag |

Cloud credentials are deliberately **not** on this list. Each cloud's CLI reads its own standard
variables (`AWS_ACCESS_KEY_ID`, …) or, better, short-lived OIDC credentials from a login action. See
[Log in to a registry](#log-in-to-a-registry).

## Generated tags

[`bh docker tag-name`](/reference/bh/docker/tag-name/) prints a tag for the current commit:

```text
<branch-slug>__<sha8>[-dirty][-<build>]

feature-login__1a2b3c4d-42      GitLab or GitHub pipeline 42 on branch feature/Login
main__1a2b3c4d                  a local build on main
main__1a2b3c4d-dirty            the same, with uncommitted changes
```

```sh
TAG=$(bh docker tag-name)
```

**Where the parts come from**

| Part | GitLab CI/CD | GitHub Actions | Locally |
| --- | --- | --- | --- |
| Branch or tag | `CI_COMMIT_REF_NAME` | `GITHUB_HEAD_REF` on pull requests, else `GITHUB_REF_NAME` | `git rev-parse --abbrev-ref HEAD` |
| Commit | `CI_COMMIT_SHA` | `GITHUB_SHA` | `git rev-parse HEAD` |
| Build | `CI_PIPELINE_IID` | `GITHUB_RUN_NUMBER` | none |

`--ref`, `--sha` and `--build` override any of them.

**Rules**

- **The branch is slugged with GitLab's `CI_COMMIT_REF_SLUG` rules:** lowercase, every character
  other than `a-z` and `0-9` becomes `-`, at most 63 characters, no leading or trailing `-`. On
  GitLab the slug therefore matches `$CI_COMMIT_REF_SLUG` exactly. A detached checkout with no
  branch name gives `detached`.
- **The commit is shortened to 8 characters,** as GitLab's `CI_COMMIT_SHORT_SHA` is.
- **The tag is the same in every job of a pipeline,** and re-running a job or workflow gives the
  same tag again. A deploy job can compute the tag the build job pushed without passing it along
  in a file or artifact.
- **`-dirty` is only added locally,** when `git status --porcelain` shows changes. CI checkouts
  are clean, and pipeline steps that rename or generate files would otherwise mark every image
  dirty. Passing `--sha` skips the check.

Outside CI and outside a git checkout, the command fails with exit `1` unless you pass `--ref` and
`--sha`.

## Log in to a registry

[`bh docker login`](/reference/bh/docker/login/) logs docker in to `--registry`, choosing the
method from the registry's host:

| Registry host | Provider | How |
| --- | --- | --- |
| `<account>.dkr.ecr.<region>.amazonaws.com` | `aws` | `aws ecr get-login-password --region <region>`, piped to `docker login --username AWS --password-stdin` |
| `public.ecr.aws` | `aws` | `aws ecr-public get-login-password --region us-east-1`, piped the same way |
| `<name>.azurecr.io` | `azure` | `az acr login --name <name>`, which configures docker itself |
| `<region>-docker.pkg.dev`, `gcr.io`, `*.gcr.io` | `gcp` | `gcloud auth print-access-token`, piped to `docker login --username oauth2accesstoken` |
| Anything else | `generic` | `docker login --username <user> --password-stdin` |

```sh
bh docker login -r 123456789012.dkr.ecr.us-east-1.amazonaws.com
bh docker login -r myregistry.azurecr.io
echo "$TOKEN" | bh docker login -r registry.example.com -u deploy --password-stdin
```

**How it works**

- **The region comes from the ECR host,** and the Azure registry name from the ACR host, so neither
  needs its own setting.
- **Cloud registries need the provider's CLI to be signed in already** (`aws`, `az` or `gcloud`).
  In GitHub Actions that's a login action such as `aws-actions/configure-aws-credentials` or
  `azure/login`. In GitLab it's the CLI's standard environment variables, or OIDC with `id_tokens`.
  `bh` never takes cloud credentials itself.
- **Passwords only travel on stdin.** Tokens from the cloud CLIs are piped straight into
  `docker login --password-stdin`, and the commands `bh` logs (`+ docker login ...`) never contain
  a secret.
- **`--provider` (or `HOST_PROVIDER`) is a safety check.** If it's set, it must agree with the
  registry host: `HOST_PROVIDER=aws` with an Azure registry is a usage error (exit `2`), which
  catches a pipeline pointed at the wrong registry. Set it to `generic` to log in to a cloud
  registry with a plain username and password instead.
- **Generic registries** take the username from `--username` or `DOCKER_REGISTRY_USERNAME`, and the
  password from `DOCKER_REGISTRY_PASSWORD` or, with `--password-stdin`, from stdin. When neither is
  set, the CI platform's own registry is handled for you:
  - **GitLab:** if the registry is `$CI_REGISTRY`, it uses `CI_REGISTRY_USER` and
    `CI_REGISTRY_PASSWORD`, which GitLab sets in every job.
  - **GitHub Actions:** for `ghcr.io` it uses `GITHUB_ACTOR` and `GITHUB_TOKEN`. GitHub doesn't
    export the token to steps on its own: add `GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}` to the
    step's `env` and grant the job `packages: write`.
- Missing credentials for a generic registry are a usage error (exit `2`). A login that runs and
  fails is exit `1`.

Docker stores the login in `~/.docker/config.json`, as `docker login` always does. On shared
runners, use a credential helper or let the job's container be discarded.

## Push an image

[`bh docker push`](/reference/bh/docker/push/) tags a locally built image under the registry and
pushes it, once per tag:

```sh
bh docker push -s myapp-api -r 123456789012.dkr.ecr.us-east-1.amazonaws.com --login
bh docker push -s myapp-api:ci -n api -t auto -t stable -r ghcr.io/acme
```

With the [pipeline variables](#pipeline-variables) set, a job needs only:

```sh
bh docker push --login
```

**How it works**

- For each tag it runs `docker tag <source> <registry>/<name>:<tag>` and then
  `docker push <registry>/<name>:<tag>`, stopping at the first failure (exit `1`).
- **The source image** defaults to its `:latest` tag when it has none, which is what
  `docker compose build` produces. A source with a tag or digest is used as given.
- **`--name`** defaults to the source's last path segment without its tag: `myapp-api` pushes to
  `<registry>/myapp-api`, and `docker.io/acme/api:dev` to `<registry>/api`. A registry with a path
  (`ghcr.io/acme`) puts the image under it: `ghcr.io/acme/api`.
- **Tags:** repeat `--tag` or comma-separate (`TAG=auto,stable`). `auto` is the
  [generated tag](#generated-tags), and it's the default. Duplicates are dropped. Every tag is
  checked against Docker's rules first (letters, digits, `_`, `.` and `-`, at most 128, not starting
  with `.` or `-`), so `-t feature/x` is a usage error (exit `2`) before anything is pushed. When
  every tag is fixed, git and CI variables aren't consulted at all.
- **`--login`** logs in first, exactly like [`bh docker login`](#log-in-to-a-registry), using the
  same `--provider` and `--username` flags.
- **Output:** stdout gets only the pushed references, one per line, so you can pipe them on. The
  output of `docker tag` and `docker push` goes to stderr.

```text
$ bh docker push -s myapp-api -r ghcr.io/acme -t auto -t stable 2>/dev/null
ghcr.io/acme/myapp-api:main__1a2b3c4d-42
ghcr.io/acme/myapp-api:stable
```

**Completion:** with [shell completion](../guides/shell-completion.md) set up, `--source` completes
from your local images, `--provider` from the provider names, and `--tag` offers `auto`, `stable`
and `latest`.

## Example: GitLab CI/CD

```yaml
variables:
  DOCKER_REGISTRY_URI: $AWS_ECR_URI     # a CI/CD variable
  SOURCE_IMAGE: myapp-api
  TAG: auto,stable

build:
  # A runner or image with docker, the aws CLI and Go.
  script:
    - go install github.com/ccn8-caleb/build-helpers/cmd/bh@v0.1.2
    - docker compose build
    - bh docker push --login            # AWS_ACCESS_KEY_ID etc. come from CI/CD variables
```

For GitHub Actions, see [Using bh in GitHub Actions](../guides/github-actions.md#build-and-push-an-image).
