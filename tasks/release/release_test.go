package release

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ccn8-caleb/build-helpers/tasks/aca"
	"github.com/ccn8-caleb/build-helpers/tasks/ecs"
	"github.com/ccn8-caleb/build-helpers/tasks/kubernetes"
)

func TestResolveTarget(t *testing.T) {
	tests := []struct {
		target, provider, cluster, kubeContext string
		want, wantErr                          string
	}{
		{"", "aws", "prod", "", "ecs", ""},
		{"k8s", "aws", "prod", "", "k8s", ""}, // EKS has to be asked for
		{"", "azure", "", "", "aca", ""},
		{"", "azure", "aks-prod", "", "k8s", ""},
		{"", "generic", "prod", "", "", "set --target"},
		{"", "gcp", "", "", "", "set --target"},
		{"ecs", "generic", "prod", "", "ecs", ""}, // e.g. images on ghcr.io, deployed to ECS
		{"lambda", "aws", "", "", "", "unknown deploy target"},
		{"", "aws", "prod", "minikube", "k8s", ""},    // a context means Kubernetes
		{"ecs", "aws", "prod", "minikube", "ecs", ""}, // unless the target says otherwise
	}
	for _, tt := range tests {
		got, err := ResolveTarget(tt.target, tt.provider, tt.cluster, tt.kubeContext)
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ResolveTarget(%q, %q, %q) err = %v, want %q", tt.target, tt.provider, tt.cluster, err, tt.wantErr)
			}
			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("ResolveTarget(%q, %q, %q) = %q, %v; want %q", tt.target, tt.provider, tt.cluster, got, err, tt.want)
		}
	}
}

// fakeECS records update-service calls and fails every rollout.
type fakeECS struct {
	desired []string // --desired-count values, in order
	deploys int
	fail    bool
}

func (f *fakeECS) run(_ context.Context, args ...string) ([]byte, error) {
	j := func(v any) ([]byte, error) { return json.Marshal(v) }
	switch args[1] {
	case "describe-services":
		dep := map[string]any{"status": "PRIMARY", "taskDefinition": "td:1", "rolloutState": "COMPLETED"}
		if f.deploys > 0 {
			state := "COMPLETED"
			if f.fail {
				state = "FAILED"
			}
			dep = map[string]any{"status": "PRIMARY", "taskDefinition": "td:2", "rolloutState": state}
		}
		return j(map[string]any{"services": []any{map[string]any{
			"status": "ACTIVE", "desiredCount": 0, "taskDefinition": "td:1", "deployments": []any{dep}}}})
	case "describe-task-definition":
		return j(map[string]any{"taskDefinition": map[string]any{
			"family": "api", "containerDefinitions": []any{map[string]any{"name": "api", "image": "old"}}}})
	case "register-task-definition":
		return j(map[string]any{"taskDefinition": map[string]any{"taskDefinitionArn": "td:2"}})
	case "update-service":
		for i, a := range args {
			if a == "--desired-count" {
				f.desired = append(f.desired, args[i+1])
			}
			if a == "--task-definition" {
				f.deploys++
			}
		}
		return j(map[string]any{})
	case "list-tasks":
		return j(map[string]any{"taskArns": []string{}})
	}
	return j(map[string]any{})
}

func TestCanaryDeploy(t *testing.T) {
	for _, fail := range []bool{false, true} {
		f := &fakeECS{fail: fail}
		var log, out bytes.Buffer
		c := &ecs.Client{Run: f.run, Log: &log, Poll: time.Millisecond}
		tf := targetFlags{ecs: ecs.Target{Cluster: "staging", Service: "api"}}
		err := deployECS(context.Background(), &out, c, tf, "repo/api:main__1a2b3c4d-7", ModeCanary, 1, true)

		want := "1"
		if fail {
			want = "1 0" // scaled up, then back to 0
		}
		if got := strings.Join(f.desired, " "); got != want {
			t.Errorf("fail=%v: desired counts %q, want %q\n%s", fail, got, want, log.String())
		}
		if (err != nil) != fail {
			t.Errorf("fail=%v: err = %v", fail, err)
		}
		if !fail && out.String() != "repo/api:main__1a2b3c4d-7\n" {
			t.Errorf("stdout = %q", out.String())
		}
	}
}

func TestStableDeployDoesNotScale(t *testing.T) {
	f := &fakeECS{}
	c := &ecs.Client{Run: f.run, Log: &bytes.Buffer{}, Poll: time.Millisecond}
	tf := targetFlags{ecs: ecs.Target{Cluster: "prod", Service: "api"}}
	if err := deployECS(context.Background(), &bytes.Buffer{}, c, tf, "repo/api:v1", ModeStable, 1, true); err != nil {
		t.Fatal(err)
	}
	if len(f.desired) != 0 {
		t.Errorf("stable deploy changed the desired count: %v", f.desired)
	}
}

// fakeAZ records az containerapp updates; the new revision fails when fail
// is set. An update to the image reject fails the way Azure does: it
// leaves the app Failed with that image, and every update carrying it
// fails until another image replaces it.
type fakeAZ struct {
	updates []string
	fail    bool
	reject  string
	image   string // the app's image; "old" when empty
	failed  bool
}

func (f *fakeAZ) run(_ context.Context, args ...string) ([]byte, error) {
	j := func(v any) ([]byte, error) { return json.Marshal(v) }
	if f.image == "" {
		f.image = "old"
	}
	state := "Succeeded"
	if f.failed {
		state = "Failed"
	}
	app := map[string]any{"name": "api", "properties": map[string]any{
		"provisioningState": state, "latestRevisionName": "api--r2", "latestReadyRevisionName": "api--r2",
		"template": map[string]any{"containers": []any{map[string]any{"name": "api", "image": f.image}}}}}
	switch args[1] {
	case "show":
		return j(app)
	case "update":
		f.updates = append(f.updates, strings.Join(args, " "))
		for i, a := range args {
			if a == "--image" {
				f.image = args[i+1]
			}
		}
		f.failed = f.reject != "" && f.image == f.reject
		if f.failed {
			return nil, fmt.Errorf("exit status 1")
		}
		return j(app)
	case "revision":
		state, running := "Provisioned", "Running"
		if f.fail {
			state, running = "Failed", "Failed"
		}
		return j(map[string]any{"name": "api--r2", "properties": map[string]any{
			"provisioningState": state, "runningState": running, "healthState": "Healthy", "replicas": 1}})
	}
	return []byte(""), nil
}

func TestCanaryDeployACA(t *testing.T) {
	for _, fail := range []bool{false, true} {
		f := &fakeAZ{fail: fail}
		var log, out bytes.Buffer
		c := &aca.Client{Run: f.run, Log: &log, Poll: time.Millisecond}
		tf := targetFlags{group: "rg", ecs: ecs.Target{Service: "api"}}
		err := deployACA(context.Background(), &out, c, tf, "myreg.azurecr.io/api:main__1a2b3c4d-7", ModeCanary, 1, true)
		if (err != nil) != fail {
			t.Errorf("fail=%v: err = %v", fail, err)
		}
		if len(f.updates) == 0 || !strings.Contains(f.updates[0], "--image myreg.azurecr.io/api:main__1a2b3c4d-7") ||
			!strings.Contains(f.updates[0], "--min-replicas 1") {
			t.Errorf("fail=%v: first update = %v", fail, f.updates)
		}
		if fail && (len(f.updates) != 2 || !strings.Contains(f.updates[1], "--min-replicas 0") || strings.Contains(f.updates[1], "--image")) {
			t.Errorf("failed canary should set min replicas back to 0: %v\n%s", f.updates, log.String())
		}
		if !fail && len(f.updates) != 1 {
			t.Errorf("successful canary made extra updates: %v", f.updates)
		}
	}
}

// #48: a canary image Azure rejects at update time. The deploy fails, the
// previous image goes back, and the scale-down that follows works.
func TestCanaryDeployACARejectedImage(t *testing.T) {
	f := &fakeAZ{reject: "ghcr.io/other/api:1"}
	var log, out bytes.Buffer
	c := &aca.Client{Run: f.run, Log: &log, Poll: time.Millisecond}
	tf := targetFlags{group: "rg", ecs: ecs.Target{Service: "api"}}
	if err := deployACA(context.Background(), &out, c, tf, "ghcr.io/other/api:1", ModeCanary, 1, true); err == nil {
		t.Fatal("deploy of a rejected image succeeded")
	}
	if f.failed || f.image != "old" {
		t.Errorf("app left failed=%v with %s\n%s", f.failed, f.image, log.String())
	}
	if strings.Contains(log.String(), "failed too") {
		t.Errorf("the scale-down failed:\n%s", log.String())
	}
	if len(f.updates) != 3 || !strings.Contains(f.updates[1], "--image old") || !strings.Contains(f.updates[2], "--min-replicas 0") {
		t.Errorf("updates = %q, want the canary, the image put back, and the scale-down", f.updates)
	}
}

func TestTargetRequirements(t *testing.T) {
	tests := []struct {
		tf       targetFlags
		provider string
		wantErr  string
	}{
		{targetFlags{ecs: ecs.Target{Cluster: "prod", Service: "api"}}, "aws", ""},
		{targetFlags{ecs: ecs.Target{Service: "api"}}, "aws", "needs --cluster"},
		{targetFlags{group: "rg", ecs: ecs.Target{Service: "api"}}, "azure", ""},
		{targetFlags{ecs: ecs.Target{Service: "api"}}, "azure", "needs --group"},
		{targetFlags{group: "rg", ecs: ecs.Target{Cluster: "aks", Service: "api"}}, "azure", ""},
		{targetFlags{ecs: ecs.Target{Cluster: "aks", Service: "api"}}, "azure", "resource group"},
		{targetFlags{target: "k8s", ecs: ecs.Target{Service: "api"}}, "aws", "needs --context"},
		{targetFlags{target: "k8s", ecs: ecs.Target{Service: "api"}, kube: kubernetes.Scope{Context: "minikube"}}, "generic", ""},
		{targetFlags{target: "k8s", ecs: ecs.Target{Cluster: "c", Service: "api"}}, "generic", "can't fetch cluster credentials"},
	}
	for i, tt := range tests {
		_, err := tt.tf.resolve(tt.provider)
		if (err == nil) != (tt.wantErr == "") || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
			t.Errorf("case %d: err = %v, want %q", i, err, tt.wantErr)
		}
	}
}
