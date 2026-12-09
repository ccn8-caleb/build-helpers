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
	"strings"
	"testing"
)

// The scenarios every deploy target runs, in order, against a service and
// its pre-environment.
//
//  1. canary deploy of a good image to the pre-environment: succeeds
//  2. stable deploy of the same image to the main service: succeeds
//  3. canary deploy of an image that was never pushed: fails, and the
//     pre-environment is scaled back to 0
//  4. canary deploy of an image whose container exits at once: fails,
//     with the crash visible in the log where the target can show it
//  5. cleanup of the pre-environment: succeeds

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
	})
	t.Run("stable_good", func(t *testing.T) {
		if r := deploy(tg.main, goodTag, "stable"); r.code != 0 {
			t.Fatalf("exit %d, want 0", r.code)
		}
	})
	t.Run("canary_missing_image", func(t *testing.T) {
		r := deploy(tg.pre, "missing-"+runID, "canary")
		if r.code != 1 {
			t.Fatalf("exit %d, want 1", r.code)
		}
		notTimedOut(t, r)
		if !strings.Contains(r.stderr, "canary failed") || strings.Contains(r.stderr, "failed too") {
			t.Error("the pre-environment wasn't scaled back cleanly")
		}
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
	})
	t.Run("cleanup", func(t *testing.T) {
		if r := run(t, with(tg.env, map[string]string{"CONTAINER_SERVICE": tg.pre}), bh, "release", "cleanup", "--timeout", "15m"); r.code != 0 {
			t.Fatalf("exit %d, want 0", r.code)
		}
	})
}

// rejectedImage deploys an image Azure refuses at update time, one in a
// registry the app can't pull from (#48). Azure leaves the app Failed with
// that image and rejects every update that carries it, so bh puts the
// previous image back; the app must then take updates again (two replicas,
// then one, which the environment starts it with).
func rejectedImage(t *testing.T, env map[string]string, app string) {
	t.Run("rejected_image", func(t *testing.T) {
		target := with(env, map[string]string{"CONTAINER_SERVICE": app})
		r := run(t, target, bh, "aca", "deploy", "-i", "ghcr.io/ccn8-caleb/bh-e2e-no-access:1", "--timeout", "10m")
		if r.code != 1 {
			t.Fatalf("exit %d, want 1", r.code)
		}
		if !strings.Contains(r.stderr, "back on ") {
			t.Error("the previous image wasn't put back")
		}
		for _, n := range []string{"2", "1"} {
			if r := run(t, target, bh, "aca", "scale", "--min-replicas", n, "--timeout", "10m"); r.code != 0 {
				t.Fatalf("scaling to %s afterwards: exit %d, want 0", n, r.code)
			}
		}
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

// applyManifest fetches the cluster's credentials with bh and applies the
// shared Kubernetes manifest.
func applyManifest(t *testing.T, kubeconfigArgs ...string) {
	t.Helper()
	dir := t.TempDir()
	r := run(t, nil, bh, append([]string{"k8s", "kubeconfig", "--dir", dir}, kubeconfigArgs...)...)
	if r.code != 0 {
		t.Fatal("fetching cluster credentials failed")
	}
	kc := strings.TrimSpace(r.stdout)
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
		}, tag)
	})
	t.Run("eks", func(t *testing.T) {
		if out["eks_cluster"] == "" {
			t.Skip("EKS is disabled (enable_eks = false)")
		}
		applyManifest(t, "-p", "aws", "--cluster", out["eks_cluster"], "--region", out["region"])
		scenarios(t, target{
			name: "eks", env: with(base, map[string]string{
				"DEPLOY_TARGET": "k8s", "CONTAINER_CLUSTER": out["eks_cluster"], "KUBE_NAMESPACE": "bh-e2e",
			}),
			main: "bh-e2e-app", pre: "bh-e2e-app-pre",
			crashSays: "FATAL: bh e2e crash test",
		}, tag)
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

	t.Run("aca", func(t *testing.T) {
		if out["aca_app"] == "" {
			t.Skip("Container Apps are disabled (enable_aca = false)")
		}
		// An Azure registry without a cluster means Container Apps.
		scenarios(t, target{
			name: "aca", env: base, main: out["aca_app"], pre: out["aca_pre_app"],
			crashSays: "exit code '3'", // from the revision's system logs
		}, tag)
		rejectedImage(t, base, out["aca_app"]) // on the good image, after stable_good
	})
	t.Run("aks", func(t *testing.T) {
		if out["aks_cluster"] == "" {
			t.Skip("AKS is disabled (enable_aks = false)")
		}
		applyManifest(t, "-p", "azure", "-g", out["CONTAINER_GROUP"], "--cluster", out["aks_cluster"])
		// An Azure registry with a cluster means AKS.
		scenarios(t, target{
			name: "aks", env: with(base, map[string]string{
				"CONTAINER_CLUSTER": out["aks_cluster"], "KUBE_NAMESPACE": "bh-e2e",
			}),
			main: "bh-e2e-app", pre: "bh-e2e-app-pre",
			crashSays: "FATAL: bh e2e crash test",
		}, tag)
	})
}
