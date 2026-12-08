package kubernetes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
)

// These tests run the bh kubernetes commands end to end against a fake
// kubectl (and az, aws, kubelogin for credentials).

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDeployCommand(t *testing.T) {
	env := clitest.New(t)
	env.Set("KUBE_NAMESPACE", "prod")
	env.Set("CONTAINER_SERVICE", "api")
	env.On("kubectl", clitest.Reply{Once: true, Stdout: jsonOf(t, dep("old", 1, 1, 2, 2, 2, 2))}, "get deployment api")
	env.On("kubectl", clitest.Reply{Stdout: jsonOf(t, dep("new", 2, 2, 2, 2, 2, 2))}, "get deployment api")
	env.On("kubectl", clitest.Reply{}, "set image")

	r := env.Run(Command(), "k8s", "deploy", "-i", "new", "--context", "staging")
	env.Expect(r, 0)
	if r.Stdout != "api=new\n" {
		t.Errorf("stdout = %q", r.Stdout)
	}
	env.MustCall("kubectl", "set image deployment/api api=new -n prod --context staging")
}

func TestDeployCommandFails(t *testing.T) {
	env := clitest.New(t)
	one := 1
	env.On("kubectl", clitest.Reply{Once: true, Stdout: jsonOf(t, dep("old", 1, 1, 1, 1, 1, 1))}, "get deployment api")
	env.On("kubectl", clitest.Reply{Stdout: jsonOf(t, dep("bad", 2, 2, 1, 2, 1, 1))}, "get deployment api")
	env.On("kubectl", clitest.Reply{}, "set image")
	env.On("kubectl", clitest.Reply{Stdout: jsonOf(t, map[string]any{"items": []Pod{pod("api-new-1", "bad", "CrashLoopBackOff", 2, &one)}})}, "get pods", "-l app=api")
	env.On("kubectl", clitest.Reply{Stdout: "panic: config missing\n"}, "logs api-new-1", "--previous")

	r := env.Run(Command(), "k8s", "deploy", "-d", "api", "-i", "bad")
	env.Expect(r, 1)
	for _, want := range []string{"CrashLoopBackOff", "Last logs of api-new-1", "panic: config missing"} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
	if r.Stdout != "" {
		t.Errorf("stdout = %q on failure", r.Stdout)
	}
}

func TestScaleCommand(t *testing.T) {
	env := clitest.New(t)
	env.On("kubectl", clitest.Reply{Once: true, Stdout: jsonOf(t, dep("img", 1, 1, 1, 1, 1, 1))}, "get deployment api")
	env.On("kubectl", clitest.Reply{Stdout: jsonOf(t, dep("img", 2, 2, 0, 0, 0, 0))}, "get deployment api")
	env.On("kubectl", clitest.Reply{}, "scale deployment api")

	r := env.Run(Command(), "kubernetes", "scale", "-d", "api", "--replicas", "0")
	env.Expect(r, 0)
	env.MustCall("kubectl", "scale deployment api --replicas 0")
	if !strings.Contains(r.Stderr, "api: replicas 1 -> 0") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}

	env = clitest.New(t)
	env.On("kubectl", clitest.Reply{Exit: 1, Stderr: "error: the server doesn't have a resource type\n"})
	env.Expect(env.Run(Command(), "k8s", "scale", "-d", "api", "--replicas", "1"), 1)
}

func TestKubeconfigCommandAKS(t *testing.T) {
	env := clitest.New(t)
	dir := t.TempDir()
	// get-credentials writes a kubeconfig that signs in with kubelogin.
	env.On("az", clitest.Reply{Script: `printf 'exec: kubelogin' > "$8"`}, "aks get-credentials")
	env.On("kubelogin", clitest.Reply{}, "convert-kubeconfig -l azurecli")

	r := env.Run(Command(), "k8s", "kubeconfig", "-p", "azure", "-g", "rg", "--cluster", "aks1", "--dir", dir)
	env.Expect(r, 0)
	file := filepath.Join(dir, "kubeconfig")
	if r.Stdout != file+"\n" {
		t.Errorf("stdout = %q, want %s", r.Stdout, file)
	}
	env.MustCall("az", "aks get-credentials --resource-group rg --name aks1 --file "+file+" --overwrite-existing")
	env.MustCall("kubelogin", "--kubeconfig "+file)
}

func TestKubeconfigCommandEKS(t *testing.T) {
	env := clitest.New(t)
	env.On("aws", clitest.Reply{}, "eks update-kubeconfig")
	r := env.Run(Command(), "k8s", "kubeconfig", "-p", "aws", "--cluster", "eks1", "--region", "eu-west-1")
	env.Expect(r, 0)
	file := strings.TrimSpace(r.Stdout)
	if !strings.HasPrefix(file, os.Getenv("TMPDIR")) {
		t.Errorf("kubeconfig %q isn't in a new temporary directory", file)
	}
	env.MustCall("aws", "eks update-kubeconfig --name eks1 --kubeconfig "+file+" --region eu-west-1")
	env.MustNotCall("kubelogin")

	env = clitest.New(t)
	env.On("aws", clitest.Reply{Exit: 255})
	env.Expect(env.Run(Command(), "k8s", "kubeconfig", "-p", "aws", "--cluster", "eks1"), 1)
}

// jobFile writes a manifest for job-run to read. Its content doesn't
// matter: the fake kubectl answers for it.
func jobFile(t *testing.T, env *clitest.Env) string {
	t.Helper()
	f := filepath.Join(env.Dir(), "smoke.yaml")
	if err := os.WriteFile(f, []byte("kind: Job\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

const (
	smokeManifest = `{"kind":"Job","metadata":{"name":"smoke","namespace":"app"}}`
	smokeCreated  = `{"kind":"Job","metadata":{"name":"smoke","namespace":"app","uid":"u-1"}}`
)

func TestJobRunCommand(t *testing.T) {
	env := clitest.New(t)
	f := jobFile(t, env)
	env.On("kubectl", clitest.Reply{Stdout: smokeManifest}, "create --dry-run=client -f "+f)
	env.On("kubectl", clitest.Reply{}, "delete job smoke --ignore-not-found --wait")
	env.On("kubectl", clitest.Reply{Stdout: smokeCreated}, "create -f "+f)
	env.On("kubectl", clitest.Reply{Stdout: `{"status":{"succeeded":1,"conditions":[{"type":"Complete","status":"True"}]}}`}, "get job smoke")
	env.On("kubectl", clitest.Reply{Stdout: `{"items":[{"metadata":{"name":"smoke-a"},"status":{"phase":"Succeeded"}}]}`}, "get pods -l batch.kubernetes.io/controller-uid=u-1")
	env.On("kubectl", clitest.Reply{Stdout: "OK /readyz\n"}, "logs smoke-a --all-containers")

	r := env.Run(Command(), "k8s", "job-run", f, "--context", "kind")
	env.Expect(r, 0)
	if r.Stdout != "OK /readyz\n" {
		t.Errorf("stdout = %q, want the pod's logs", r.Stdout)
	}
	if !strings.Contains(r.Stderr, "job/smoke: 0 active, 1/1 succeeded, 0 failed") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	// The namespace comes from the manifest, since -n wasn't given.
	env.MustCall("kubectl", "delete job smoke --ignore-not-found --wait -n app --context kind")
	env.MustCall("kubectl", "get job smoke -n app --context kind -o json")
}

func TestJobRunCommandFails(t *testing.T) {
	env := clitest.New(t)
	f := jobFile(t, env)
	env.On("kubectl", clitest.Reply{Stdout: smokeManifest}, "create --dry-run=client")
	env.On("kubectl", clitest.Reply{}, "delete job smoke")
	env.On("kubectl", clitest.Reply{Stdout: smokeCreated}, "create -f")
	env.On("kubectl", clitest.Reply{Stdout: `{"status":{"failed":2,"conditions":[{"type":"Failed","status":"True","reason":"BackoffLimitExceeded","message":"Job has reached the specified backoff limit"}]}}`}, "get job smoke")
	env.On("kubectl", clitest.Reply{Stdout: `{"items":[{"metadata":{"name":"smoke-a"},"status":{"phase":"Failed","containerStatuses":[{"name":"check","state":{"terminated":{"exitCode":1,"reason":"Error"}}}]}}]}`}, "get pods")
	env.On("kubectl", clitest.Reply{Stdout: "connection refused\n"}, "logs smoke-a --all-containers --tail 30")

	r := env.Run(Command(), "k8s", "job-run", f)
	env.Expect(r, 1)
	for _, want := range []string{"job/smoke: BackoffLimitExceeded", "Last logs of smoke-a", "connection refused"} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
	if r.Stdout != "" {
		t.Errorf("stdout = %q on failure", r.Stdout)
	}
}

func TestJobRunCommandFailsFast(t *testing.T) {
	env := clitest.New(t)
	f := jobFile(t, env)
	env.On("kubectl", clitest.Reply{Stdout: `{"kind":"Job","metadata":{"generateName":"smoke-"}}`}, "create --dry-run=client")
	env.On("kubectl", clitest.Reply{Stdout: `{"kind":"Job","metadata":{"name":"smoke-x7","uid":"u-2"}}`}, "create -f")
	env.On("kubectl", clitest.Reply{Stdout: `{"status":{"active":1}}`}, "get job smoke-x7")
	env.On("kubectl", clitest.Reply{Stdout: `{"items":[{"metadata":{"name":"smoke-x7-a"},"status":{"phase":"Pending","containerStatuses":[{"name":"check","state":{"waiting":{"reason":"ImagePullBackOff","message":"not found"}}},{"name":"side","state":{"terminated":{"exitCode":2,"reason":"Error"}}}]}}]}`}, "get pods -l batch.kubernetes.io/controller-uid=u-2")
	env.On("kubectl", clitest.Reply{Exit: 1, Stderr: "container is waiting to start\n"}, "logs")

	r := env.Run(Command(), "k8s", "job-run", "-n", "ci", f)
	env.Expect(r, 1)
	for _, want := range []string{"pod smoke-x7-a, container check: ImagePullBackOff: not found", "a pod is in ImagePullBackOff"} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
	// generateName: every run is a new Job, so nothing is deleted.
	if c, ok := env.Called("kubectl", "delete"); ok {
		t.Errorf("deleted with generateName: %s", c)
	}
}

func TestJobRunCommandReportsFailedPods(t *testing.T) {
	env := clitest.New(t)
	f := jobFile(t, env)
	env.On("kubectl", clitest.Reply{Stdout: smokeManifest}, "create --dry-run=client")
	env.On("kubectl", clitest.Reply{}, "delete job smoke")
	env.On("kubectl", clitest.Reply{Stdout: smokeCreated}, "create -f")
	// A retry is running after a failed pod; --timeout ends the wait.
	env.On("kubectl", clitest.Reply{Stdout: `{"status":{"active":1,"failed":1}}`}, "get job smoke")
	env.On("kubectl", clitest.Reply{Stdout: `{"items":[{"metadata":{"name":"smoke-a"},"status":{"phase":"Failed","containerStatuses":[{"name":"check","state":{"terminated":{"exitCode":1,"reason":"Error"}}}]}}]}`}, "get pods")
	env.On("kubectl", clitest.Reply{Stdout: "boom\n"}, "logs smoke-a")

	r := env.Run(Command(), "k8s", "job-run", "--timeout", "1s", f)
	env.Expect(r, 1)
	for _, want := range []string{"pod smoke-a failed (container check: exit code 1, Error)", "gave up waiting", "boom"} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
}

func TestJobRunCommandBadManifest(t *testing.T) {
	env := clitest.New(t)
	f := jobFile(t, env)
	env.On("kubectl", clitest.Reply{Stdout: `{"kind":"Deployment","metadata":{"name":"api"}}`}, "create --dry-run=client")
	r := env.Run(Command(), "k8s", "job-run", f)
	env.Expect(r, 2)
	if !strings.Contains(r.Stderr, "holds a Deployment, want a Job") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	if c, ok := env.Called("kubectl", "create -f"); ok {
		t.Errorf("created from a bad manifest: %s", c)
	}

	// kubectl can't read it (or reach the cluster): a failure, not usage.
	env = clitest.New(t)
	f = jobFile(t, env)
	env.On("kubectl", clitest.Reply{Exit: 1, Stderr: "error: unable to recognize\n"})
	env.Expect(env.Run(Command(), "k8s", "job-run", f), 1)
}

func TestRolloutWaitCommand(t *testing.T) {
	env := clitest.New(t)
	env.On("kubectl", clitest.Reply{Stdout: "deployment \"api\" successfully rolled out\n"}, "deploy/api")
	env.On("kubectl", clitest.Reply{Stdout: "error: timed out waiting for the condition\n", Exit: 1}, "sts/db")

	r := env.Run(Command(), "k8s", "rollout-wait", "-n", "prod", "--timeout", "1m", "deploy/api", "sts/db")
	env.Expect(r, 1)
	for _, want := range []string{"==> deploy/api: ok", "==> sts/db: FAILED", "timed out waiting", "1 of 2 rollouts did not complete: sts/db"} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
	env.MustCall("kubectl", "rollout status --timeout=1m0s -n prod deploy/api")
}

func TestImageLintCommand(t *testing.T) {
	env := clitest.New(t)
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("ok.yaml", "image: ghcr.io/acme/api:v1\n")
	write("sub/bad.yml", "containers:\n  - image: nginx\n  - image: \"redis:latest\"\n")
	write(".git/ignored.yaml", "image: nginx\n")
	write("notes.txt", "image: nginx\n")

	r := env.Run(Command(), "k8s", "image-lint", dir)
	env.Expect(r, 1)
	bad := filepath.Join(dir, "sub", "bad.yml")
	want := bad + ":2: nginx: no tag (defaults to :latest)\n" + bad + ":3: redis:latest: uses :latest\n"
	if r.Stdout != want {
		t.Errorf("stdout = %q, want %q", r.Stdout, want)
	}
	if !strings.Contains(r.Stderr, "2 image problem(s) in 2 file(s) scanned") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}

	r = env.Run(Command(), "k8s", "image-lint", filepath.Join(dir, "ok.yaml"))
	env.Expect(r, 0)
	r = env.Run(Command(), "k8s", "image-lint", "--require-digest", filepath.Join(dir, "ok.yaml"))
	env.Expect(r, 1)
	r = env.Run(Command(), "k8s", "image-lint", filepath.Join(dir, "missing"))
	env.Expect(r, 1)
}

func TestCommandUsage(t *testing.T) {
	for _, args := range [][]string{
		{"k8s", "deploy", "-d", "api"},
		{"k8s", "deploy", "-i", "x"},
		{"k8s", "scale", "-d", "api"},
		{"k8s", "scale", "-d", "api", "--replicas", "-1"},
		{"k8s", "kubeconfig", "-p", "azure", "--cluster", "aks1"}, // no --group
		{"k8s", "kubeconfig", "-p", "gcp", "--cluster", "c"},
		{"k8s", "rollout-wait"},
		{"k8s", "rollout-wait", "api"},
		{"k8s", "job-run"},
		{"k8s", "job-run", "no-such-file.yaml"},
		{"k8s", "job-run", "."},
	} {
		env := clitest.New(t)
		if r := env.Run(Command(), args...); r.Code != 2 {
			t.Errorf("%q: exit %d, want 2\n%s", args, r.Code, r.Stderr)
		}
		if len(env.Calls()) != 0 {
			t.Errorf("%q: a tool was called on bad usage", args)
		}
	}
}

func TestCompletion(t *testing.T) {
	env := clitest.New(t)
	env.On("kubectl", clitest.Reply{Stdout: "namespace/default\nnamespace/prod\n"}, "get namespaces -o name")
	env.On("kubectl", clitest.Reply{Stdout: "staging\nprod-eks\n"}, "config get-contexts -o name")
	env.On("kubectl", clitest.Reply{Stdout: "deployment.apps/api\ndeployment.apps/worker\n"}, "get deployments -o name")
	env.On("kubectl", clitest.Reply{Stdout: "deployment.apps/api\nstatefulset.apps/db\n"}, "get deployments,statefulsets,daemonsets")

	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"k8s", "deploy", "-n", "p"}, "prod\n"},
		{[]string{"k8s", "deploy", "--context", "st"}, "staging\n"},
		{[]string{"k8s", "deploy", "-n", "prod", "-d", "w"}, "worker\n"},
		{[]string{"k8s", "rollout-wait", "deployment/api", ""}, "statefulset/db\n"},
		{[]string{"k8s", "rollout-wait", "-n", "d"}, "default\n"},
		{[]string{"k8s", "rollout-wait", "--context", "prod"}, "prod-eks\n"},
	} {
		r := env.Run(Command(), append([]string{"__complete"}, tt.args...)...)
		if got, _, _ := strings.Cut(r.Stdout, ":"); got != tt.want {
			t.Errorf("complete %q = %q, want %q", tt.args, got, tt.want)
		}
	}
	env.MustCall("kubectl", "get deployments -o name -n prod --request-timeout=1s")
}
