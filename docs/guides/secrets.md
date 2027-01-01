# Give a pipeline step its secrets

A migration needs the database's password, or a script needs an API token. This guide puts that secret in a
store, lets your pipeline read it without storing a password in GitHub or GitLab, and hands it to one command
with [`bh run --vals`](../helpers/run.md#secrets).

The example is a repository `acme/shop` whose `migrate.sh` needs `DB_PASSWORD`. Change the names to yours.

**Is it really the pipeline that needs it?**

| Who needs the secret | What to do |
| --- | --- |
| A step of a pipeline | This guide |
| A running app | Let the app's platform read it: [Secrets for a running app](#secrets-for-a-running-app) |
| The pipeline, to sign in to a cloud | No stored secret at all: [step 3](#3-let-the-pipeline-sign-in) |

## 1. Choose a store

Use the store of the cloud you're already on. Choose OpenBao if you host things yourself or use several clouds.

| Store | What it costs | Good to know |
| --- | --- | --- |
| [OpenBao](https://openbao.org/) | Nothing per secret, but you run, update and back up the server | Your runners have to reach it, over HTTPS |
| AWS Parameter Store | Nothing for standard parameters, up to 4 KB each | One value per parameter |
| AWS Secrets Manager | $0.40 a month per secret, and $0.05 per 10,000 calls | Can hold several values as JSON, and can change a secret on a schedule |
| Azure Key Vault | $0.03 per 10,000 operations (Standard) | One value per secret |

Prices are from AWS's and Azure's price lists on 2027-01-01, for US East. A KMS key of your own on AWS adds $1 a
month. You can change your mind later: the job's sign-in and the secret's
[address](#4-use-it) change, and your script doesn't.

## 2. Put the secret in

These commands make a new random password and send it straight to the store, so it's never on your screen or in
your shell's history. To store one you already have, put this in place of `openssl rand -base64 24 | tr -d '\n'`. Paste
the secret and press Enter; it isn't shown:

```sh
(read -rs S; printf %s "$S")
```

Make secrets at least 12 characters long and random. bh [refuses weak ones](../helpers/run.md#weak-secrets).

### OpenBao

As an administrator of the server, with the `bao` command. The first line makes a place for this project's secrets, and
is needed once:

```sh
bao secrets enable -path=shop -version=2 kv
openssl rand -base64 24 | tr -d '\n' | bao kv put shop/db password=-

bao policy write shop-migrate - <<'POLICY'
path "shop/data/db" { capabilities = ["read"] }
POLICY
```

The policy lets its holder read that one secret. The `data/` in it belongs to this kind of store (KV version 2), and
isn't in the secret's address.

**No server yet?** To try this guide, `bao server -dev` starts one that forgets everything when it stops. For real use,
[install OpenBao](https://openbao.org/docs/install/) with HTTPS, storage that lasts, and backups.

### AWS Secrets Manager

```sh
openssl rand -base64 24 | tr -d '\n' | jq -Rs '{password: .}' |
  aws secretsmanager create-secret --name shop/db --secret-string file:///dev/stdin
```

The pipeline's role needs this, in a file called `read.json` for the next step:

```json
{
  "Version": "2012-10-17",
  "Statement": [{
    "Effect": "Allow",
    "Action": "secretsmanager:GetSecretValue",
    "Resource": "arn:aws:secretsmanager:us-east-1:123456789012:secret:shop/db-??????"
  }]
}
```

The `-??????` is for the 6 characters that AWS adds to the end of every secret's ARN.

### AWS Parameter Store

```sh
openssl rand -base64 24 | tr -d '\n' |
  aws ssm put-parameter --name /shop/db-password --type SecureString --value file:///dev/stdin
```

The same `read.json`, with this action and resource:

```json
    "Action": "ssm:GetParameter",
    "Resource": "arn:aws:ssm:us-east-1:123456789012:parameter/shop/db-password"
```

With a KMS key of your own, in either AWS store, also allow `kms:Decrypt` on that key.

### Azure Key Vault

Vault names are shared by all of Azure, so yours needs its own. Owning the vault doesn't let you write secrets, so
the role assignment gives you that right.

```sh
VAULT=acme-shop
az group create -n shop -l eastus
az keyvault create -n $VAULT -g shop -l eastus --enable-rbac-authorization true
SCOPE=$(az keyvault show -n $VAULT --query id -o tsv)
az role assignment create --role "Key Vault Secrets Officer" --scope "$SCOPE" \
  --assignee "$(az ad signed-in-user show --query id -o tsv)"
```

Then write the secret. If it says `Forbidden`, the new right doesn't work yet: wait a minute and run it again. It can take
a few.

```sh
openssl rand -base64 24 | tr -d '\n' |
  az keyvault secret set --vault-name $VAULT -n db-password --file /dev/stdin --query name
```

## 3. Let the pipeline sign in

GitHub and GitLab can give each job a short-lived token that says which repository and branch it runs for. The store
checks the token and lets the job in, so there's no password to store, leak or renew.

The store has to know whom to trust. That's the token's **subject**, and it has to match exactly:

| Pipeline | Issuer | Subject, for the `main` branch |
| --- | --- | --- |
| GitHub | `https://token.actions.githubusercontent.com` | `repo:acme/shop:ref:refs/heads/main` |
| GitHub, newer repositories | The same | `repo:acme@123/shop@456:ref:refs/heads/main` |
| GitHub, a job with `environment: production` | The same | `repo:acme/shop:environment:production` (with the numbers, for a newer repository) |
| GitLab | `https://gitlab.com`, or your own server | `project_path:acme/shop:ref_type:branch:ref:main` |

**Which form does your GitHub repository use?** The one with numbers if it was created, renamed or moved after
15 July 2026. To see the start of yours:

```sh
gh api repos/acme/shop/actions/oidc/customization/sub
```

Trust one branch or environment, not the whole repository. Otherwise anyone who can push a branch can read the secret.

Put your issuer and subject from the table in these two variables. Then set up your store in the same terminal, and copy
the job for your pipeline:

```sh
ISSUER=https://token.actions.githubusercontent.com
SUBJECT=repo:acme/shop:ref:refs/heads/main
```

### OpenBao

```sh
bao auth enable -path=ci jwt
bao write auth/ci/config oidc_discovery_url=$ISSUER bound_issuer=$ISSUER
bao write auth/ci/role/shop-migrate - <<ROLE
{
  "role_type": "jwt",
  "user_claim": "sub",
  "bound_audiences": ["https://bao.example.com"],
  "bound_subject": "$SUBJECT",
  "token_policies": ["shop-migrate"],
  "token_no_default_policy": true,
  "token_ttl": "10m",
  "token_max_ttl": "10m"
}
ROLE
```

OpenBao has to reach the issuer, to fetch the keys it checks tokens with. `bound_audiences` is your server's
address. The job asks for a token made out to that address, so a token meant for another service doesn't work here.

`vals` can't use a pipeline's token for OpenBao itself, so the job first exchanges it for an OpenBao token that lasts
10 minutes.

**On GitHub:**

```yaml
jobs:
  migrate:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      id-token: write # lets the job ask GitHub for a token
    steps:
      - uses: actions/checkout@v7
      # ... install bh and vals
      - env:
          BAO_ADDR: https://bao.example.com
        run: |
          JWT=$(curl -fsS -H "Authorization: bearer $ACTIONS_ID_TOKEN_REQUEST_TOKEN" \
            "$ACTIONS_ID_TOKEN_REQUEST_URL&audience=$BAO_ADDR" | jq -er .value)
          BAO_TOKEN=$(printf '{"role":"shop-migrate","jwt":"%s"}' "$JWT" |
            curl -fsS --data @- "$BAO_ADDR/v1/auth/ci/login" | jq -er .auth.client_token)
          export BAO_TOKEN
          bh run --vals env.yaml -- ./migrate.sh
```

**On GitLab:**

```yaml
migrate:
  id_tokens:
    BAO_ID_TOKEN:
      aud: https://bao.example.com
  variables:
    BAO_ADDR: https://bao.example.com
  script:
    - |
      BAO_TOKEN=$(printf '{"role":"shop-migrate","jwt":"%s"}' "$BAO_ID_TOKEN" |
        curl -fsS --data @- "$BAO_ADDR/v1/auth/ci/login" | jq -er .auth.client_token)
    - export BAO_TOKEN
    - bh run --vals env.yaml -- ./migrate.sh
  rules:
    - if: $CI_COMMIT_BRANCH == "main"
```

### AWS

Both AWS stores are set up the same way. An account needs each issuer only once, so skip the first command if
`aws iam list-open-id-connect-providers` already lists it:

```sh
aws iam create-open-id-connect-provider --url $ISSUER --client-id-list sts.amazonaws.com

ACCOUNT=$(aws sts get-caller-identity --query Account --output text)
PROVIDER=${ISSUER#https://}
cat > trust.json <<TRUST
{
  "Version": "2012-10-17",
  "Statement": [{
    "Effect": "Allow",
    "Action": "sts:AssumeRoleWithWebIdentity",
    "Principal": {"Federated": "arn:aws:iam::${ACCOUNT}:oidc-provider/${PROVIDER}"},
    "Condition": {"StringEquals": {"${PROVIDER}:aud": "sts.amazonaws.com", "${PROVIDER}:sub": "$SUBJECT"}}
  }]
}
TRUST
aws iam create-role --role-name shop-migrate --assume-role-policy-document file://trust.json
aws iam put-role-policy --role-name shop-migrate --policy-name read-secret --policy-document file://read.json
```

**On GitHub,** with the same `permissions` as [above](#openbao-1):

```yaml
      - uses: aws-actions/configure-aws-credentials@v4
        with:
          role-to-assume: arn:aws:iam::123456789012:role/shop-migrate
          aws-region: us-east-1
      - run: bh run --vals env.yaml -- ./migrate.sh
```

**On GitLab:**

```yaml
migrate:
  id_tokens:
    AWS_ID_TOKEN:
      aud: sts.amazonaws.com
  variables:
    AWS_ROLE_ARN: arn:aws:iam::123456789012:role/shop-migrate
    AWS_WEB_IDENTITY_TOKEN_FILE: /tmp/aws-token
    AWS_REGION: us-east-1
  script:
    - echo "$AWS_ID_TOKEN" > "$AWS_WEB_IDENTITY_TOKEN_FILE"
    - bh run --vals env.yaml -- ./migrate.sh
  rules:
    - if: $CI_COMMIT_BRANCH == "main"
```

### Azure

An app registration in Microsoft Entra ID stands for the pipeline. It trusts the subject, and may read that one secret.
`$SCOPE` is the vault's ID from step 2:

```sh
APP=$(az ad app create --display-name shop-migrate --query appId -o tsv)
SP=$(az ad sp create --id "$APP" --query id -o tsv)
az ad app federated-credential create --id "$APP" --parameters "{
  \"name\": \"main\", \"issuer\": \"$ISSUER\", \"subject\": \"$SUBJECT\",
  \"audiences\": [\"api://AzureADTokenExchange\"]}"
az role assignment create --role "Key Vault Secrets User" --scope "$SCOPE/secrets/db-password" \
  --assignee-object-id "$SP" --assignee-principal-type ServicePrincipal

echo "AZURE_CLIENT_ID=$APP AZURE_TENANT_ID=$(az account show --query tenantId -o tsv)"
```

Put the two IDs in your pipeline's variables. They aren't secrets.

**On GitHub,** with the same `permissions` as [above](#openbao-1):

```yaml
      - env:
          AZURE_TENANT_ID: ${{ vars.AZURE_TENANT_ID }}
          AZURE_CLIENT_ID: ${{ vars.AZURE_CLIENT_ID }}
          AZURE_FEDERATED_TOKEN_FILE: ${{ runner.temp }}/azure-token
        run: |
          curl -fsS -H "Authorization: bearer $ACTIONS_ID_TOKEN_REQUEST_TOKEN" \
            "$ACTIONS_ID_TOKEN_REQUEST_URL&audience=api://AzureADTokenExchange" |
            jq -er .value > "$AZURE_FEDERATED_TOKEN_FILE"
          bh run --vals env.yaml -- ./migrate.sh
```

GitHub's token only lasts a few minutes, so get it in the step that uses it.

**On GitLab,** with `AZURE_TENANT_ID` and `AZURE_CLIENT_ID` as CI/CD variables:

```yaml
migrate:
  id_tokens:
    AZURE_ID_TOKEN:
      aud: api://AzureADTokenExchange
  variables:
    AZURE_FEDERATED_TOKEN_FILE: /tmp/azure-token
  script:
    - echo "$AZURE_ID_TOKEN" > "$AZURE_FEDERATED_TOKEN_FILE"
    - bh run --vals env.yaml -- ./migrate.sh
  rules:
    - if: $CI_COMMIT_BRANCH == "main"
```

## 4. Use it

The jobs need `bh` ([on GitHub](github-actions.md#installing-bh-in-a-job), [on
GitLab](gitlab-ci.md#installing-bh-in-a-job)) and [`vals`](../helpers/run.md#installing-vals).

`env.yaml` says which variable gets which secret. It holds addresses, not secrets, so commit it. Use the line for your
store:

```yaml
DB_PASSWORD: ref+openbao://shop/db#/password               # OpenBao
DB_PASSWORD: ref+awssecrets://shop/db#/password            # AWS Secrets Manager
DB_PASSWORD: ref+awsssm://shop/db-password                 # AWS Parameter Store
DB_PASSWORD: ref+azurekeyvault://acme-shop/db-password     # Azure Key Vault
```

Run the pipeline. With OpenBao, the log says:

```text
==> secrets: ok in 0.3s (1 openbao)
bh run: the output of migrate.sh isn't shown, as it could hold a secret
==> migrate.sh: ok in 4.1s
```

**bh never shows that command's output,** so a secret in it can't reach the log. Give `--vals` to the one step that needs
it, and use [known messages](../helpers/run.md#known-messages) to see why a step failed.

**If it doesn't work:**

| You see | Look at |
| --- | --- |
| OpenBao: `curl: (22) … error: 400` | The job's subject or audience doesn't match the role's |
| AWS: `Not authorized to perform sts:AssumeRoleWithWebIdentity` | The same, in the role's `trust.json` |
| GitHub: `ACTIONS_ID_TOKEN_REQUEST_URL` is empty | The job's `id-token: write` |
| bh: `the job isn't signed in to the store`, or `the sign-in has expired, or isn't valid` | The trust from step 3, and that the sign-in is in the same job |
| bh: `permission denied` | The policy or role from step 2. OpenBao also says this when there's no token at all |
| Any other message from bh | [What each one means](../helpers/run.md#when-a-secret-cant-be-read) |

## Secrets for a running app

An app should read its secrets itself, with its own identity. Then the pipeline never has them, and can't leak them.

| Platform | How the app gets it | What needs the right to read it |
| --- | --- | --- |
| Amazon ECS | [`secrets` in the task definition](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/specifying-sensitive-data.html), with the secret's or parameter's ARN | The task **execution** role: `secretsmanager:GetSecretValue`, or `ssm:GetParameters` (with an `s`) |
| Azure Container Apps | [A Key Vault reference](https://learn.microsoft.com/azure/container-apps/manage-secrets#reference-secret-from-key-vault), which an environment variable points to | The app's managed identity: `Key Vault Secrets User` |
| Kubernetes | [external-secrets](https://external-secrets.io/) copies it from any of the four stores into a Kubernetes secret | external-secrets' identity in the cloud, or its role in OpenBao |

- **You set this up once.** [`bh ecs deploy`](../helpers/ecs.md), [`bh aca deploy`](../helpers/aca.md) and
  [`bh release deploy`](../helpers/release.md) only change the image, and keep the app's other settings.
- **ECS and Container Apps** can't read from OpenBao this way. There, use the cloud's own store, or have the app's code
  ask OpenBao.

## Changing a secret

Put the new value in the store:

| Store | Command |
| --- | --- |
| OpenBao, Key Vault | The one from step 2 |
| Secrets Manager | The one from step 2, ending in `aws secretsmanager put-secret-value --secret-id shop/db --secret-string file:///dev/stdin` |
| Parameter Store | The one from step 2, with `--overwrite` |

- **Pipelines** read the new value on their next run.
- **ECS** reads it when a task starts: deploy again, or run `aws ecs update-service --force-new-deployment`.
- **Container Apps** picks it up within 30 minutes and restarts the app, if its reference has no version.
- **Kubernetes:** external-secrets copies it at its next refresh, but an app that gets it as an environment variable needs
  a restart: `kubectl rollout restart`.

> **What's been tested,** on 2027-01-01, with the commands and jobs as they are on this page: steps 2 to 4 for all four
> stores from GitHub, in real AWS and Azure accounts, and for OpenBao 2.7.3 from GitLab 19.7. Jobs on a branch that isn't
> trusted were refused. The commands for changing a secret worked too. Not run yet: GitLab with AWS or Azure, which need a
> GitLab that the cloud can reach, and the setup for running apps, which is from the platforms' documentation.
