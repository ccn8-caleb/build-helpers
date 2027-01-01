//go:build e2e

package e2e

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The scenarios every deploy target runs, in order, against a service and
// its pre-environment.
//
//  1. canary deploy of a good image to the pre-environment: succeeds
//  2. stable deploy of the same image to the main service: succeeds
//  3. cleanup of the pre-environment: scales it from 1 to 0
//  4. canary deploy of an image that was never pushed: fails, and the
//     pre-environment is scaled back to 0
//  5. canary deploy of an image whose container exits at once: fails,
//     with the crash visible in the log where the target can show it, and
//     the pre-environment is scaled back to 0
//
// After each step that scales the pre-environment, the count is read from
// the cloud or the cluster, not from bh. Cleanup comes before the failing
// canaries because they leave nothing for it to scale down.

var (
	bh     string     // the bh binary under test, built in TestMain
	runID  string     // makes this run's tags unique
	images = "images" // the test images' Dockerfiles, next to this file
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "bh-e2e-")
	if err != nil {
		panic(err)
	}
	bh = filepath.Join(dir, "bh")
	build := exec.Command("go", "build", "-o", bh, "../../cmd/bh")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "building bh:", err)
		os.Exit(1)
	}
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	runID = hex.EncodeToString(b)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// envDir is where the Makefile checks out infra-nexus's e2e
// environments (testenv-fetch), relative to this package.
const envDir = "../.nexus/environments/bh-e2e/"

// outputs reads an environment's `terraform output -json` as strings;
// disabled parts are null and come back as "". It skips the test if the
// environment hasn't been applied.
func outputs(t *testing.T, env string) map[string]string {
	t.Helper()
	out, err := exec.Command("terraform", "-chdir="+envDir+env, "output", "-json").Output()
	if err != nil {
		t.Skipf("no terraform outputs for the %s environment (apply it first: make testenv-%s-up): %v", env, env, err)
	}
	var raw map[string]struct {
		Value any `json:"value"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 {
		t.Skipf("the %s environment has no outputs; apply it first: make testenv-%s-up", env, env)
	}
	vals := map[string]string{}
	for k, v := range raw {
		if s, ok := v.Value.(string); ok {
			vals[k] = s
		}
	}
	return vals
}

// result is one bh invocation.
type result struct {
	code           int
	stdout, stderr string
}

// run runs a command with env added to the current environment, logging
// its output.
func run(t *testing.T, env map[string]string, name string, args ...string) result {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Env = os.Environ()
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	r := result{stdout: stdout.String(), stderr: stderr.String()}
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		r.code = exit.ExitCode()
	case err != nil:
		t.Fatalf("%s: %v", name, err)
	}
	t.Logf("$ %s %s  (exit %d)\n%s%s", filepath.Base(name), strings.Join(args, " "), r.code, r.stdout, r.stderr)
	return r
}

// buildImages builds the good and crashing test images locally.
func buildImages(t *testing.T) {
	t.Helper()
	for _, img := range []string{"good", "crash"} {
		r := run(t, nil, "docker", "build", "--platform", "linux/amd64", "-q",
			"--build-arg", "RUN_ID="+runID, "-t", "bh-e2e-app:"+img, filepath.Join(images, img))
		if r.code != 0 {
			t.Fatalf("building the %s image failed", img)
		}
	}
}

// push pushes both test images with bh release push and returns the
// generated tag of the good one. The crashing image gets a fixed tag.
func push(t *testing.T, base map[string]string) string {
	t.Helper()
	good := run(t, with(base, map[string]string{"SOURCE_IMAGE": "bh-e2e-app:good", "TAG": "auto"}), bh, "release", "push")
	if good.code != 0 {
		t.Fatal("pushing the good image failed")
	}
	crash := run(t, with(base, map[string]string{"SOURCE_IMAGE": "bh-e2e-app:crash", "TAG": "crash-" + runID}), bh, "release", "push")
	if crash.code != 0 {
		t.Fatal("pushing the crashing image failed")
	}
	ref := strings.TrimSpace(good.stdout)
	return ref[strings.LastIndex(ref, ":")+1:]
}

// target is one deploy target's settings and what its logs show on a
// crash.
type target struct {
	name      string            // for reading the test log
	env       map[string]string // registry, cluster/group, namespace, ...
	main, pre string            // CONTAINER_SERVICE of the service and its pre-environment
	crashSays string            // a string the crash scenario's log must contain; "" to only check the exit code
	// count is the command that prints how many tasks or replicas a
	// service is set to run.
	count func(service string) []string
}

// wantCount fails the test unless the service is set to run want tasks,
// asking the cloud or the cluster itself.
func (tg target) wantCount(t *testing.T, service string, want int) {
	t.Helper()
	args := tg.count(service)
	r := run(t, nil, args[0], args[1:]...)
	if r.code != 0 {
		t.Fatalf("reading %s's count failed", service)
	}
	if got := strings.TrimSpace(r.stdout); got != strconv.Itoa(want) {
		t.Errorf("%s is set to run %q, want %d", service, got, want)
	}
}

// scaledBack checks what a failed canary leaves behind: a pre-environment
// at 0, and a log that says so.
func (tg target) scaledBack(t *testing.T, r result) {
	t.Helper()
	if !strings.Contains(r.stderr, "canary failed") || strings.Contains(r.stderr, "failed too") {
		t.Error("bh didn't report scaling the pre-environment back")
	}
	tg.wantCount(t, tg.pre, 0)
}

// deploymentCount returns the target.count of a cluster's deployments.
func deploymentCount(kc string) func(string) []string {
	return func(name string) []string {
		return []string{"kubectl", "--kubeconfig", kc, "-n", "bh-e2e", "get", "deployment", name, "-o", "jsonpath={.spec.replicas}"}
	}
}

// scenarios runs the five scenarios against a target.
func scenarios(t *testing.T, tg target, goodTag string) {
	deploy := func(service, tag, mode string) result {
		return run(t, with(tg.env, map[string]string{
			"CONTAINER_SERVICE": service, "TAG": tag, "DEPLOYMENT_MODE": mode,
		}), bh, "release", "deploy", "--timeout", "20m")
	}
	t.Run("canary_good", func(t *testing.T) {
		if r := deploy(tg.pre, goodTag, "canary"); r.code != 0 {
			t.Fatalf("exit %d, want 0", r.code)
		}
		tg.wantCount(t, tg.pre, 1)
	})
	t.Run("stable_good", func(t *testing.T) {
		if r := deploy(tg.main, goodTag, "stable"); r.code != 0 {
			t.Fatalf("exit %d, want 0", r.code)
		}
	})
	t.Run("cleanup", func(t *testing.T) {
		if r := run(t, with(tg.env, map[string]string{"CONTAINER_SERVICE": tg.pre}), bh, "release", "cleanup", "--timeout", "15m"); r.code != 0 {
			t.Fatalf("exit %d, want 0", r.code)
		}
		tg.wantCount(t, tg.pre, 0)
	})
	t.Run("canary_missing_image", func(t *testing.T) {
		r := deploy(tg.pre, "missing-"+runID, "canary")
		if r.code != 1 {
			t.Fatalf("exit %d, want 1", r.code)
		}
		notTimedOut(t, r)
		tg.scaledBack(t, r)
	})
	t.Run("canary_crash", func(t *testing.T) {
		r := deploy(tg.pre, "crash-"+runID, "canary")
		if r.code != 1 {
			t.Fatalf("exit %d, want 1", r.code)
		}
		notTimedOut(t, r)
		if tg.crashSays != "" && !strings.Contains(r.stderr, tg.crashSays) {
			t.Errorf("the log doesn't show the crash (%q)", tg.crashSays)
		}
		tg.scaledBack(t, r)
	})
}

// noAccessRegistry, noAccessName and noAccessImage are an image in a
// registry the container apps can't pull from.
const (
	noAccessRegistry = "ghcr.io/ccn8-caleb"
	noAccessName     = "bh-e2e-no-access"
	noAccessImage    = noAccessRegistry + "/" + noAccessName + ":1"
)

// rejectedImage deploys an image Azure rejects while it updates a container
// app (#48): one in a registry the app can't pull from. Azure then rejects
// every later update too, until one names a good image, so bh has to put
// the previous one back. It's tried as a canary on the pre-environment, and
// with bh aca deploy on the main app, which must still scale to 0 and back
// afterwards (the environment caps apps at 1 replica).
func rejectedImage(t *testing.T, tg target) {
	image := func(t *testing.T, app string) string {
		t.Helper()
		r := run(t, nil, "az", "containerapp", "show", "-g", tg.env["CONTAINER_GROUP"], "-n", app,
			"--query", "properties.template.containers[0].image", "-o", "tsv")
		if r.code != 0 {
			t.Fatalf("reading %s's image failed", app)
		}
		return strings.TrimSpace(r.stdout)
	}
	// putBack checks that Azure rejected the image, and that the app has
	// the one from before again.
	putBack := func(t *testing.T, r result, app, before string) {
		t.Helper()
		if r.code != 1 {
			t.Fatalf("exit %d, want 1", r.code)
		}
		if !strings.Contains(r.stderr, "Azure rejected the update") || !strings.Contains(r.stderr, "back on "+before) {
			t.Error("bh didn't report putting the previous image back")
		}
		if now := image(t, app); now != before {
			t.Errorf("%s has the image %s, want %s", app, now, before)
		}
	}
	t.Run("canary_rejected_image", func(t *testing.T) {
		before := image(t, tg.pre)
		r := run(t, with(tg.env, map[string]string{
			"DEPLOY_TARGET": "aca", "CONTAINER_SERVICE": tg.pre, "DEPLOYMENT_MODE": "canary",
			"DOCKER_REGISTRY_URI": noAccessRegistry, "DEST_IMAGE": noAccessName, "TAG": "1",
		}), bh, "release", "deploy", "--timeout", "10m")
		putBack(t, r, tg.pre, before)
		tg.scaledBack(t, r)
	})
	t.Run("deploy_rejected_image", func(t *testing.T) {
		before := image(t, tg.main)
		env := with(tg.env, map[string]string{"CONTAINER_SERVICE": tg.main})
		r := run(t, env, bh, "aca", "deploy", "-i", noAccessImage, "--timeout", "10m")
		putBack(t, r, tg.main, before)
		tg.wantCount(t, tg.main, 1)
		for _, n := range []int{0, 1} {
			if r := run(t, env, bh, "aca", "scale", "--min-replicas", strconv.Itoa(n), "--timeout", "10m"); r.code != 0 {
				t.Fatalf("scaling to %d afterwards: exit %d, want 0", n, r.code)
			}
			tg.wantCount(t, tg.main, n)
		}
	})
}

// unfinishedUpdate scales the pre-environment of a container app back to 0
// while Azure is still updating it. Until the update is done, the app shows
// the minimum from before it, so bh has to wait for that, or it takes the
// app for scaled to 0 already. First the update is a canary's whose time runs
// out, then one that something else started. goodTag is an image that works.
func unfinishedUpdate(t *testing.T, tg target, goodTag string) {
	t.Run("canary_timed_out", func(t *testing.T) {
		// Long enough to start the update, which takes 10 to 20 seconds, and
		// too short to finish it.
		r := run(t, with(tg.env, map[string]string{
			"CONTAINER_SERVICE": tg.pre, "TAG": goodTag, "DEPLOYMENT_MODE": "canary",
		}), bh, "release", "deploy", "--timeout", "6s")
		if r.code != 1 || !strings.Contains(r.stderr, "the time ran out") {
			t.Errorf("exit %d, want 1, because the time ran out", r.code)
		}
		tg.scaledBack(t, r)
	})
	t.Run("scale_during_update", func(t *testing.T) {
		if r := run(t, nil, "az", "containerapp", "update", "-g", tg.env["CONTAINER_GROUP"], "-n", tg.pre,
			"--min-replicas", "1", "--no-wait", "-o", "none"); r.code != 0 {
			t.Fatal("starting the update failed")
		}
		r := run(t, with(tg.env, map[string]string{"CONTAINER_SERVICE": tg.pre}), bh, "aca", "scale", "--min-replicas", "0", "--timeout", "10m")
		if r.code != 0 {
			t.Fatalf("exit %d, want 0", r.code)
		}
		if !strings.Contains(r.stderr, "waiting for Azure to finish an update") {
			t.Error("bh didn't wait for the update that was running")
		}
		tg.wantCount(t, tg.pre, 0)
	})
}

// notTimedOut fails the test if a deploy that was meant to fail only ran
// into its --timeout, or couldn't read the logs that explain the failure:
// bh should recognise the failure and say why.
func notTimedOut(t *testing.T, r result) {
	t.Helper()
	if strings.Contains(r.stderr, "gave up waiting") {
		t.Error("bh only gave up waiting: it didn't recognise the failure")
	}
	if strings.Contains(r.stderr, "couldn't read system logs") {
		t.Error("bh couldn't read the system logs that explain the failure")
	}
}

// kubeconfig fetches the cluster's credentials with bh and returns the
// kubeconfig's path.
func kubeconfig(t *testing.T, kubeconfigArgs ...string) string {
	t.Helper()
	r := run(t, nil, bh, append([]string{"k8s", "kubeconfig", "--dir", t.TempDir()}, kubeconfigArgs...)...)
	if r.code != 0 {
		t.Fatal("fetching cluster credentials failed")
	}
	return strings.TrimSpace(r.stdout)
}

// applyManifest applies the shared Kubernetes manifest.
func applyManifest(t *testing.T, kc string) {
	t.Helper()
	if r := run(t, nil, "kubectl", "--kubeconfig", kc, "apply", "-f", "../k8s/app.yaml"); r.code != 0 {
		t.Fatal("applying testenv/k8s/app.yaml failed")
	}
	if r := run(t, nil, "kubectl", "--kubeconfig", kc, "-n", "bh-e2e", "rollout", "status", "deployment/bh-e2e-app", "--timeout", "5m"); r.code != 0 {
		t.Fatal("the starting deployment didn't become ready")
	}
}

func with(base, extra map[string]string) map[string]string {
	m := map[string]string{}
	for k, v := range base {
		m[k] = v
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

// otherRegion returns an AWS region that isn't region.
func otherRegion(region string) string {
	if region == "us-west-2" {
		return "us-east-1"
	}
	return "us-west-2"
}

func TestAWS(t *testing.T) {
	out := outputs(t, "aws")
	base := map[string]string{
		"DOCKER_REGISTRY_URI": out["DOCKER_REGISTRY_URI"],
		"DEST_IMAGE":          out["DEST_IMAGE"],
		"AWS_REGION":          out["region"],
	}
	buildImages(t)
	tag := push(t, base)

	t.Run("ecs", func(t *testing.T) {
		if out["ecs_cluster"] == "" {
			t.Skip("ECS is disabled (enable_ecs = false)")
		}
		scenarios(t, target{
			name: "ecs", env: with(base, map[string]string{"CONTAINER_CLUSTER": out["ecs_cluster"]}),
			main: out["ecs_service"], pre: out["ecs_pre_service"],
			crashSays: "exit code 3",
			count: func(service string) []string {
				return []string{"aws", "ecs", "describe-services", "--region", out["region"], "--cluster", out["ecs_cluster"],
					"--services", service, "--query", "services[0].desiredCount", "--output", "text"}
			},
		}, tag)
	})
	t.Run("eks", func(t *testing.T) {
		if out["eks_cluster"] == "" {
			t.Skip("EKS is disabled (enable_eks = false)")
		}
		kc := kubeconfig(t, "-p", "aws", "--cluster", out["eks_cluster"], "--region", out["region"])
		applyManifest(t, kc)
		scenarios(t, target{
			name: "eks", env: with(base, map[string]string{
				"DEPLOY_TARGET": "k8s", "CONTAINER_CLUSTER": out["eks_cluster"], "KUBE_NAMESPACE": "bh-e2e",
				// Not where the cluster is: deploy and cleanup have to take
				// its region from the registry.
				"AWS_REGION": otherRegion(out["region"]),
			}),
			main: "bh-e2e-app", pre: "bh-e2e-app-pre",
			crashSays: "FATAL: bh e2e crash test",
			count:     deploymentCount(kc),
		}, tag)
	})
	t.Run("eks_gitops", func(t *testing.T) {
		if out["eks_cluster"] == "" {
			t.Skip("EKS is disabled (enable_eks = false)")
		}
		kc := kubeconfig(t, "-p", "aws", "--cluster", out["eks_cluster"], "--region", out["region"])
		gitops(t, kc, "eks", "aws", "Parameter Store")
	})
}

func TestAzure(t *testing.T) {
	out := outputs(t, "azure")
	base := map[string]string{
		"DOCKER_REGISTRY_URI": out["DOCKER_REGISTRY_URI"],
		"DEST_IMAGE":          out["DEST_IMAGE"],
		"CONTAINER_GROUP":     out["CONTAINER_GROUP"],
	}
	buildImages(t)
	tag := push(t, base)

	var aca target
	var pinned pinnedApp
	t.Run("aca", func(t *testing.T) {
		if out["aca_app"] == "" {
			t.Skip("Container Apps are disabled (enable_aca = false)")
		}
		// An Azure registry without a cluster means Container Apps.
		aca = target{
			name: "aca", env: base, main: out["aca_app"], pre: out["aca_pre_app"],
			crashSays: "exit code '3'", // from the revision's system logs
			count: func(app string) []string {
				return []string{"az", "containerapp", "show", "-g", out["CONTAINER_GROUP"], "-n", app,
					"--query", "properties.template.scale.minReplicas", "-o", "tsv"}
			},
		}
		scenarios(t, aca, tag)
		rejectedImage(t, aca)
		unfinishedUpdate(t, aca, tag)
		// The good image again, under a second tag: a change to deploy.
		r := run(t, with(base, map[string]string{"SOURCE_IMAGE": "bh-e2e-app:good", "TAG": "again-" + runID}), bh, "release", "push")
		if r.code != 0 {
			t.Fatal("pushing the good image again failed")
		}
		first, second := out["DOCKER_REGISTRY_URI"]+"/"+out["DEST_IMAGE"]+":"+tag, strings.TrimSpace(r.stdout)
		pinnedTraffic(t, aca, second)
		pinned = scalePinned(t, aca, first)
		waitApart(t, aca, second)
		twoContainersScaling(t, aca, first, second)
	})
	t.Run("aks", func(t *testing.T) {
		if out["aks_cluster"] == "" {
			t.Skip("AKS is disabled (enable_aks = false)")
		}
		kc := kubeconfig(t, "-p", "azure", "-g", out["CONTAINER_GROUP"], "--cluster", out["aks_cluster"])
		applyManifest(t, kc)
		// An Azure registry with a cluster means AKS.
		scenarios(t, target{
			name: "aks", env: with(base, map[string]string{
				"CONTAINER_CLUSTER": out["aks_cluster"], "KUBE_NAMESPACE": "bh-e2e",
			}),
			main: "bh-e2e-app", pre: "bh-e2e-app-pre",
			crashSays: "FATAL: bh e2e crash test",
			count:     deploymentCount(kc),
		}, tag)
	})
	t.Run("aks_gitops", func(t *testing.T) {
		if out["aks_cluster"] == "" {
			t.Skip("AKS is disabled (enable_aks = false)")
		}
		kc := kubeconfig(t, "-p", "azure", "-g", out["CONTAINER_GROUP"], "--cluster", out["aks_cluster"])
		gitops(t, kc, "aks", "azure", "Key Vault")
		publicCertificate(t, kc, out["CONTAINER_GROUP"], "Key Vault")
	})
	if aca.main != "" {
		idleAndWake(t, aca)
		stillRunning(t, aca, pinned)
	}
}
