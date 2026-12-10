# Shell completion

`bh` can generate completion scripts for bash, zsh, fish and PowerShell. Once set up, Tab
completes groups, commands, flags and many flag values.

## Setup

**zsh** (needs `compinit`, which Oh My Zsh already runs):

```sh
bh completion zsh > "${fpath[1]}/_bh"
# then open a new shell
```

**bash** (needs the `bash-completion` package):

```sh
source <(bh completion bash)                                       # current shell only
bh completion bash > ~/.local/share/bash-completion/completions/bh  # permanent
```

**fish:**

```sh
bh completion fish > ~/.config/fish/completions/bh.fish
```

`bh completion <shell> --help` shows the setup for each shell, including system-wide locations.
See the [`bh completion`](/reference/bh/completion/) reference.

The script calls `bh` itself to compute completions, so you don't need to regenerate it when `bh`
gains commands or flags. Regenerate only after upgrading Cobra, the CLI library.

## What completes

| Where | Completes to |
| --- | --- |
| `bh <Tab>`, `bh tf <Tab>` | Groups and commands, with their descriptions |
| `--<Tab>` | The command's flags |
| `bh tf fmt-check`, `validate-all`, `plan-summary --dir` | Directories only |
| `bh tf plan-summary --format`, `bh report summary --format` | `text`, `markdown` |
| `bh tf plan-summary --json`, `bh report summary`, `bh gh comment --body-file` | Files (`.json`; `.md`/`.txt`) |
| `bh k8s image-lint`, `bh k8s validate --crd` | `.yaml` / `.yml` files and directories |
| `bh k8s rollout-wait <Tab>` | Live workloads from the cluster: `deployment/api`, `statefulset/db`, ... |
| `bh k8s rollout-wait -n <Tab>` | Namespaces from the cluster |
| `bh k8s rollout-wait --context <Tab>` | Contexts from your kubeconfig |

## Kubernetes completion details

Completions for workloads, namespaces and contexts run `kubectl` behind the scenes:

- They use the `-n` and `--context` you've already typed, so `bh k8s rollout-wait --context staging -n web <Tab>`
  lists the workloads in `web` on `staging`.
- Workloads already on the command line aren't suggested again, whether you wrote them as
  `deploy/api` or `deployment/api`.
- **If the cluster is unreachable** (VPN down, a stopped local cluster), completion gives up after
  about 1.5 seconds and offers nothing, instead of freezing your shell.

## Troubleshooting

See exactly what `bh` returns for a given command line:

```sh
bh __complete k8s rollout-wait -n ""
```

The output lists the candidates, then a `:<number>` directive line. If candidates show up there but
not in your shell, the completion script isn't loaded. Re-run the setup for your shell and open a
new terminal.
