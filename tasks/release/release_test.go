package release

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
		var log bytes.Buffer
		c := &ecs.Client{Run: f.run, Log: &log, Poll: time.Millisecond}
		tf := targetFlags{ecs: ecs.Target{Cluster: "staging", Service: "api"}}
		count := 1
		err := ecsService(c, &tf).ship(context.Background(), "repo/api:main__1a2b3c4d-7", &count, true)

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
	}
}

func TestStableDeployDoesNotScale(t *testing.T) {
	f := &fakeECS{}
	c := &ecs.Client{Run: f.run, Log: &bytes.Buffer{}, Poll: time.Millisecond}
	tf := targetFlags{ecs: ecs.Target{Cluster: "prod", Service: "api"}}
	if err := ecsService(c, &tf).ship(context.Background(), "repo/api:v1", nil, true); err != nil {
		t.Fatal(err)
	}
	if len(f.desired) != 0 {
		t.Errorf("stable deploy changed the desired count: %v", f.desired)
	}
}

// fakeAZ records az containerapp updates; the new revision fails when fail
// is set.
type fakeAZ struct {
	updates []string
	fail    bool
}

func (f *fakeAZ) run(_ context.Context, args ...string) ([]byte, error) {
	j := func(v any) ([]byte, error) { return json.Marshal(v) }
	app := map[string]any{"name": "api", "properties": map[string]any{
		"provisioningState": "Succeeded", "latestRevisionName": "api--r2", "latestReadyRevisionName": "api--r2",
		"template": map[string]any{"containers": []any{map[string]any{"name": "api", "image": "old"}}}}}
	switch args[1] {
	case "show":
		return j(app)
	case "update":
		f.updates = append(f.updates, strings.Join(args, " "))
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
		var log bytes.Buffer
		c := &aca.Client{Run: f.run, Log: &log, Poll: time.Millisecond}
		tf := targetFlags{group: "rg", ecs: ecs.Target{Service: "api"}}
		count := 1
		err := acaService(c, &tf).ship(context.Background(), "myreg.azurecr.io/api:main__1a2b3c4d-7", &count, true)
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

// TestShip covers what every target shares: a failed canary goes to 0, on a
// context of its own, and the deploy's error is the one returned.
func TestShip(t *testing.T) {
	one := 1
	for _, tt := range []struct {
		name             string
		canary           *int
		deployErr, toErr error
		wantZeroed       bool
		wantLog          string
	}{
		{name: "stable"},
		{name: "stable fails", deployErr: errors.New("crashed")},
		{name: "canary", canary: &one},
		{name: "canary fails", canary: &one, deployErr: errors.New("crashed"), wantZeroed: true,
			wantLog: "api: canary failed, scaling back to 0\n"},
		{name: "scaling back fails too", canary: &one, deployErr: errors.New("crashed"), toErr: errors.New("denied"), wantZeroed: true,
			wantLog: "api: canary failed, scaling back to 0\napi: scaling back to 0 failed too: denied\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			var log bytes.Buffer
			zeroed := false
			s := &service{
				name: "api", log: &log, zeroing: "scaling back to 0",
				deploy: func(context.Context, string, *int, bool) error { cancel(); return tt.deployErr },
				toZero: func(ctx context.Context, wait bool) error {
					zeroed = true
					if ctx.Err() != nil || wait {
						t.Errorf("toZero got an ended context (%v), or was told to wait (%v)", ctx.Err(), wait)
					}
					return tt.toErr
				},
			}
			if err := s.ship(ctx, "repo/api:v1", tt.canary, true); !errors.Is(err, tt.deployErr) {
				t.Errorf("err = %v, want %v", err, tt.deployErr)
			}
			if zeroed != tt.wantZeroed || log.String() != tt.wantLog {
				t.Errorf("zeroed = %v, log = %q", zeroed, log.String())
			}
		})
	}
}

// A canary whose az is stopped at the time limit, while Azure goes on with
// the update. The app still shows its old minimum of 0 then; once Azure is
// done it's 1, and has to go back to 0.
func TestCanaryDeployACATimesOut(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	minimum, busy := 0, 0
	c := &aca.Client{Log: &bytes.Buffer{}, Poll: time.Millisecond}
	c.Run = func(ctx context.Context, args ...string) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		state := "Succeeded"
		switch line := strings.Join(args, " "); {
		case strings.Contains(line, "update") && strings.Contains(line, "--image new"):
			busy = 2
			cancel()
			return nil, errors.New("stopped: the time ran out")
		case strings.Contains(line, "update") && strings.Contains(line, "--min-replicas 0"):
			minimum = 0
		}
		shown := minimum
		if busy > 0 {
			state = "InProgress"
			if busy--; busy == 0 {
				minimum = 1
			}
		}
		return json.Marshal(map[string]any{"name": "api", "properties": map[string]any{
			"provisioningState": state, "latestRevisionName": "api--r1",
			"template": map[string]any{"containers": []any{map[string]any{"name": "api", "image": "old"}},
				"scale": map[string]any{"minReplicas": shown}}}})
	}
	one := 1
	tf := targetFlags{group: "rg", ecs: ecs.Target{Service: "api"}}
	err := acaService(c, &tf).ship(ctx, "new", &one, true)
	if err == nil || !strings.Contains(err.Error(), "the time ran out") {
		t.Errorf("err = %v", err)
	}
	if minimum != 0 {
		t.Errorf("the pre-environment was left at a minimum of %d\n%s", minimum, c.Log)
	}
}
