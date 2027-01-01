//go:build e2e

package e2e

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// localCluster is the kind cluster make e2e-local creates.
const localCluster = "bh-e2e"

// metricsServer is what gives the local cluster's autoscaler CPU figures.
// AKS has one built in.
const metricsServer = "https://github.com/kubernetes-sigs/metrics-server/releases/download/v0.9.2/components.yaml"

// TestLocal runs the release scenarios on a local kind cluster, then checks
// bh release on deployments with an autoscaler. It costs nothing, so what
// doesn't depend on a cloud belongs here. The images are loaded into the
// cluster instead of pushed: their registry doesn't exist, which also makes
// a missing image fail to pull.
func TestLocal(t *testing.T) {
	kc := os.Getenv("E2E_LOCAL_KUBECONFIG")
	if kc == "" {
		t.Skip("no local cluster (run make e2e-local)")
	}
	const registry, name = "registry.invalid", "bh-e2e-app"
	good, again := "good-"+runID, "again-"+runID
	buildImages(t)
	for tag, image := range map[string]string{good: "good", again: "good", "crash-" + runID: "crash"} {
		ref := registry + "/" + name + ":" + tag
		if r := run(t, nil, "docker", "tag", name+":"+image, ref); r.code != 0 {
			t.Fatalf("tagging %s failed", ref)
		}
		t.Cleanup(func() { run(t, nil, "docker", "rmi", ref) })
		if r := run(t, nil, "kind", "load", "docker-image", "--name", localCluster, ref); r.code != 0 {
			t.Fatalf("loading %s into the cluster failed", ref)
		}
	}
	applyManifest(t, kc)
	tg := target{
		name: "local", main: "bh-e2e-app", pre: "bh-e2e-app-pre",
		env: map[string]string{
			"KUBECONFIG": kc, "KUBE_CONTEXT": "kind-" + localCluster, "KUBE_NAMESPACE": "bh-e2e",
			"DOCKER_REGISTRY_URI": registry, "DEST_IMAGE": name,
		},
		crashSays: "FATAL: bh e2e crash test",
		count:     deploymentCount(kc),
	}
	t.Run("release", func(t *testing.T) { scenarios(t, tg, good) })
	t.Run("autoscaler", func(t *testing.T) { autoscaler(t, tg, kc, registry+"/"+name+":"+again) })
}

// autoscaler checks that bh release and a HorizontalPodAutoscaler don't
// fight over the replica count: a stable deploy keeps the count the
// autoscaler chose, a canary succeeds when the autoscaler raises its count,
// and a pre-environment scaled to 0 stays there, since Kubernetes stops
// autoscaling at 0. image is one the deployments don't run yet.
func autoscaler(t *testing.T, tg target, kc, image string) {
	kubectl := func(args ...string) result {
		return run(t, nil, "kubectl", append([]string{"--kubeconfig", kc}, args...)...)
	}
	count := func(t *testing.T, deployment string) int {
		t.Helper()
		args := tg.count(deployment)
		r := run(t, nil, args[0], args[1:]...)
		n, err := strconv.Atoi(strings.TrimSpace(r.stdout))
		if r.code != 0 || err != nil {
			t.Fatalf("reading %s's count failed: %v", deployment, err)
		}
		return n
	}
	deploy := func(service, tag, mode string) result {
		return run(t, with(tg.env, map[string]string{"CONTAINER_SERVICE": service, "TAG": tag, "DEPLOYMENT_MODE": mode}),
			bh, "release", "deploy", "--timeout", "5m")
	}
	// staysAtZero gives the autoscaler, which looks every 15 seconds, time
	// to act.
	staysAtZero := func(t *testing.T) {
		t.Helper()
		tg.wantCount(t, tg.pre, 0)
		time.Sleep(40 * time.Second)
		tg.wantCount(t, tg.pre, 0)
	}
	tag := image[strings.LastIndex(image, ":")+1:]

	// kind's kubelets have self-signed certificates.
	if r := kubectl("apply", "-f", metricsServer); r.code != 0 {
		t.Fatal("installing metrics-server failed")
	}
	if r := kubectl("-n", "kube-system", "patch", "deployment", "metrics-server", "--type", "json", "-p",
		`[{"op":"add","path":"/spec/template/spec/containers/0/args/-","value":"--kubelet-insecure-tls"}]`); r.code != 0 {
		t.Fatal("setting up metrics-server failed")
	}
	if r := kubectl("-n", "kube-system", "rollout", "status", "deployment/metrics-server", "--timeout", "3m"); r.code != 0 {
		t.Fatal("metrics-server didn't become ready")
	}
	if r := kubectl("apply", "-f", "../k8s/autoscalers.yaml"); r.code != 0 {
		t.Fatal("applying testenv/k8s/autoscalers.yaml failed")
	}

	t.Run("stable_scaled_out", func(t *testing.T) {
		if r := kubectl("-n", "bh-e2e", "create", "deployment", "bh-e2e-load", "--image", image, "--replicas", "2", "--",
			"sh", "-c", "while true; do wget -q -O /dev/null http://bh-e2e-app; done"); r.code != 0 {
			t.Fatal("starting the load failed")
		}
		defer kubectl("-n", "bh-e2e", "delete", "deployment", "bh-e2e-load", "--wait=false")
		eventually(t, 5*time.Minute, "the autoscaler to add replicas", func() bool { return count(t, tg.main) > 1 })
		if r := deploy(tg.main, tag, "stable"); r.code != 0 {
			t.Fatalf("exit %d, want 0", r.code)
		}
		if n := count(t, tg.main); n < 2 {
			t.Errorf("%d replicas after the deploy: it undid the autoscaler's", n)
		}
	})
	t.Run("canary", func(t *testing.T) {
		if r := deploy(tg.pre, tag, "canary"); r.code != 0 {
			t.Fatalf("exit %d, want 0", r.code)
		}
		eventually(t, 2*time.Minute, "the autoscaler's minimum of 2", func() bool { return count(t, tg.pre) == 2 })
	})
	t.Run("cleanup", func(t *testing.T) {
		if r := run(t, with(tg.env, map[string]string{"CONTAINER_SERVICE": tg.pre}), bh, "release", "cleanup", "--timeout", "5m"); r.code != 0 {
			t.Fatalf("exit %d, want 0", r.code)
		}
		staysAtZero(t)
	})
	t.Run("canary_crash", func(t *testing.T) {
		r := deploy(tg.pre, "crash-"+runID, "canary")
		if r.code != 1 {
			t.Fatalf("exit %d, want 1", r.code)
		}
		notTimedOut(t, r)
		tg.scaledBack(t, r)
		staysAtZero(t)
	})
}
