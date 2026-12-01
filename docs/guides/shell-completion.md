# Shell completion

`ci` can generate completion scripts for bash, zsh, fish and PowerShell. Once set up, Tab
completes groups, commands, flags and many flag values.

## Setup

**zsh** (needs `compinit`, which Oh My Zsh already runs):

```sh
ci completion zsh > "${fpath[1]}/_ci"
# then open a new shell
```

**bash** (needs the `bash-completion` package):

```sh
source <(ci completion bash)                                       # current shell only
ci completion bash > ~/.local/share/bash-completion/completions/ci  # permanent
```

**fish:**

```sh
ci completion fish > ~/.config/fish/completions/ci.fish
```

`ci completion <shell> --help` shows the setup for each shell, including system-wide locations.
See the [`ci completion`](/reference/ci/completion/) reference.

The script calls `ci` itself to compute completions, so you don't need to regenerate it when `ci`
gains commands or flags. Regenerate only after upgrading Cobra, the CLI library.

## What completes

| Where | Completes to |
| --- | --- |
| `ci <Tab>`, `ci tf <Tab>` | Groups and commands, with their descriptions |
| `--<Tab>` | The command's flags |
| `ci tf fmt-check`, `validate-all`, `plan-summary --dir` | Directories only |
| `ci tf plan-summary --format` | `text`, `markdown` |
| `ci tf plan-summary --json`, `ci gh comment --body-file` | Files (`.json`; `.md`/`.txt`) |
| `ci k8s image-lint` | `.yaml` / `.yml` files and directories |
| `ci k8s rollout-wait <Tab>` | Live workloads from the cluster: `deployment/api`, `statefulset/db`, ... |
| `ci k8s rollout-wait -n <Tab>` | Namespaces from the cluster |
| `ci k8s rollout-wait --context <Tab>` | Contexts from your kubeconfig |

## Kubernetes completion details

Completions for workloads, namespaces and contexts run `kubectl` behind the scenes:

- They use the `-n` and `--context` you've already typed, so `ci k8s rollout-wait --context staging -n web <Tab>`
  lists the workloads in `web` on `staging`.
- Workloads already on the command line aren't suggested again, whether you wrote them as
  `deploy/api` or `deployment/api`.
- **If the cluster is unreachable** (VPN down, a stopped local cluster), completion gives up after
  about 1.5 seconds and offers nothing, instead of freezing your shell.

## Troubleshooting

See exactly what `ci` returns for a given command line:

```sh
ci __complete k8s rollout-wait -n ""
```

The output lists the candidates, then a `:<number>` directive line. If candidates show up there but
not in your shell, the completion script isn't loaded. Re-run the setup for your shell and open a
new terminal.
