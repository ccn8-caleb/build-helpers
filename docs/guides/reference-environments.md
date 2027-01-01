# Reference environments and real-cloud tests

Small, short-lived environments on AWS and Azure, with every deploy target `bh release` supports,
and an end-to-end test that runs real releases against them. Use it to check a change to `bh`
against the real clouds before releasing it.

The environments' Terraform lives in
[infra-nexus](https://github.com/ccn8-caleb/infra-nexus), under `environments/bh-e2e`,
which holds the concatn8 projects' reference Terraform. This repository holds the mechanism: the
Makefile fetches infra-nexus at one pinned commit and runs `terraform apply`, the tests,
`terraform destroy` and the clean-up (see [Where the Terraform comes from](#where-the-terraform-comes-from)).

| Cloud | Environment (in infra-nexus) | Creates |
| --- | --- | --- |
| AWS | `environments/bh-e2e/aws` | A VPC with public subnets, an ECR repository, an **ECS** Fargate cluster with a service (1 task) and its pre-environment (0 tasks), and an **EKS** cluster with one node |
| Azure | `environments/bh-e2e/azure` | A resource group, an Azure Container Registry, a **Container Apps** environment with an app (1 replica) and its pre-environment (scaled to zero), and an **AKS** cluster with one node and Microsoft Entra ID sign-in |

The Kubernetes side (a `bh-e2e` namespace with a deployment and its pre-environment) is the same
manifest on both clusters, `testenv/k8s/app.yaml`. The test applies it after fetching the cluster's
credentials with [`bh k8s kubeconfig`](../helpers/kubernetes.md#aks-and-eks-credentials).

Every resource is named `bh-e2e…` and tagged `bh-e2e`. Resources that take tags also get
`managed-by`, `env` and `owner`, the tags Kintsugi's `tf-required-tags` policy asks for: `env`
defaults to `e2e` and `owner` to `ccn8-caleb` (the `env_tag` and `owner_tag` variables). The
bootstrap templates' AWS resources get the same three, but not `bh-e2e`: they're permanent, and
`bh-e2e` is what the [leftover check](#if-an-environment-is-left-behind) looks for.

## What the test checks

For each target (ECS, EKS, Container Apps, AKS), the test pushes two images with
`bh release push`, then runs `bh release` the way a pipeline would, configured only through
pipeline variables taken from `terraform output`:

1. A canary deploy of a good image to the pre-environment succeeds.
2. A stable deploy of the same image to the main service succeeds.
3. `bh release cleanup` scales the pre-environment from 1 back to 0.
4. A canary deploy of an image that was never pushed fails (exit `1`), and the pre-environment is
   scaled back to 0.
5. A canary deploy of an image whose container exits at once fails (exit `1`), and the
   pre-environment is scaled back to 0. On ECS and Container Apps the log shows the container's exit
   code. On EKS and AKS it shows the container's own last log line.

Container Apps get more. Two use an image in a registry the apps can't pull from, which Azure
[rejects while it updates the app](../helpers/aca.md#deploy-an-image). A canary of it fails, and the
pre-environment is back on its previous image at 0. `bh aca deploy` of it on the main app fails too, and
the app can still be scaled to 0 and back to 1. Two more scale the pre-environment to 0 while Azure is
[still updating it](../helpers/aca.md#when-azure-is-still-updating-the-app): after a canary whose time ran
out, and during an update that something else started.

One more pins the pre-environment's traffic to its current revision. `bh aca deploy` must
[refuse and change nothing](../helpers/aca.md#when-the-apps-traffic-is-pinned), must deploy with
`--allow-no-traffic` without moving the traffic, and must work without the flag after the command it suggests.

The last one scales an app to 0 whose traffic is pinned to a revision with a minimum of 1.
[Only the new revision gets the 0](../helpers/aca.md#scaling-with-several-active-revisions), so `bh` must fail and
name the others. At the end of the run those must still have their replica. The commands `bh` prints must then
stop them.

The main app is then used for what the shared scenarios don't show:

- **Waiting separately:** a deploy with `--wait=false`, then `bh aca wait`.
- **Two containers and autoscaling:** the test adds a second container and an HTTP scale rule with 1 to 3
  replicas. A deploy must change one container's image and nothing else, also while the app is scaled out
  under light traffic, and after Azure rejects an image.
- **Going idle:** with a minimum of 0, the app must go down to no replicas by itself, and answer a request
  again. The cool-down takes 5 minutes, so this is checked last, after AKS.

After steps 1, 3, 4 and 5 the test reads the pre-environment's count with `aws`, `az` or `kubectl`,
so it doesn't rely on what `bh` says. On EKS, `AWS_REGION` is set to a region the cluster isn't in,
so `deploy` and `cleanup` have to take the cluster's region from the registry.

The test images are in `testenv/e2e/images/`. Targets you've turned off are skipped, as is a
whole cloud whose environment isn't up.

### On a local cluster

`make e2e-local` runs the same five scenarios on a throwaway [kind](https://kind.sigs.k8s.io) cluster. It
takes about 6 minutes, costs nothing and needs only `docker`, `kind` and `kubectl`, so run it before a
cloud run when you change anything about Kubernetes deploys. Your own kubeconfig isn't touched, and the
cluster is deleted afterwards, even if the tests fail.

It also checks `bh release` on deployments with a HorizontalPodAutoscaler, which doesn't depend on a
cloud:

- a stable deploy keeps the replica count the autoscaler chose;
- a canary succeeds while the autoscaler raises its count;
- after a cleanup or a failed canary, the pre-environment stays at 0.

The images are loaded straight into the cluster, so `bh release push`, registries and cluster credentials
are only tested in the clouds.

### The GitOps check

On each cluster, after the release scenarios, the test also bootstraps infra-nexus's GitOps layer
the way its `kubernetes/README.md` does, at the pinned commit (`eks_gitops`, `aks_gitops`):

1. It installs Flux, creates the `cluster-settings` ConfigMap from the environment's
   `flux_cluster_settings` output, and applies `kubernetes/clusters/<cluster>` with Flux's
   source pinned to the `NEXUS_REF` commit instead of the newest release. Flux installs the
   platform's modules (Envoy Gateway, cert-manager, external-secrets and what's built on them), then
   podinfo. The test waits for every Kustomization the cluster has, whatever its name, and all of
   them must get Ready within 20 minutes. If one doesn't, the log shows Flux's objects and events.
2. Through the Gateway's load balancer, plain HTTP must answer with a redirect to HTTPS.
3. Over HTTPS, with the certificate checked against the cluster's private CA, podinfo must answer
   with the message external-secrets read from the cloud's secret store (SSM Parameter Store on
   AWS, Key Vault on Azure).

It fails when infra-nexus at `NEXUS_REF` has no GitOps configuration for the cluster, or the
environment has no `flux_cluster_settings` output, so a new pin that moves them can't go unnoticed.
The environments' identities and the secrets'
stores come from infra-nexus too, so with the [bootstrap identities](#running-from-github-actions),
apply the bootstraps again from the new pin before the first run with them.

On AKS, the test then gives the Gateway a public hostname and a certificate for it from Let's Encrypt's
**staging** service, the way infra-nexus's `kubernetes/README.md` describes. The hostname is the free one
Azure gives a public IP (`bh-e2e-<run>.<region>.cloudapp.azure.com`), so it needs no domain, account or
email. The test passes when the site serves a staging certificate for that name. Browsers don't trust those,
but issuing one works the same way as a real one.

## Cost

These create billed resources. Each environment is meant to exist only for a test run, from about
15 minutes (AKS only) to just under an hour (Container Apps, or both targets of a cloud; see
[the timings](#how-long-a-run-takes)).
Rough figures, at list prices when this was written (check current pricing):

| Resource | Roughly |
| --- | --- |
| EKS control plane | $0.10 an hour |
| EKS node (`t3.large`) | $0.08 an hour |
| AKS control plane (free tier) | $0 |
| AKS node (`Standard_D4s_v4`) | $0.19 an hour |
| The Gateway's load balancer (an NLB on AWS, a standard load balancer on Azure) | $0.03 an hour |
| ECS Fargate tasks, Container Apps, registries, public IPs, the secret stores | Cents a run |

The EKS node is a `t3.large` (`TF_VAR_eks_node_instance_type` in the Makefile): the GitOps layer
needs more pods than a `t3.medium` takes (17, a limit of its network interfaces), and a
`t3.large` takes 35. The AKS node is a `Standard_D4s_v4` (`TF_VAR_aks_node_vm_size`), because AKS's own
pods reserve about 1.2 of a two-CPU node's 1.9 usable CPUs, and the GitOps layer doesn't fit in the
rest.

A run of both clouds should cost a few dollars. An environment left running costs about
**$150 a month** on AWS and **$165 a month** on Azure, so always destroy it. To skip the
Kubernetes clusters, set `enable_eks = false` or `enable_aks = false` (for example
`TF_VAR_enable_eks=false make e2e-aws`).

No NAT gateways are created: tasks and nodes get public IP addresses to reach their registries.
Terraform creates no load balancers, and its security groups allow no inbound traffic. The
[GitOps check](#the-gitops-check) is the exception: Kubernetes creates a load balancer for the
Gateway, and opens the nodes to it. On AKS it goes with the cluster. On EKS, Terraform doesn't
know about it, so `make testenv-aws-down` deletes it first (see
[If an environment is left behind](#if-an-environment-is-left-behind)).

## Running from your machine

**You need:** Go, Terraform 1.9 or later, Docker, and `kubectl`. For AWS, the `aws` CLI signed in.
For Azure, the `az` CLI signed in, plus `kubelogin` (`az aks install-cli` installs it).

**Your sign-in creates everything,** so it needs broad rights. In practice that means an
administrator of an account or subscription kept for testing:

- **AWS:** VPC, ECR, ECS, EKS, CloudWatch Logs, and IAM roles (the ECS and EKS roles are created
  by the template).
- **Azure:** Contributor on the subscription, plus the right to create role assignments (Owner,
  or User Access Administrator), because the template gives the Container App and the AKS nodes
  `AcrPull` and you `Azure Kubernetes Service RBAC Cluster Admin`.

**A new Azure subscription needs two things first:**

- **Resource providers registered.** A subscription can only create a kind of resource once its
  provider is registered, and a fresh one has few. Register these once (each takes a minute or two;
  `az provider show -n Microsoft.App --query registrationState` shows when it's done):

  ```sh
  for ns in Microsoft.App Microsoft.ContainerService Microsoft.ContainerRegistry Microsoft.KeyVault \
            Microsoft.ManagedIdentity Microsoft.OperationalInsights Microsoft.Network Microsoft.Compute; do
    az provider register --namespace "$ns"
  done
  ```

- **A VM size it can use for the AKS node.** Which sizes are offered, and how much quota each family
  has, varies by subscription and region. In eastus, the test subscription wasn't offered
  `Standard_B2s` and had no quota for the Bsv2 and DSv5 families, so the
  Makefile uses `Standard_D4s_v4`, which needs 4 vCPUs of DSv4 quota. To check a size, or set
  another with `TF_VAR_aks_node_vm_size`:

  ```sh
  az vm list-skus -l eastus --size Standard_D4s_v4 --query "[].restrictions" -o json   # [] = offered
  az vm list-usage -l eastus --query "[?contains(name.value,'DSv4')]" -o table          # quota left
  ```

**There are two ways to give a run its credentials:**

| | Your own `aws` and `az` sign-ins | [OpenBao](#local-credentials-from-openbao) |
| --- | --- | --- |
| Turned on with | Nothing: it's the default | `E2E_SECRETS=openbao` |
| Rights | Whatever you signed in with, usually an administrator | Only the restricted e2e identities, the ones GitHub Actions uses |
| How long they last | As long as your sign-in | One run, 3 hours at most |
| Setup | None | An OpenBao server, the [bootstrap templates](#running-from-github-actions) and four steps, once |

Start with your own sign-ins. Your sign-in can't take on the restricted identities itself: only the
GitHub workflow (through OIDC) and OpenBao (through its own identity) can.

```sh
make e2e-aws       # create the AWS environment, run the tests, destroy it
make e2e-azure     # the same on Azure
```

`make e2e-<cloud>` always destroys the environment at the end, even when the tests fail, and says
so loudly if destroying fails.

**Stopping a run with Ctrl-C skips the destroy step,** because it stops `make` as well. The
environment keeps running (and costing money) until you destroy it. The Terraform state is still
in the fetched checkout (`testenv/.nexus/environments/bh-e2e/<cloud>/`), so this is enough:

```sh
make testenv-aws-down     # or testenv-azure-down
```

**For a first run,** leave out the most expensive part, the Kubernetes cluster. This creates only
the network, the registry and ECS, and costs cents:

```sh
TF_VAR_enable_eks=false make e2e-aws
TF_VAR_enable_aks=false make e2e-azure
```

To keep an environment up while you work on `bh`:

```sh
make testenv-aws-up       # create it (EKS takes about 10 minutes)
make e2e-aws-test         # run the tests; repeat as often as you like
make testenv-aws-down     # destroy it
```

Settings are Terraform variables (`variables.tf` in each environment). Set them with `TF_VAR_…`,
for example `TF_VAR_region=eu-west-1` or `TF_VAR_location=westeurope`. The Terraform state is a
local file in the fetched checkout, ignored by git.

### How long a run takes

From runs between 2026-12-02 and 2027-01-01 (AWS in us-east-1, Azure in eastus), one target at a time:

| Run | Create | Tests | Destroy | Total |
| --- | --- | --- | --- | --- |
| ECS only (`TF_VAR_enable_eks=false`) | 1 minute | 21 minutes | 1 minute | 23 minutes |
| EKS only (`TF_VAR_enable_ecs=false`) | 10 minutes | 1.5 minutes | 9.5 minutes | 21 minutes |
| AKS only (`TF_VAR_enable_aca=false`) | 6.5 minutes | 1.5 minutes | 6.5 minutes | 15 minutes |
| Container Apps only (`TF_VAR_enable_aks=false`) | 3 minutes | 24 minutes | 23 minutes | 52 minutes |

On Kubernetes the cluster takes the time; the tests themselves take seconds, because
`bh kubernetes deploy` fails as soon as a pod can't pull its image or keeps crashing.
On Container Apps, destroying the environment takes about as long as the tests. Those have many more checks
than the other targets', and the last one waits about 6 minutes for the app to go idle. A bad image takes
little of it, because [`bh aca`](../helpers/aca.md#how-waiting-works) reads the replicas' state the same way.
In the 2026-12-09 run a replica reported `ImagePullBackOff` 32 seconds after its revision
was created and `CrashLoopBackOff` after 15 seconds, and each failed canary ended within a minute.

On ECS the tests take the time, because a failed canary only fails once the platform gives up on
it: ECS's deployment circuit breaker took about 10 minutes for an image that doesn't exist.
Container Apps used to be the same: before `bh` read replica state, it waited for Azure to mark the
revision `ActivationFailed`, about 10.5 minutes per failed canary, and a run with only the release
scenarios took 49 minutes instead of 32. Before 0.1.8 it took 83 minutes, because `bh` didn't recognise `ActivationFailed` and waited out its
timeouts ([#15](https://github.com/ccn8-caleb/build-helpers/issues/15)).

A run with both targets of a cloud takes about the two added together, minus a few minutes of
shared set-up. The 2026-12-10 runs had both targets of each cloud and the
[GitOps check](#the-gitops-check): **57 minutes on AWS** (ECS's tests 26 minutes, EKS's 1, the
GitOps check 6) and **39 minutes on Azure** (Container Apps' tests 4 minutes, AKS's 2, the GitOps
check 3.5). The GitOps check is quick because Flux installs the add-ons in about 3 minutes; on AWS
it also waits about 3 minutes for the new load balancer's DNS name to resolve. The two clouds can
run at the same time.

Later runs had more checks. On 2026-12-31 AWS took **55 minutes** with both targets. On 2027-01-01 Azure took
**52 minutes** with both: 5 to create, 19 for the tests (Container Apps 12, AKS 1.5, the GitOps check 4.5, and
half a minute for the idle app at the end) and 23 to destroy. The idle check costs little there, because the app
goes idle while the AKS checks run.

### Keeping a record of a run

A local run leaves nothing behind but its output, so save it if you want to show what was tested:

```sh
set -o pipefail   # so the command still fails when the tests do
make e2e-aws 2>&1 | tee "e2e-aws-$(date +%F).log"
```

The log has each scenario's result (`--- PASS: TestAWS/ecs/canary_crash` and so on), `bh`'s own
output for every release, and Terraform's create and destroy summaries. It also has your account
ID and resource ARNs, so read it before sharing it.

A run from the [GitHub workflow](#running-from-github-actions) is recorded on its own: the run
page in the Actions tab keeps the full log, and links it to the commit it tested.

## Local credentials from OpenBao

Instead of your own `aws` and `az` sign-ins, local runs can get **short-lived** credentials from an
[OpenBao](https://openbao.org) server, the open-source fork of HashiCorp Vault that you host
yourself. They're issued for the same restricted e2e identities as the GitHub workflow uses, and
they last one run. After the [one-time setup](#one-time-setup):

```sh
export OPENBAO_ADDR=http://127.0.0.1:8200                     # the default
export OPENBAO_TOKEN_FILE=~/.config/bh-e2e/openbao-token      # made in step 4 of the setup
E2E_SECRETS=openbao make e2e-aws
E2E_SECRETS=openbao make e2e-azure
```

[`testenv/cmd/baoenv`](/code/testenv/cmd/baoenv/) wraps the whole create, test and destroy cycle:

- **AWS:** OpenBao's AWS engine assumes the e2e role and returns STS credentials (3 hours at
  most), set as `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and `AWS_SESSION_TOKEN`. `AWS_PROFILE`
  is cleared so it can't take over.
- **Azure:** OpenBao's Azure engine adds a new client secret to the e2e app registration, set as
  `ARM_CLIENT_ID`, `ARM_CLIENT_SECRET`, `ARM_TENANT_ID` and `ARM_SUBSCRIPTION_ID` for Terraform.
  `az` is signed in with it in a **temporary** `AZURE_CONFIG_DIR`, so your own `az` session isn't
  touched. Entra ID can take a minute to accept a new secret, so the sign-in retries for up to
  three minutes.
- **Afterwards:** it revokes the leases. On Azure, that deletes the secret. STS credentials can't
  be revoked early, and expire on their own. If `baoenv` is killed outright, the Azure secret is
  deleted when its lease runs out instead.
- **If OpenBao is down** or the token is missing, `baoenv` stops before anything is created, and
  says which.

Credentials are never printed or written to disk outside the temporary directory. One exception:
the Azure secret is passed to `az login` as an argument, which other processes of your user can
see while `az` runs, because `az` has no way to read it from stdin.

### One-time setup

Four steps: install the cloud engines in OpenBao, create the engines' identities in each cloud, give
OpenBao their keys, and give build-helpers a token. They use OpenBao's own `bao` command, so they
work with any OpenBao 2.x server where you're an administrator. For one cloud only, leave out the
other's commands.

> **What's been tested:** on 2027-01-01, these commands on OpenBao 2.7.3, with a stand-in for AWS's
> API: OpenBao replaced the first key, and `baoenv` got credentials and revoked them. The Azure
> engine was installed and configured, but its steps from the key rotation on need a real tenant.
> Neither has run against a real cloud yet.

**Don't have a server?** Kintsugi's
[platform services example](https://github.com/ccn8-caleb/kintsugi/blob/master/examples/platform-services/README.md)
starts one on your machine with Docker Compose. Leave only `secrets` in its `COMPOSE_PROFILES` if you
don't want its monitoring. It's for one machine, not production: plain HTTP, and the key that
unseals the data sits next to it. Run the steps below in its directory, with this in place of an
installed `bao`:

```sh
bao() { docker compose run --rm -T bao "$@"; }      # bao as the server's administrator
```

**1. Install the engines.** In OpenBao 2.x the AWS and Azure secrets engines are external plugins,
which the server only runs from its `plugin_directory`. Download them, and check them against the
SHA-256 digests the releases publish:

```sh
mkdir -p plugins
R=https://github.com/openbao/openbao-plugins/releases/download
curl -fLO $R/secrets-aws-v0.3.3/openbao-plugin-secrets-aws_linux_amd64_v1.tar.gz
curl -fLO $R/secrets-azure-v0.23.1/openbao-plugin-secrets-azure_linux_amd64_v1.tar.gz
sha256sum -c <<'EOF'
468030d8462a154e3e66c9b7e7df951c8e37973aec0e6ab3df37af567c4af825  openbao-plugin-secrets-aws_linux_amd64_v1.tar.gz
d95d43232ef2a8e4894111cc249e69bec6854727a61a89d885d470bc8ffa89e4  openbao-plugin-secrets-azure_linux_amd64_v1.tar.gz
EOF
```

**Go on only if both lines say `OK`.** On an Arm machine, use the `linux_arm64_v8` files and the
digests in each release's `checksums-secrets-<engine>.txt`. Then unpack them. The archives don't
mark the plugins as executable, and OpenBao fails with `permission denied` if you don't:

```sh
for e in aws azure; do
  tar -xzf openbao-plugin-secrets-${e}_linux_amd64_v1.tar.gz -C plugins openbao-plugin-secrets-${e}_linux_amd64_v1
done
chmod 755 plugins plugins/openbao-plugin-*
```

Point the server at that directory. With Kintsugi's example, these two files do it:

```sh
echo 'plugin_directory = "/openbao/plugins"' > plugins.hcl
cat > compose.override.yaml <<'EOF'
services:
  openbao:
    volumes:
      - ./plugins:/openbao/plugins:ro
      - ./plugins.hcl:/openbao/config/plugins.hcl:ro
EOF
docker compose up -d
```

Last, register each plugin by its digest, so OpenBao refuses to run a changed file, and turn it on:

```sh
for e in aws azure; do
  p=openbao-plugin-secrets-${e}_linux_amd64_v1
  bao plugin register -sha256="$(sha256sum plugins/$p | cut -d' ' -f1)" -command=$p secret secrets-$e
  bao secrets enable -path=$e secrets-$e
done
```

**2. Create the engines' identities** by applying the bootstrap templates with
`openbao_engine = true` (the default). The [GitHub Actions setup](#running-from-github-actions)
below uses the same templates, and has the commands:

- **AWS:** an IAM user, `bh-e2e-openbao`, that can only assume the e2e role and rotate its own key.
- **Azure:** an app registration, `bh-e2e-openbao`, with Microsoft Graph's
  **`Application.ReadWrite.OwnedBy`** application permission, made an **owner of the e2e app and
  of itself**. Graph permissions can't be scoped to particular apps, so ownership is how this one
  is narrowed. The engine can manage only those two apps, plus create new ones, which start with
  no permissions. Granting the permission needs someone who can give admin consent.
  [Decision 003](../decisions/003-short-lived-local-cloud-credentials-from-openbao.md) explains how
  this was checked against the engine's source and Microsoft's docs. If the engine turns out to
  need more, `openbao_graph_permission = "Application.ReadWrite.All"` is the fallback, and it
  reaches every app registration in the tenant.

**3. Give OpenBao the identities' first keys,** piped straight from the cloud CLI (through `jq`), so
they're never in a file or your shell's history. OpenBao then **rotates** each one at once: the key
you piped in stops working, and only OpenBao knows the one in use. `NX` is the same directory as in
the GitHub Actions setup:

```sh
NX=~/projects/concatn8/infra-nexus/environments/bh-e2e

# AWS
aws iam create-access-key --user-name "$(terraform -chdir=$NX/bootstrap/aws output -raw OPENBAO_AWS_USER)" |
  jq '{access_key: .AccessKey.AccessKeyId, secret_key: .AccessKey.SecretAccessKey, region: "us-east-1"}' |
  bao write aws/config/root -
bao write -f aws/config/rotate-root

# Azure
az ad app credential reset --id "$(terraform -chdir=$NX/bootstrap/azure output -raw OPENBAO_AZURE_APP_ID)" \
    --display-name openbao-bootstrap --years 1 |
  jq --arg sub "$(terraform -chdir=$NX/bootstrap/azure output -raw E2E_AZURE_SUBSCRIPTION_ID)" \
    '{client_id: .appId, client_secret: .password, tenant_id: .tenant, subscription_id: $sub}' |
  bao write azure/config -
bao write -f azure/rotate-root
```

A new key can take a few minutes to work. If a `rotate-root` fails, wait a minute and run that one
line again: **until it succeeds, the first key still works.** OpenBao's own Azure secret lasts about
six months (`root_password_ttl`), so run `bao write -f azure/rotate-root` again before then.

**4. Give build-helpers a role in each engine, and a token** that can use those roles and nothing else
in OpenBao:

```sh
bao write aws/roles/build-helpers credential_type=assumed_role default_sts_ttl=3h max_sts_ttl=3h \
  role_arns="$(terraform -chdir=$NX/bootstrap/aws output -raw E2E_AWS_ROLE_ARN)"
bao write azure/roles/build-helpers ttl=3h max_ttl=3h \
  application_object_id="$(terraform -chdir=$NX/bootstrap/azure output -raw E2E_AZURE_APP_OBJECT_ID)"

bao policy write build-helpers-e2e - <<'EOF'
path "aws/creds/build-helpers"   { capabilities = ["read"] }
path "azure/creds/build-helpers" { capabilities = ["read"] }
path "azure/config"              { capabilities = ["read"] }   # the tenant and subscription, not the secret
path "sys/leases/revoke/aws/creds/build-helpers/*"   { capabilities = ["update"] }
path "sys/leases/revoke/azure/creds/build-helpers/*" { capabilities = ["update"] }
EOF

mkdir -p ~/.config/bh-e2e
(umask 077; bao token create -orphan -no-default-policy -policy=build-helpers-e2e -ttl=768h \
  -field=token > ~/.config/bh-e2e/openbao-token)
```

The token lasts 32 days, the longest OpenBao allows by default. Run the last command again for a new one.

## Running from GitHub Actions

The **End-to-end tests (real clouds)** workflow (`.github/workflows/e2e.yml`) does the same from
the Actions tab: choose `aws`, `azure` or `both`, and optionally a branch to test. It creates the
environment, tests, and destroys it in a final step that runs even if the tests fail, time out or
are cancelled.

It signs in to both clouds through OIDC, so GitHub stores no cloud secrets, only IDs. That needs a
one-time setup per cloud.

**1. Create the `e2e` environment** in the repository (Settings → Environments). Only jobs in it
can use the cloud identities. You can add required reviewers so a run needs approval.

```sh
gh api -X PUT repos/ccn8-caleb/build-helpers/environments/e2e
```

The bootstraps are in infra-nexus too. Apply them from a clone of it, checked out at the
Makefile's `NEXUS_REF`, not from `testenv/.nexus`: that checkout holds short-lived state, and its
bootstrap state would be easy to lose.

```sh
git clone https://github.com/ccn8-caleb/infra-nexus.git ~/projects/concatn8/infra-nexus
git -C ~/projects/concatn8/infra-nexus checkout "$(sed -nE 's/^NEXUS_REF *\?= *//p' Makefile)"
NX=~/projects/concatn8/infra-nexus/environments/bh-e2e
```

**2. AWS:** apply `bootstrap/aws` once, as an administrator. It creates the GitHub OIDC
provider (set `create_oidc_provider = false` if the account already has one) and a role that only
jobs in the `e2e` environment can assume. The role can manage VPC, ECR, ECS, EKS and logs, and IAM
only for roles named `bh-e2e-*`.

```sh
terraform -chdir=$NX/bootstrap/aws init
terraform -chdir=$NX/bootstrap/aws apply
gh variable set E2E_AWS_ROLE_ARN --body "$(terraform -chdir=$NX/bootstrap/aws output -raw E2E_AWS_ROLE_ARN)"
```

**3. Azure:** apply `bootstrap/azure` once, signed in as someone who can create app
registrations and assign roles on the subscription. It creates an app registration with a
federated credential for the `e2e` environment. The app gets Contributor on the subscription, plus
the right to assign **only** the roles the environment needs (`AcrPull`,
`Azure Kubernetes Service RBAC Cluster Admin`, `Key Vault Secrets User` and `Key Vault Secrets Officer`), enforced
by a condition on the role assignment, so it can't grant anyone anything else.

```sh
terraform -chdir=$NX/bootstrap/azure init
terraform -chdir=$NX/bootstrap/azure apply
for v in E2E_AZURE_CLIENT_ID E2E_AZURE_TENANT_ID E2E_AZURE_SUBSCRIPTION_ID; do
  gh variable set $v --body "$(terraform -chdir=$NX/bootstrap/azure output -raw $v)"
done
```

Optional repository variables: `E2E_AWS_REGION` (default `us-east-1`) and `E2E_AZURE_LOCATION`
(default `eastus`).

The bootstrap state stays wherever you applied it. Keep it, since it's how you'd change or remove
the identities later (see [Terraform state](#terraform-state)).

## Where the Terraform comes from

The environments are in [infra-nexus](https://github.com/ccn8-caleb/infra-nexus)
(`environments/bh-e2e`). The AWS ones are built from its `modules/aws`; the Azure ones are
self-contained for now. infra-nexus checks them on every change (format, validate, and
plan-only tests with mock providers), but only these e2e runs apply them to real clouds.

`make testenv-fetch`, which every `testenv-*` target runs first, checks out the commit in the
Makefile's `NEXUS_REF` into `testenv/.nexus` (its own git repository, ignored here). It only reaches
the network when that commit isn't checked out yet. `make testenv-check`, in CI, validates the
fetched environments, so a pin that doesn't fetch or validate fails before any run.

**Taking a change from infra-nexus:** once it's merged there, move `NEXUS_REF` to the new commit
in a pull request of its own, and run `make e2e-aws` and `make e2e-azure` on that branch. Read
infra-nexus's commits since the old pin: they say what changed, including anything that
replaces a resource. Don't move the pin while an environment is up: destroy it first.

## Terraform state

None of the environments configure a backend, so Terraform keeps its state in a local
`terraform.tfstate` in the directory it runs in.

| Environments | Where the state lives | Why that's enough |
| --- | --- | --- |
| `aws`, `azure`, run from your machine | The fetched checkout (`testenv/.nexus/environments/bh-e2e/<cloud>`), for one run | The environment only exists for the run. If the state is lost, the resources can still be found by their `bh-e2e` tag (see [If an environment is left behind](#if-an-environment-is-left-behind)). |
| The same, run from GitHub Actions | The runner's disk, gone when the job ends | The destroy step runs on the same runner, even after a failure. Only a runner lost mid-run leaves anything behind. |
| `bootstrap/aws`, `bootstrap/azure` | Your infra-nexus clone, where you applied them | **Not short-lived.** These identities stay, and the state is how you'd change or remove them. |

A remote backend isn't worth it for the test environments: it would add a bucket or storage
account to create and lock for state that lives about half an hour.

The bootstrap state is different. Keep it backed up, for example in a password manager or a
secret store. Losing it doesn't remove the identities: you'd have to `terraform import` them or delete them by hand. If
the bootstrap ends up applied for good (for the GitHub workflow), the next step would be a remote
backend for the two bootstraps: an S3 bucket for AWS and a storage container for Azure.

State files hold account and subscription IDs, resource IDs and outputs. They shouldn't hold
credentials: AKS has local accounts turned off, the registry's admin user is off, and OpenBao's
keys are made with the cloud CLIs, outside Terraform. Still, don't share them, as with run logs.

## If an environment is left behind

If a run dies before its destroy step (a runner lost mid-run, a destroy that fails), the resources
keep running, and on GitHub the Terraform state is gone with the runner. Find them by their tag:

```sh
# AWS: everything tagged bh-e2e, in the test region
aws resourcegroupstaggingapi get-resources --tag-filters Key=bh-e2e \
  --query 'ResourceTagMappingList[].ResourceARN' --output text

# Azure: everything is in one resource group, and deleting it deletes them all
az group delete --name bh-e2e-rg --yes
```

On AWS, delete the EKS node group before the cluster, and the ECS services before the cluster. If
the state file still exists (a local run), `make testenv-aws-down` is easier.

**EKS's load balancer:** the [GitOps check](#the-gitops-check)'s Gateway gets a Network Load
Balancer that Kubernetes creates, not Terraform. Left behind, it keeps costing money, and its
network interfaces stop Terraform deleting the VPC. `make testenv-aws-down` deletes it before the
destroy (`testenv/delete-load-balancers.sh`: it suspends Flux, so nothing puts it back, and deletes
the Gateways and every `LoadBalancer` Service). After a lost run, while the cluster still exists,
run it yourself:

```sh
testenv/delete-load-balancers.sh us-east-1 bh-e2e   # region and cluster name
```

If the cluster is already gone, find the load balancer by its `kubernetes.io/cluster/<cluster>`
tag (`aws elbv2 describe-load-balancers`, then `describe-tags`) and delete it.

**Task definitions:** every ECS deploy registers a new task definition revision, which Terraform
doesn't know about. `make testenv-aws-down` deletes them all after destroying, but after a lost
run they're still there (they cost nothing). Delete them with:

```sh
testenv/delete-task-definitions.sh us-east-1 bh-e2e-app   # your E2E_AWS_REGION, if you changed it
```

**Deleted resources stay in the tag search for a while.** Right after a destroy, the tag search above
can still list the ECS cluster and services. Check their status
(`aws ecs describe-clusters --clusters bh-e2e`) before deleting anything: `INACTIVE` means they're
gone.

## Using the environments for your own

Start from infra-nexus: its `modules/aws` are the reusable pieces, and `environments/bh-e2e`
shows them put together. The environments are deliberately small: one of everything, public subnets, no load balancers or
autoscaling. They show what `bh release` expects of a target:

- **ECS:** a service with the deployment circuit breaker on, so `bh` sees failed rollouts at once
  (`deployment_circuit_breaker`). Terraform ignores the service's task definition and desired
  count, which `bh` changes.
- **Container Apps:** single-revision mode, ingress (which gives revisions a health signal), and a
  registry identity instead of passwords. Terraform ignores the app's template, which `bh` changes.
- **AKS and EKS:** whoever runs the pipeline needs to be able to change deployments in the
  namespace. On AKS with Entra ID, jobs need `kubelogin`.

Each environment also outputs the [pipeline variables](../helpers/release.md#pipeline-variables) for
its environment, so `terraform output` shows what to set in your pipeline.
