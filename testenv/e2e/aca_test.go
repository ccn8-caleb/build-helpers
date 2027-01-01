//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// What bh aca has to get right that the shared scenarios don't show: an app
// with more than one container, room to scale, and a deploy and its wait as
// two commands. All of it runs on the main app, after the scenarios.

// acaAPI is the Container Apps API version the tests call through az rest.
const acaAPI = "2025-07-01"

// acaTemplate is the part of an app's template a deploy must not change,
// apart from one container's image.
type acaTemplate struct {
	Containers []struct {
		Name    string   `json:"name"`
		Image   string   `json:"image"`
		Command []string `json:"command"`
	} `json:"containers"`
	Scale struct {
		MinReplicas int `json:"minReplicas"`
		MaxReplicas int `json:"maxReplicas"`
		Rules       any `json:"rules"`
	} `json:"scale"`
}

// image returns the image of the named container, or "".
func (a acaTemplate) image(container string) string {
	for _, c := range a.Containers {
		if c.Name == container {
			return c.Image
		}
	}
	return ""
}

// acaShow reads one part of a container app, a JMESPath query, into out.
func (tg target) acaShow(t *testing.T, app, query string, out any) {
	t.Helper()
	r := run(t, nil, "az", "containerapp", "show", "-g", tg.env["CONTAINER_GROUP"], "-n", app, "--query", query, "-o", "json")
	if r.code != 0 {
		t.Fatalf("reading %s of %s failed", query, app)
	}
	if err := json.Unmarshal([]byte(r.stdout), out); err != nil {
		t.Fatalf("reading %s of %s: %v", query, app, err)
	}
}

// acaLatest is the name of the app's latest revision.
func (tg target) acaLatest(t *testing.T, app string) (revision string) {
	t.Helper()
	tg.acaShow(t, app, "properties.latestRevisionName", &revision)
	return revision
}

// acaChange runs an az containerapp command that changes the app.
func (tg target) acaChange(t *testing.T, app string, args ...string) {
	t.Helper()
	args = append([]string{"containerapp"}, append(args, "-g", tg.env["CONTAINER_GROUP"], "-n", app, "-o", "none")...)
	if r := run(t, nil, "az", args...); r.code != 0 {
		t.Fatalf("az %s failed", strings.Join(args[:3], " "))
	}
}

// acaReplicas counts the replicas of the app's latest revision.
func (tg target) acaReplicas(t *testing.T, app string) int {
	t.Helper()
	return tg.revisionReplicas(t, app, tg.acaLatest(t, app))
}

// revisionReplicas counts the replicas of one revision of the app.
func (tg target) revisionReplicas(t *testing.T, app, revision string) int {
	t.Helper()
	r := run(t, nil, "az", "containerapp", "replica", "list", "-g", tg.env["CONTAINER_GROUP"], "-n", app,
		"--revision", revision, "--query", "length(@)", "-o", "tsv")
	n, err := strconv.Atoi(strings.TrimSpace(r.stdout))
	if r.code != 0 || err != nil {
		t.Fatalf("counting the replicas of %s failed: %v", revision, err)
	}
	return n
}

// eventually calls ok every 10 seconds until it's true, and fails the test
// after limit.
func eventually(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(limit); !ok(); time.Sleep(10 * time.Second) {
		if time.Now().After(deadline) {
			t.Fatalf("gave up after %v waiting for %s", limit, what)
		}
	}
}

// load sends the URL a steady, light stream of requests until stop is
// called: enough for an HTTP scale rule to add replicas.
func load(url string) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	client := &http.Client{Timeout: 10 * time.Second}
	for range 10 {
		go func() {
			for ctx.Err() == nil {
				if req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil); err == nil {
					if resp, err := client.Do(req); err == nil {
						_, _ = io.Copy(io.Discard, resp.Body)
						resp.Body.Close()
					}
				}
				time.Sleep(100 * time.Millisecond)
			}
		}()
	}
	return cancel
}

// waitApart deploys without waiting, then waits with bh aca wait, as a
// pipeline does for a deploy something else started.
func waitApart(t *testing.T, tg target, image string) {
	t.Run("wait_apart", func(t *testing.T) {
		env := with(tg.env, map[string]string{"CONTAINER_SERVICE": tg.main})
		r := run(t, env, bh, "aca", "deploy", "-i", image, "--wait=false")
		revision := strings.TrimSpace(r.stdout)
		if r.code != 0 || revision == "" {
			t.Fatalf("deploy --wait=false: exit %d, revision %q", r.code, revision)
		}
		if r := run(t, env, bh, "aca", "wait", "--timeout", "10m"); r.code != 0 {
			t.Fatalf("wait: exit %d, want 0", r.code)
		}
		var ready string
		if tg.acaShow(t, tg.main, "properties.latestReadyRevisionName", &ready); ready != revision {
			t.Errorf("the ready revision is %s after the wait, want %s", ready, revision)
		}
	})
}

// pinnedTraffic pins the pre-environment's traffic to its current revision,
// where a new one would get no requests: bh must refuse to deploy and change
// nothing. With --allow-no-traffic it must deploy, and leave the traffic where
// it is. Then it runs the command bh suggests, after which bh must deploy
// without the flag.
// image is one the app can run.
func pinnedTraffic(t *testing.T, tg target, image string) {
	t.Run("deploy_pinned_traffic", func(t *testing.T) {
		az := func(args ...string) { t.Helper(); tg.acaChange(t, tg.pre, args...) }
		latest := func() string { t.Helper(); return tg.acaLatest(t, tg.pre) }
		deploy := func(args ...string) result {
			return run(t, with(tg.env, map[string]string{"CONTAINER_SERVICE": tg.pre}), bh,
				append([]string{"aca", "deploy", "-i", image, "--timeout", "10m"}, args...)...)
		}
		defer az("revision", "set-mode", "--mode", "single")
		az("revision", "set-mode", "--mode", "multiple")
		before := latest()
		az("ingress", "traffic", "set", "--revision-weight", before+"=100")
		if r := deploy(); r.code != 1 || !strings.Contains(r.stderr, "pinned to "+before+" (100%)") {
			t.Errorf("exit %d, want 1, because the traffic is pinned", r.code)
		}
		if now := latest(); now != before {
			t.Errorf("the latest revision is %s, want still %s", now, before)
		}
		if r := deploy("--allow-no-traffic"); r.code != 0 || !strings.Contains(r.stderr, "Warning: with --allow-no-traffic") {
			t.Errorf("with --allow-no-traffic: exit %d, want 0 and a warning", r.code)
		}
		if latest() == before {
			t.Error("--allow-no-traffic made no new revision")
		}
		var traffic []struct {
			RevisionName string `json:"revisionName"`
			Weight       int    `json:"weight"`
		}
		tg.acaShow(t, tg.pre, "properties.configuration.ingress.traffic", &traffic)
		if len(traffic) != 1 || traffic[0].RevisionName != before || traffic[0].Weight != 100 {
			t.Errorf("the traffic is %+v, want still all on %s", traffic, before)
		}
		az("ingress", "traffic", "set", "--revision-weight", "latest=100")
		if r := deploy("--wait=false"); r.code != 0 {
			t.Errorf("with the traffic on the latest revision: exit %d, want 0", r.code)
		}
	})
}

// pinnedApp is the pre-environment as scalePinned leaves it: three active
// revisions, by name.
type pinnedApp struct {
	serving string // has all the traffic, and a minimum of 1
	idle    string // has no traffic, and a minimum of 1
	latest  string // what bh aca scale made: no traffic, and a minimum of 0
}

// scalePinned has bh scale an app to 0 whose traffic is pinned to a revision
// with a minimum of 1. A revision can't be changed, so the minimum of 0 ends
// up on a new one only, and bh must fail and name the others. It leaves the
// app like that for stillRunning. image is one the app can run but doesn't.
func scalePinned(t *testing.T, tg target, image string) (p pinnedApp) {
	t.Run("scale_pinned", func(t *testing.T) {
		bhRun := func(code int, args ...string) result {
			t.Helper()
			r := run(t, with(tg.env, map[string]string{"CONTAINER_SERVICE": tg.pre}), bh, append(args, "--timeout", "10m")...)
			if r.code != code {
				t.Fatalf("bh %s: exit %d, want %d", strings.Join(args, " "), r.code, code)
			}
			return r
		}
		minimum := func(revision string) (n int) {
			t.Helper()
			r := run(t, nil, "az", "containerapp", "revision", "show", "-g", tg.env["CONTAINER_GROUP"], "-n", tg.pre,
				"--revision", revision, "--query", "properties.template.scale.minReplicas || `0`", "-o", "tsv")
			n, err := strconv.Atoi(strings.TrimSpace(r.stdout))
			if r.code != 0 || err != nil {
				t.Fatalf("reading the minimum of %s failed: %v", revision, err)
			}
			return n
		}
		var now pinnedApp
		bhRun(0, "aca", "scale", "--min-replicas", "1")
		now.serving = tg.acaLatest(t, tg.pre)
		tg.acaChange(t, tg.pre, "revision", "set-mode", "--mode", "multiple")
		tg.acaChange(t, tg.pre, "ingress", "traffic", "set", "--revision-weight", now.serving+"=100")
		bhRun(0, "aca", "deploy", "-i", image, "--allow-no-traffic")
		now.idle = tg.acaLatest(t, tg.pre)
		r := bhRun(1, "aca", "scale", "--min-replicas", "0")
		for _, want := range []string{now.serving + ": minimum 1, 100% of the traffic", now.idle + ": minimum 1, 0% of the traffic"} {
			if !strings.Contains(r.stderr, want) {
				t.Errorf("bh didn't say %q", want)
			}
		}
		now.latest = tg.acaLatest(t, tg.pre)
		if now.serving == now.idle || now.idle == now.latest {
			t.Fatalf("want three revisions, got %+v", now)
		}
		for revision, want := range map[string]int{now.serving: 1, now.idle: 1, now.latest: 0} {
			if got := minimum(revision); got != want {
				t.Errorf("%s has a minimum of %d, want %d", revision, got, want)
			}
		}
		p = now
	})
	return p
}

// stillRunning checks what scaling to 0 left running, once Azure has had
// time to scale in: the revision with the traffic, and the one without any
// but with a minimum of 1. Then it runs the commands bh release cleanup
// prints, after which the cleanup must succeed. It runs after idleAndWake,
// which waits longer than the cool-down.
func stillRunning(t *testing.T, tg target, p pinnedApp) {
	t.Run("aca_pinned_still_runs", func(t *testing.T) {
		if p.latest == "" {
			t.Skip("scale_pinned failed")
		}
		for revision, want := range map[string]int{p.serving: 1, p.idle: 1, p.latest: 0} {
			if got := tg.revisionReplicas(t, tg.pre, revision); got != want {
				t.Errorf("%s has %d replicas, want %d", revision, got, want)
			}
		}
		cleanup := func() result {
			return run(t, with(tg.env, map[string]string{"DEPLOY_TARGET": "aca", "CONTAINER_SERVICE": tg.pre}), bh, "release", "cleanup", "--timeout", "10m")
		}
		r := cleanup()
		if r.code != 1 {
			t.Fatalf("cleanup with revisions running: exit %d, want 1", r.code)
		}
		commands := 0
		for _, line := range strings.Split(r.stderr, "\n") {
			if args := strings.Fields(line); strings.HasPrefix(line, "  az containerapp ") {
				commands++
				if r := run(t, nil, "az", append(args[1:], "-o", "none")...); r.code != 0 {
					t.Fatalf("the command bh printed failed: %s", line)
				}
			}
		}
		if commands != 3 {
			t.Errorf("bh printed %d commands, want 3: one moves the traffic, two stop a revision", commands)
		}
		eventually(t, 2*time.Minute, "a cleanup that succeeds", func() bool { return cleanup().code == 0 })
	})
}

// twoContainersScaling gives the main app a sidecar and an HTTP scale rule
// with 1 to 3 replicas, then checks that a deploy changes one container's
// image and nothing else: on a quiet app, on one that's scaled out, and
// after Azure rejects the image. It leaves the app at a minimum of 0, for
// idleAndWake. first and second are two images the app can run.
func twoContainersScaling(t *testing.T, tg target, first, second string) {
	env := with(tg.env, map[string]string{"CONTAINER_SERVICE": tg.main})
	const query = "properties.template.{containers: containers, scale: scale}"
	// only fails the test unless the app's template is before, with the main
	// container's image changed to image.
	only := func(t *testing.T, before acaTemplate, image string) {
		t.Helper()
		var after acaTemplate
		tg.acaShow(t, tg.main, query, &after)
		for i := range before.Containers {
			if before.Containers[i].Name == tg.main {
				before.Containers[i].Image = image
			}
		}
		if !reflect.DeepEqual(after, before) {
			t.Errorf("the template is\n%+v\nwant\n%+v", after, before)
		}
	}
	template := func(t *testing.T) (a acaTemplate) {
		t.Helper()
		tg.acaShow(t, tg.main, query, &a)
		return a
	}

	ok := t.Run("two_containers", func(t *testing.T) {
		// The sidecar comes first, so a deploy that took the first container
		// would change the wrong one.
		type object = map[string]any
		size := object{"cpu": 0.25, "memory": "0.5Gi"}
		body, err := json.Marshal(object{"properties": object{"template": object{
			"containers": []object{
				{"name": "sidecar", "image": first, "command": []string{"sleep", "infinity"}, "resources": size},
				{"name": tg.main, "image": first, "resources": size},
			},
			"scale": object{"minReplicas": 1, "maxReplicas": 3, "rules": []object{
				{"name": "http", "http": object{"metadata": object{"concurrentRequests": "5"}}},
			}},
		}}})
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(t.TempDir(), "template.json")
		if err := os.WriteFile(file, body, 0o600); err != nil {
			t.Fatal(err)
		}
		var id string
		tg.acaShow(t, tg.main, "id", &id)
		if r := run(t, nil, "az", "rest", "--method", "patch", "--body", "@"+file,
			"--url", "https://management.azure.com"+id+"?api-version="+acaAPI); r.code != 0 {
			t.Fatal("adding the sidecar and the scale rule failed")
		}
		eventually(t, 5*time.Minute, "Azure to apply the template", func() bool {
			var state string
			tg.acaShow(t, tg.main, "properties.provisioningState", &state)
			return state != "InProgress" && len(template(t).Containers) == 2
		})
		if r := run(t, env, bh, "aca", "wait", "--timeout", "10m"); r.code != 0 {
			t.Fatalf("wait: exit %d, want 0", r.code)
		}
		before := template(t)
		if r := run(t, env, bh, "aca", "deploy", "--container", tg.main, "-i", second, "--timeout", "10m"); r.code != 0 {
			t.Fatalf("deploy: exit %d, want 0", r.code)
		}
		only(t, before, second)
	})
	if !ok {
		return
	}

	t.Run("scaled_out", func(t *testing.T) {
		var host string
		tg.acaShow(t, tg.main, "properties.configuration.ingress.fqdn", &host)
		stop := load("https://" + host + "/")
		defer stop()
		eventually(t, 5*time.Minute, "a second replica", func() bool { return tg.acaReplicas(t, tg.main) > 1 })
		before := template(t)
		// No --container: bh picks the one named like the app.
		if r := run(t, env, bh, "aca", "deploy", "-i", first, "--timeout", "10m"); r.code != 0 {
			t.Fatalf("deploy: exit %d, want 0", r.code)
		}
		only(t, before, first)
		eventually(t, 5*time.Minute, "the new revision to scale out", func() bool { return tg.acaReplicas(t, tg.main) > 1 })
	})

	t.Run("rejected_keeps_template", func(t *testing.T) {
		before := template(t)
		r := run(t, env, bh, "aca", "deploy", "-i", noAccessImage, "--timeout", "10m")
		if r.code != 1 || !strings.Contains(r.stderr, "back on "+before.image(tg.main)) {
			t.Errorf("exit %d, want 1, with the previous image put back", r.code)
		}
		only(t, before, before.image(tg.main))
		if r := run(t, env, bh, "aca", "scale", "--min-replicas", "0", "--timeout", "10m"); r.code != 0 {
			t.Fatalf("scaling to 0 afterwards: exit %d, want 0", r.code)
		}
	})
}

// idleAndWake checks what bh's docs say about a minimum of 0: the app goes
// idle by itself, and a request starts it again. Going idle takes at least
// the 5-minute cool-down, so this runs after the AKS tests.
func idleAndWake(t *testing.T, tg target) {
	t.Run("aca_idle", func(t *testing.T) {
		var scale struct {
			MinReplicas int    `json:"min"`
			Host        string `json:"host"`
		}
		tg.acaShow(t, tg.main, "{min: properties.template.scale.minReplicas, host: properties.configuration.ingress.fqdn}", &scale)
		if scale.MinReplicas != 0 {
			t.Skipf("the app's minimum is %d: twoContainersScaling didn't get to 0", scale.MinReplicas)
		}
		eventually(t, 15*time.Minute, "the app to go idle", func() bool { return tg.acaReplicas(t, tg.main) == 0 })
		resp := retryGet(t, &http.Client{Timeout: 2 * time.Minute}, "https://"+scale.Host+"/")
		if resp.code != http.StatusOK || !strings.Contains(resp.body, runID) {
			t.Errorf("got %d %q, want 200 from this run's image", resp.code, resp.body)
		}
		if tg.acaReplicas(t, tg.main) == 0 {
			t.Error("the app answered with no replicas")
		}
	})
}
