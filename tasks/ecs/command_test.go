package ecs

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
)

// These tests run the bh ecs commands end to end against a fake aws.

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func services(t *testing.T, s Service) string {
	return jsonOf(t, map[string]any{"services": []Service{s}})
}

// fakeRollout answers a deploy of api from tdV1 to tdV2, which ends as
// final.
func fakeRollout(t *testing.T, env *clitest.Env, final Service) {
	env.On("aws", clitest.Reply{Once: true, Stdout: services(t, service(
		Deployment{Status: "PRIMARY", TaskDefinition: tdV1, DesiredCount: 2, RunningCount: 2, RolloutState: "COMPLETED"}))},
		"ecs describe-services")
	env.On("aws", clitest.Reply{Stdout: services(t, final)}, "ecs describe-services")
	env.On("aws", clitest.Reply{Stdout: jsonOf(t, map[string]any{"taskDefinition": taskDef()})}, "ecs describe-task-definition")
	env.On("aws", clitest.Reply{Stdout: jsonOf(t, map[string]any{"taskDefinition": map[string]any{"taskDefinitionArn": tdV2}})},
		"ecs register-task-definition", "--cli-input-json file://")
	env.On("aws", clitest.Reply{Stdout: "{}"}, "ecs update-service")
	env.On("aws", clitest.Reply{Stdout: `{"taskArns":[]}`}, "ecs list-tasks")
}

func TestDeployCommand(t *testing.T) {
	env := clitest.New(t)
	env.Set("CONTAINER_CLUSTER", "prod")
	env.Set("CONTAINER_SERVICE", "api")
	fakeRollout(t, env, service(Deployment{Status: "PRIMARY", TaskDefinition: tdV2, DesiredCount: 2, RunningCount: 2, RolloutState: "COMPLETED"}))

	r := env.Run(Command(), "ecs", "deploy", "-i", "repo/api:new", "--region", "eu-west-1")
	env.Expect(r, 0)
	if r.Stdout != tdV2+"\n" {
		t.Errorf("stdout = %q, want the new task definition", r.Stdout)
	}
	env.MustCall("aws", "ecs update-service", "--cluster prod", "--service api",
		"--task-definition "+tdV2, "--force-new-deployment", "--region eu-west-1", "--output json")
	if !strings.Contains(r.Stderr, "api: repo/api:old -> repo/api:new") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

func TestDeployCommandFails(t *testing.T) {
	env := clitest.New(t)
	fakeRollout(t, env, service(Deployment{Status: "PRIMARY", TaskDefinition: tdV2, DesiredCount: 2, FailedTasks: 2,
		RolloutState: "FAILED", RolloutStateReason: "ECS deployment circuit breaker: tasks failed to start."}))

	r := env.Run(Command(), "ecs", "deploy", "-c", "prod", "-s", "api", "-i", "repo/api:bad")
	env.Expect(r, 1)
	if r.Stdout != tdV2+"\n" {
		t.Errorf("stdout = %q: a failed deploy still names its task definition", r.Stdout)
	}
	if !strings.Contains(r.Stderr, "circuit breaker") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	env.MustCall("aws", "ecs list-tasks", "--desired-status STOPPED")
}

func TestDeployCommandNoWait(t *testing.T) {
	env := clitest.New(t)
	fakeRollout(t, env, Service{})
	r := env.Run(Command(), "ecs", "deploy", "-c", "prod", "-s", "api", "-i", "repo/api:new", "--wait=false")
	env.Expect(r, 0)
	if n := strings.Count(fmtCalls(env), "describe-services"); n != 1 {
		t.Errorf("describe-services called %d times, want 1 (no wait)", n)
	}
}

func fmtCalls(env *clitest.Env) string {
	var b strings.Builder
	for _, c := range env.Calls() {
		b.WriteString(c.String() + "\n")
	}
	return b.String()
}

func TestScaleCommand(t *testing.T) {
	env := clitest.New(t)
	env.On("aws", clitest.Reply{Once: true, Stdout: services(t, service(
		Deployment{Status: "PRIMARY", TaskDefinition: tdV1, DesiredCount: 2, RunningCount: 2, RolloutState: "COMPLETED"}))},
		"ecs describe-services")
	stopped := service(Deployment{Status: "PRIMARY", TaskDefinition: tdV1, RolloutState: "COMPLETED"})
	stopped.DesiredCount = 0
	env.On("aws", clitest.Reply{Stdout: services(t, stopped)}, "ecs describe-services")
	env.On("aws", clitest.Reply{Stdout: "{}"}, "ecs update-service")

	r := env.Run(Command(), "ecs", "scale", "-c", "staging", "-s", "api", "--count", "0")
	env.Expect(r, 0)
	env.MustCall("aws", "ecs update-service", "--desired-count 0")
	env.MustNotCall("aws", "--task-definition")
	if !strings.Contains(r.Stderr, "api: desired count 2 -> 0") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

func TestWaitCommand(t *testing.T) {
	env := clitest.New(t)
	env.On("aws", clitest.Reply{Stdout: services(t, service(
		Deployment{Status: "PRIMARY", TaskDefinition: tdV2, DesiredCount: 2, RunningCount: 2, RolloutState: "COMPLETED"}))},
		"ecs describe-services")
	r := env.Run(Command(), "ecs", "wait", "-c", "prod", "-s", "api")
	env.Expect(r, 0)

	env = clitest.New(t)
	env.On("aws", clitest.Reply{Exit: 255, Stderr: "Unable to locate credentials\n"})
	r = env.Run(Command(), "ecs", "wait", "-c", "prod", "-s", "api")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "Unable to locate credentials") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

func TestCommandUsage(t *testing.T) {
	for _, args := range [][]string{
		{"ecs", "deploy", "-c", "prod", "-s", "api"}, // no --image
		{"ecs", "deploy", "-s", "api", "-i", "x"},    // no --cluster
		{"ecs", "scale", "-c", "prod", "-s", "api"},  // no --count
		{"ecs", "scale", "-c", "prod", "-s", "api", "--count", "-1"},
		{"ecs", "wait", "-c", "prod"},
	} {
		env := clitest.New(t)
		if r := env.Run(Command(), args...); r.Code != 2 {
			t.Errorf("%q: exit %d, want 2\n%s", args, r.Code, r.Stderr)
		}
		if len(env.Calls()) != 0 {
			t.Errorf("%q: aws was called on bad usage", args)
		}
	}
}

func TestCompletion(t *testing.T) {
	env := clitest.New(t)
	env.On("aws", clitest.Reply{Stdout: `{"clusterArns":["arn:aws:ecs:us-east-1:1:cluster/prod","arn:aws:ecs:us-east-1:1:cluster/staging"]}`}, "ecs list-clusters")
	env.On("aws", clitest.Reply{Stdout: `{"serviceArns":["arn:aws:ecs:us-east-1:1:service/prod/api"]}`}, "ecs list-services", "--cluster prod")

	r := env.Run(Command(), "__complete", "ecs", "deploy", "--cluster", "")
	if !strings.Contains(r.Stdout, "prod\nstaging\n") {
		t.Errorf("cluster completion:\n%s", r.Stdout)
	}
	r = env.Run(Command(), "__complete", "ecs", "deploy", "--cluster", "prod", "--service", "")
	if !strings.Contains(r.Stdout, "api\n") {
		t.Errorf("service completion:\n%s", r.Stdout)
	}
	r = env.Run(Command(), "__complete", "ecs", "deploy", "--service", "")
	if strings.Contains(r.Stdout, "api") {
		t.Errorf("services completed without a cluster:\n%s", r.Stdout)
	}

	env = clitest.New(t) // no aws: completion stays quiet
	r = env.Run(Command(), "__complete", "ecs", "deploy", "--cluster", "")
	if r.Code != 0 || strings.TrimSpace(r.Stdout) != ":4" {
		t.Errorf("completion without aws: exit %d, %q", r.Code, r.Stdout)
	}
}
