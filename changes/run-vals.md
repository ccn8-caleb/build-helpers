### Added

- **`bh run --vals FILE` gives a command its secrets** from OpenBao, AWS Secrets Manager, AWS Parameter
  Store, Azure Key Vault and the other stores that [`vals`](https://github.com/helmfile/vals) reads. `vals`
  has to be installed. The command's output isn't shown, since it could hold a secret in a form nothing can
  recognise; its exit code and duration are. `--messages FILE` lists known messages, such as
  `connection refused`, and bh says which of them a failed command's output had. If a secret can't be
  read, is empty or is clearly too weak (under 12 characters, or mostly common words and runs such as `1234`),
  the command doesn't start; `--allow-weak NAME` makes an exception for one variable. See [Secrets](https://build-docs.concatn8.com/helpers/run/#secrets).
