# Using bh in GitLab CI/CD

`bh` reads GitLab's predefined variables (`CI_COMMIT_REF_NAME`, `CI_COMMIT_SHA`,
`CI_PIPELINE_IID`, `CI_REGISTRY*`) as readily as GitHub's, so the same commands work in both. This
guide builds a complete container release to Amazon ECS with [`bh release`](../helpers/release.md).

## Installing bh in a job

`bh` installs with Go. In a job image that has Go, Docker and the `aws` CLI:

```yaml
.bh:
  before_script:
    - go install github.com/ccn8-caleb/build-helpers/cmd/bh@v0.1.4
    - export PATH="$PATH:$(go env GOPATH)/bin"
```

Pin a release while `bh` is in alpha, so a new release can't change a pipeline under you. To avoid
installing in every job, build an image with `bh` already in it.

## AWS credentials

The `aws` CLI reads its own configuration, so `bh` needs nothing extra. Either:

- **OIDC (recommended):** no stored keys. GitLab issues a token per job, and the CLI exchanges it
  for a role's credentials. Create an IAM role that trusts your GitLab instance, then:

  ```yaml
  .aws:
    id_tokens:
      AWS_ID_TOKEN:
        aud: sts.amazonaws.com
    variables:
      AWS_ROLE_ARN: arn:aws:iam::123456789012:role/gitlab-deploy
      AWS_WEB_IDENTITY_TOKEN_FILE: /tmp/aws-web-identity-token
      AWS_REGION: us-east-1
    before_script:
      - echo "$AWS_ID_TOKEN" > "$AWS_WEB_IDENTITY_TOKEN_FILE"
  ```

- **Access keys:** set `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and `AWS_REGION` as masked
  CI/CD variables. Use [environment-scoped](https://docs.gitlab.com/ci/environments/#limit-the-environment-scope-of-a-cicd-variable)
  variables to give staging and production different keys.

## A release pipeline

This pipeline ships one service (`api`) through a **pre-staging** canary, then **staging**. On
`main` it does the same through **pre-production** and **production**, with production behind a
manual button. Pre-environments are ECS services kept at 0 tasks when idle (see
[canary pre-environments](../helpers/release.md#canary-pre-environments)).

```yaml
stages: [build, deploy, cleanup]

variables:
  DOCKER_REGISTRY_URI: $ECR_REGISTRY          # CI/CD variable: 123456789012.dkr.ecr.us-east-1.amazonaws.com
  SOURCE_IMAGE: myapp-api                     # what docker compose build names the image
  DEST_IMAGE: myapp-api
  TAG: auto                                   # the generated tag, the same in every job

.release:
  image: registry.example.com/ci/docker-aws-go:latest   # Go, Docker and the aws CLI
  extends: [.aws]
  before_script:
    - !reference [.aws, before_script]
    - go install github.com/ccn8-caleb/build-helpers/cmd/bh@v0.1.4
    - export PATH="$PATH:$(go env GOPATH)/bin"

# Build, push, and deploy to the pre-environment as a canary.
build+predeploy:
  extends: .release
  stage: build
  environment: { name: pre-$ENV, action: start }
  variables:
    CONTAINER_CLUSTER: myapp-pre-$ENV
    CONTAINER_SERVICE: myapp-api
    DEPLOYMENT_MODE: canary
  script:
    - docker compose build
    - bh release push
    - bh release deploy

# Deploy the same image to the real environment.
deploy:
  extends: .release
  stage: deploy
  environment: { name: $ENV }
  needs: [build+predeploy]
  variables:
    CONTAINER_CLUSTER: myapp-$ENV
    CONTAINER_SERVICE: myapp-api
  script:
    - bh release deploy

# Switch the pre-environment off again.
cleanup:
  extends: .release
  stage: cleanup
  environment: { name: pre-$ENV, action: stop }
  needs: [deploy]
  variables:
    CONTAINER_CLUSTER: myapp-pre-$ENV
    CONTAINER_SERVICE: myapp-api
  script:
    - bh release cleanup

workflow:
  rules:
    - if: $CI_COMMIT_BRANCH == "staging"
      variables: { ENV: staging }
    - if: $CI_COMMIT_BRANCH == "main"
      variables: { ENV: production }
```

To gate production behind a button, add a rule to the `deploy` job:

```yaml
deploy:
  rules:
    - if: $ENV == "production"
      when: manual
    - when: on_success
```

**What happens:**

1. `build+predeploy` builds the image, pushes it as `myapp-api:staging__1a2b3c4d-42`, scales
   `myapp-pre-staging/myapp-api` to 1 task and deploys it there. If that rollout fails, the
   pre-environment is scaled back to 0 and the pipeline stops. The broken image never reaches
   staging.
2. `deploy` computes the same tag (same pipeline) and deploys it to `myapp-staging/myapp-api`,
   waiting until it's running.
3. `cleanup` scales the pre-environment back to 0.

If a rollout fails, the job log shows the service events and why the tasks stopped. See
[how waiting works](../helpers/ecs.md#how-waiting-works).

## Use a secret from OpenBao, AWS or Azure

A job can read a secret from a store with its own ID token, so none is stored in CI/CD variables. [Give a pipeline step
its secrets](secrets.md) has the setup and the job for each store.

## Several services

When one build produces several images (an API, a worker, a web client), repeat the commands per
service. Only the names change:

```yaml
  script:
    - docker compose build
    - |
      for svc in api worker web; do
        bh release push   --source "myapp-$svc" --name "myapp-$svc"
        bh release deploy --name "myapp-$svc" --service "myapp-$svc"
      done
```

Services in different clusters can set `--cluster` per service in the same way.

## Deploying to Azure Container Apps

The same pipeline deploys to Container Apps when the registry is an Azure Container Registry. Set
the app's resource group instead of a cluster:

```yaml
variables:
  DOCKER_REGISTRY_URI: myregistry.azurecr.io
  CONTAINER_GROUP: myapp-$ENV-rg          # no CONTAINER_CLUSTER: Azure without a cluster means Container Apps
  CONTAINER_SERVICE: myapp-api            # the container app's name
```

Install `bh@v0.1.5` or later, and sign `az` in before `bh` runs. With OIDC (a federated credential
on an app registration that trusts your GitLab instance):

```yaml
.azure:
  id_tokens:
    AZURE_ID_TOKEN:
      aud: api://AzureADTokenExchange
  before_script:
    - az login --service-principal -u "$AZURE_CLIENT_ID" --tenant "$AZURE_TENANT_ID" --federated-token "$AZURE_ID_TOKEN"
    - az account set --subscription "$AZURE_SUBSCRIPTION_ID"
```

`bh release push` then logs in to the registry with `az acr login`. The pre-environment works the
same way, with one difference: [`cleanup`](../helpers/release.md#canary-pre-environments) scales
the app to zero rather than stopping it.

## Deploying to Kubernetes (AKS, EKS)

The same pipeline deploys to a Kubernetes deployment, with `CONTAINER_SERVICE` as the deployment's
name and `KUBE_NAMESPACE` for its namespace. Install `bh@v0.1.6` or later.

- **AKS:** an Azure registry plus `CONTAINER_CLUSTER` and `CONTAINER_GROUP` means AKS. Sign `az` in
  as in [Deploying to Azure Container Apps](#deploying-to-azure-container-apps). If the cluster uses
  Microsoft Entra ID sign-in, install `kubelogin` in the job image.
- **EKS:** set `DEPLOY_TARGET: k8s` and `CONTAINER_CLUSTER`. The region comes from the
  private ECR registry. With any other registry, set `AWS_REGION`.

```yaml
variables:
  DEPLOY_TARGET: k8s
  CONTAINER_CLUSTER: myapp-eks
  KUBE_NAMESPACE: myapp-$ENV
  CONTAINER_SERVICE: myapp-api
```

`bh` fetches the cluster's credentials into a temporary kubeconfig for each command, so jobs need no
kubeconfig of their own. If the runner already has cluster access (for example the GitLab agent for
Kubernetes), set `KUBE_CONTEXT` to its context instead, and `bh` uses that.

## Using GitLab's container registry

With `DOCKER_REGISTRY_URI: $CI_REGISTRY_IMAGE`, `bh` logs in with the job's own
`CI_REGISTRY_USER` and `CI_REGISTRY_PASSWORD`, so no credentials are needed. A GitLab registry isn't
on a cloud provider, so set `DEPLOY_TARGET: ecs` for `bh release deploy`. ECS then needs
[private registry authentication](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/private-auth.html)
(`repositoryCredentials` in the task definition) to pull the image.
