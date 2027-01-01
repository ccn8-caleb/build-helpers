# Get started

In about ten minutes, you'll catch a mistake in a Kubernetes file, fix it, keep a record of the
checks you ran, and put the same check in a pipeline. You'll have used the parts of `bh` that every
command shares, so the rest will feel familiar.

You need [Go](https://go.dev/dl/) 1.26 or newer and a terminal on Linux or macOS (on Windows, use
WSL). You don't need a cloud account, a cluster, or any knowledge of Kubernetes.

## 1. Install bh

```sh
go install github.com/ccn8-caleb/build-helpers/cmd/bh@latest
bh --version
```

You should see a line that starts with `bh version`.

> **"command not found"?** Go puts programs in a directory your shell doesn't search yet. Run
> `export PATH="$PATH:$(go env GOPATH)/bin"` and try again. To keep it, add that line to your shell's
> startup file, such as `~/.bashrc` or `~/.zshrc`.

## 2. Make something to check

This creates a practice folder with one small Kubernetes file in it. Paste the whole block:

```sh
mkdir -p bh-practice/k8s
cd bh-practice
cat > k8s/web.yaml <<'EOF'
apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
spec:
  selector:
    matchLabels: {app: web}
  template:
    metadata:
      labels: {app: web}
    spec:
      containers:
        - name: web
          image: nginx:latest
EOF
```

The file asks for a web server, nginx. The mistake is on the last line: `latest` means "whatever is
newest today", so the same file can run something different tomorrow.

## 3. Catch the mistake

```sh
bh k8s image-lint k8s/
echo "exit code: $?"
```

It prints:

```text
k8s/web.yaml:14: nginx:latest: uses :latest
bh kubernetes image-lint: 1 image problem(s) in 1 file(s) scanned
exit code: 1
```

The first line is the finding: the file, the line and what's wrong. The second says which command
failed and why. The **exit code** is how a pipeline knows: anything but `0` stops the job.

## 4. Fix it

Change `nginx:latest` to `nginx:1.29.1` in your editor, or paste this. Then check again:

```sh
sed 's/nginx:latest/nginx:1.29.1/' k8s/web.yaml > fixed.yaml
mv fixed.yaml k8s/web.yaml
bh k8s image-lint k8s/
echo "exit code: $?"
```

It prints:

```text
1 file(s) scanned, no image problems
exit code: 0
```

## 5. Get a command wrong

Leave a letter out, to see what happens:

```sh
bh k8s image-lnt k8s/
echo "exit code: $?"
```

It prints:

```text
bh kubernetes: unknown command "image-lnt" for "bh kubernetes"

Did you mean this?
	image-lint

Run 'bh kubernetes --help' for usage.
exit code: 2
```

This time it's `2`, not `1`. Every `bh` command uses the same three codes, so you can always tell a
problem in your files from a mistake in your pipeline:

| Exit code | Meaning |
| --- | --- |
| `0` | It worked |
| `1` | It ran, and found a problem or failed |
| `2` | It was called wrong |

You can find any command this way: `bh --help` lists the groups, `bh k8s --help` lists a group's
commands, and `bh k8s image-lint --help` shows one command's flags with examples.

## 6. Keep a record

`bh run` runs any command, not only `bh`'s own. It adds the time it took, and with `--report` it
writes the result to a file. Run two commands with the same report:

```sh
bh run --report report.json --name "check images" -- bh k8s image-lint k8s/
bh run --report report.json --name "list files" -- ls k8s
```

It prints:

```text
==> check images
1 file(s) scanned, no image problems
==> check images: ok in 0.0s
==> list files
web.yaml
==> list files: ok in 0.0s
```

Everything after `--` is the command, exactly as you'd type it without `bh`. Now read the report:

```sh
bh report summary report.json
```

It prints:

```text
STEP          DIR  OUTCOME  DURATION  DETAILS
check images  .    ok       0.0s
list files    .    ok       0.0s

2 commands: 2 ok; 0.0s in all
```

Your times may differ. In a job with twenty steps, this table shows at a glance which one failed and
which one is slow.

## 7. Put it in a pipeline

The commands are the same in a pipeline. In a repository of your own that has Kubernetes files, change
`k8s/` to the folder they're in, and add one of these.

**GitHub Actions**, as `.github/workflows/checks.yml`:

```yaml
name: checks
on: [pull_request]
permissions:
  contents: read
jobs:
  images:
    runs-on: ubuntu-latest
    env:
      BH_REPORT: report.json      # the same as --report, for every step
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with:
          go-version: stable
          cache: false            # there's no Go code of yours to cache
      - run: go install github.com/ccn8-caleb/build-helpers/cmd/bh@latest
      - run: bh run --name "check images" -- bh k8s image-lint k8s/
      - if: always()              # also when the check failed
        run: bh report summary -o markdown | bh gh summary
```

**GitLab CI/CD**, in `.gitlab-ci.yml`:

```yaml
images:
  image: golang:1.26
  variables:
    BH_REPORT: report.json        # the same as --report, for every step
  before_script:
    - go install github.com/ccn8-caleb/build-helpers/cmd/bh@latest
  script:
    - bh run --name "check images" -- bh k8s image-lint k8s/
  after_script:                   # also when the check failed
    - bh report summary
```

Open a pull request on GitHub, or push to GitLab. **To see that it works, break it on purpose:** use
`:latest` in a file, and the job fails with the finding from step 3. On GitHub, the table from step 6
is on the run's summary page. On GitLab, it's at the end of the job's log.

> `bh` is in alpha, so a new release can change a command. Before you rely on it, replace `latest` with
> the version you've tested, such as `v0.2.0`. The [changelog](/changelog/) says what each one changed.

## Where to go next

You're done with the practice folder, so you can delete `bh-practice`.

| You want to | Go to |
| --- | --- |
| Do more in a pipeline: Terraform plans, images, deploys | [GitHub Actions](guides/github-actions.md) or [GitLab CI/CD](guides/gitlab-ci.md) |
| Know exactly what `image-lint` checks | [Lint image references](helpers/kubernetes.md#lint-image-references) |
| Run one command in many folders | [Many directories](helpers/run.md#many-directories) |
| Complete commands with Tab | [Shell completion](guides/shell-completion.md) |
| See everything `bh` can do | [What bh does](index.md#what-bh-does) |
