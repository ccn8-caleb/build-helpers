package ecs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

const (
	tdV1 = "arn:aws:ecs:us-east-1:123456789012:task-definition/api:1"
	tdV2 = "arn:aws:ecs:us-east-1:123456789012:task-definition/api:2"
)

// fakeAWS answers aws CLI calls from a script. describe-services returns
// the next service state from states each time (repeating the last).
type fakeAWS struct {
	t        *testing.T
	states   []Service
	td       map[string]any
	calls    [][]string
	register map[string]any // the input register-task-definition received
	stopped  []StoppedTask
}

func (f *fakeAWS) run(_ context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	resp := func(v any) ([]byte, error) { return json.Marshal(v) }
	switch args[1] {
	case "describe-services":
		s := f.states[0]
		if len(f.states) > 1 {
			f.states = f.states[1:]
		}
		return resp(map[string]any{"services": []Service{s}})
	case "describe-task-definition":
		return resp(map[string]any{"taskDefinition": f.td, "tags": []any{map[string]any{"key": "team", "value": "web"}}})
	case "register-task-definition":
		file := strings.TrimPrefix(args[slicesIndex(args, "--cli-input-json")+1], "file://")
		data, err := os.ReadFile(file)
		if err != nil {
			f.t.Fatalf("register input: %v", err)
		}
		if err := json.Unmarshal(data, &f.register); err != nil {
			f.t.Fatal(err)
		}
		return resp(map[string]any{"taskDefinition": map[string]any{"taskDefinitionArn": tdV2}})
	case "update-service":
		return resp(map[string]any{})
	case "list-tasks":
		var arns []string
		for _, t := range f.stopped {
			arns = append(arns, t.Arn)
		}
		return resp(map[string]any{"taskArns": arns})
	case "describe-tasks":
		return resp(map[string]any{"tasks": f.stopped})
	}
	return nil, fmt.Errorf("unexpected call %v", args)
}

func slicesIndex(s []string, v string) int {
	for i, x := range s {
		if x == v {
			return i
		}
	}
	return -1
}

func (f *fakeAWS) client(log *bytes.Buffer) *Client {
	return &Client{Run: f.run, Region: "us-east-1", Log: log, Poll: time.Millisecond}
}

func (f *fakeAWS) called(sub string) []string {
	for _, c := range f.calls {
		if c[1] == sub {
			return c
		}
	}
	return nil
}

func taskDef() map[string]any {
	return map[string]any{
		"taskDefinitionArn": tdV1, "revision": 1, "status": "ACTIVE", "family": "api",
		"registeredAt": "2026-12-01T00:00:00Z", "compatibilities": []any{"FARGATE"},
		"requiresAttributes": []any{}, "cpu": "256", "memory": "512",
		"containerDefinitions": []any{
			map[string]any{"name": "api", "image": "repo/api:old", "essential": true},
			map[string]any{"name": "log-router", "image": "fluent-bit:2"},
		},
	}
}

func service(deps ...Deployment) Service {
	return Service{ServiceName: "api", Status: "ACTIVE", TaskDefinition: tdV1, DesiredCount: 2, Deployments: deps,
		Events: []Event{{ID: "e1", Message: "(service api) has reached a steady state."}}}
}

func TestDeployCompletes(t *testing.T) {
	f := &fakeAWS{t: t, td: taskDef(), states: []Service{
		service(Deployment{Status: "PRIMARY", TaskDefinition: tdV1, DesiredCount: 2, RunningCount: 2, RolloutState: "COMPLETED"}),
		withEvent(service(
			Deployment{Status: "PRIMARY", TaskDefinition: tdV2, DesiredCount: 2, RunningCount: 1, PendingCount: 1, RolloutState: "IN_PROGRESS"},
			Deployment{Status: "ACTIVE", TaskDefinition: tdV1, DesiredCount: 2, RunningCount: 2}), "e2", "(service api) has started 1 tasks"),
		service(Deployment{Status: "PRIMARY", TaskDefinition: tdV2, DesiredCount: 2, RunningCount: 2, RolloutState: "COMPLETED"}),
	}}
	var log bytes.Buffer
	res, err := f.client(&log).Deploy(context.Background(), "prod", "api", "", "repo/api:new", true)
	if err != nil {
		t.Fatalf("Deploy: %v\n%s", err, log.String())
	}
	if res.TaskDefinition != tdV2 || res.PreviousImage != "repo/api:old" {
		t.Errorf("result = %+v", res)
	}

	// The new revision: same task definition, new image, no read-only fields, tags kept.
	reg := f.register
	for _, k := range readOnlyFields {
		if _, ok := reg[k]; ok {
			t.Errorf("register input still has read-only %q", k)
		}
	}
	if reg["cpu"] != "256" || reg["family"] != "api" || reg["tags"] == nil {
		t.Errorf("register input lost fields: %v", reg)
	}
	defs := reg["containerDefinitions"].([]any)
	if img := defs[0].(map[string]any)["image"]; img != "repo/api:new" {
		t.Errorf("api image = %v", img)
	}
	if img := defs[1].(map[string]any)["image"]; img != "fluent-bit:2" {
		t.Errorf("sidecar image changed to %v", img)
	}

	if up := strings.Join(f.called("update-service"), " "); !strings.Contains(up, "--task-definition "+tdV2+" --force-new-deployment") {
		t.Errorf("update-service = %s", up)
	}
	if !strings.Contains(strings.Join(f.called("describe-services"), " "), "--region us-east-1") {
		t.Error("--region not passed")
	}
	out := log.String()
	if !strings.Contains(out, "event: (service api) has started 1 tasks") || strings.Contains(out, "reached a steady state") {
		t.Errorf("only new events should be logged:\n%s", out)
	}
	if !strings.Contains(out, "api: 2/2 running, 0 pending") {
		t.Errorf("progress not logged:\n%s", out)
	}
}

func withEvent(s Service, id, msg string) Service {
	s.Events = append([]Event{{ID: id, Message: msg}}, s.Events...)
	return s
}

func TestDeployFailureShowsStoppedTasks(t *testing.T) {
	exit1 := 1
	f := &fakeAWS{t: t, td: taskDef(), states: []Service{
		service(Deployment{Status: "PRIMARY", TaskDefinition: tdV1, DesiredCount: 2, RunningCount: 2, RolloutState: "COMPLETED"}),
		service(Deployment{Status: "PRIMARY", TaskDefinition: tdV2, DesiredCount: 2, FailedTasks: 3, RolloutState: "FAILED",
			RolloutStateReason: "ECS deployment circuit breaker: tasks failed to start."}),
	}}
	task := StoppedTask{Arn: "arn:aws:ecs:us-east-1:1:task/prod/abc123", TaskDefinition: tdV2, StoppedReason: "Essential container in task exited"}
	task.Containers = append(task.Containers, struct {
		Name     string `json:"name"`
		ExitCode *int   `json:"exitCode"`
		Reason   string `json:"reason"`
	}{Name: "api", ExitCode: &exit1})
	f.stopped = []StoppedTask{task, {Arn: "arn:old", TaskDefinition: tdV1, StoppedReason: "Scaling activity"}}

	var log bytes.Buffer
	_, err := f.client(&log).Deploy(context.Background(), "prod", "api", "api", "repo/api:bad", true)
	if err == nil || !strings.Contains(err.Error(), "circuit breaker") {
		t.Fatalf("err = %v", err)
	}
	out := log.String()
	if !strings.Contains(out, "abc123: Essential container in task exited") || !strings.Contains(out, "container api: exit code 1") {
		t.Errorf("stopped task reasons missing:\n%s", out)
	}
	if strings.Contains(out, "Scaling activity") {
		t.Errorf("tasks of other revisions should be left out:\n%s", out)
	}
}

func TestDeployTimeout(t *testing.T) {
	f := &fakeAWS{t: t, td: taskDef(), states: []Service{
		service(Deployment{Status: "PRIMARY", TaskDefinition: tdV1, RolloutState: "COMPLETED"}),
		service(Deployment{Status: "PRIMARY", TaskDefinition: tdV2, DesiredCount: 2, PendingCount: 2, RolloutState: "IN_PROGRESS"}),
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	var log bytes.Buffer
	_, err := f.client(&log).Deploy(ctx, "prod", "api", "api", "repo/api:slow", true)
	if err == nil || !strings.Contains(err.Error(), "gave up waiting") {
		t.Fatalf("err = %v", err)
	}
}

func TestSetImage(t *testing.T) {
	td := taskDef()
	if _, err := SetImage(td, "", "worker", "x"); err == nil || !strings.Contains(err.Error(), "api, log-router") {
		t.Errorf("ambiguous container: err = %v", err)
	}
	if prev, err := SetImage(td, "", "api", "x"); err != nil || prev != "repo/api:old" {
		t.Errorf("container named like the service: %q, %v", prev, err)
	}
	if _, err := SetImage(td, "nope", "api", "x"); err == nil {
		t.Error("unknown container accepted")
	}
	single := map[string]any{"containerDefinitions": []any{map[string]any{"name": "web", "image": "a"}}}
	if prev, err := SetImage(single, "", "api", "b"); err != nil || prev != "a" {
		t.Errorf("single container: %q, %v", prev, err)
	}
	if _, err := SetImage(map[string]any{}, "", "api", "b"); err == nil {
		t.Error("no containers accepted")
	}
}

func TestProgress(t *testing.T) {
	tests := []struct {
		name string
		svc  Service
		want State
	}{
		{"rolling out", service(
			Deployment{Status: "PRIMARY", TaskDefinition: tdV2, RolloutState: "IN_PROGRESS"},
			Deployment{Status: "ACTIVE", TaskDefinition: tdV1}), InProgress},
		{"completed", service(Deployment{Status: "PRIMARY", TaskDefinition: tdV2, RolloutState: "COMPLETED"}), Completed},
		{"circuit breaker", service(Deployment{Status: "PRIMARY", TaskDefinition: tdV2, RolloutState: "FAILED"}), Failed},
		{"rolled back", service(
			Deployment{Status: "PRIMARY", TaskDefinition: tdV1, RolloutState: "IN_PROGRESS"},
			Deployment{Status: "ACTIVE", TaskDefinition: tdV2, RolloutState: "FAILED"}), Failed},
		{"replaced", service(
			Deployment{Status: "PRIMARY", TaskDefinition: tdV1},
			Deployment{Status: "ACTIVE", TaskDefinition: tdV2}), Failed},
		{"not there", service(Deployment{Status: "PRIMARY", TaskDefinition: tdV1}), Missing},
		{"no rollout state, settled", service(Deployment{Status: "PRIMARY", TaskDefinition: tdV2, DesiredCount: 2, RunningCount: 2}), Completed},
		{"no rollout state, old tasks remain", service(
			Deployment{Status: "PRIMARY", TaskDefinition: tdV2, DesiredCount: 2, RunningCount: 2},
			Deployment{Status: "ACTIVE", TaskDefinition: tdV1, RunningCount: 1}), InProgress},
		{"draining service", Service{Status: "DRAINING"}, Failed},
	}
	for _, tt := range tests {
		if got, msg := Progress(tt.svc, tdV2); got != tt.want {
			t.Errorf("%s: Progress = %v (%s), want %v", tt.name, got, msg, tt.want)
		}
	}
}

func TestScale(t *testing.T) {
	f := &fakeAWS{t: t, states: []Service{
		{Status: "ACTIVE", DesiredCount: 2, RunningCount: 2},
		{Status: "ACTIVE", DesiredCount: 0, RunningCount: 1},
		{Status: "ACTIVE", DesiredCount: 0, RunningCount: 0},
	}}
	var log bytes.Buffer
	if err := f.client(&log).Scale(context.Background(), "staging", "api", 0, true); err != nil {
		t.Fatalf("Scale: %v\n%s", err, log.String())
	}
	if up := strings.Join(f.called("update-service"), " "); !strings.Contains(up, "--desired-count 0") || strings.Contains(up, "--task-definition") {
		t.Errorf("update-service = %s", up)
	}
	if s, _ := ScaleProgress(Service{Status: "ACTIVE", DesiredCount: 3}, 1); s != Failed {
		t.Error("a desired count changed by someone else should fail the wait")
	}
}

func TestDescribeServiceFailure(t *testing.T) {
	c := &Client{Run: func(context.Context, ...string) ([]byte, error) {
		return []byte(`{"services":[],"failures":[{"arn":"x","reason":"MISSING"}]}`), nil
	}, Log: &bytes.Buffer{}}
	if _, err := c.DescribeService(context.Background(), "prod", "nope"); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Errorf("err = %v", err)
	}
}

func TestDeployCheckMissing(t *testing.T) {
	old := service(Deployment{Status: "PRIMARY", TaskDefinition: tdV1, RolloutState: "COMPLETED"})
	ours := service(Deployment{Status: "PRIMARY", TaskDefinition: tdV2, RolloutState: "IN_PROGRESS"},
		Deployment{Status: "ACTIVE", TaskDefinition: tdV1})

	// Not shown yet: still starting.
	check := deployCheck(tdV2, time.Now())
	if s, msg := check(old); s != InProgress {
		t.Errorf("before it appears: %v %s", s, msg)
	}
	// Shown, then gone: rolled back.
	check(ours)
	if s, msg := check(old); s != Failed || !strings.Contains(msg, "rolled back") {
		t.Errorf("after it disappears: %v %s", s, msg)
	}
	// Never shown within AppearTimeout: give up.
	check = deployCheck(tdV2, time.Now().Add(-AppearTimeout-time.Second))
	if s, msg := check(old); s != Failed || !strings.Contains(msg, "didn't start") {
		t.Errorf("never appeared: %v %s", s, msg)
	}
}
