package aca

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
)

// These tests run the bh aca commands end to end against a fake az.

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// rolled is the app after an update that created rev2, ready.
func rolled(a App) App {
	a.Properties.LatestRevisionName = "myapp-api--rev2"
	a.Properties.LatestReadyRevisionName = "myapp-api--rev2"
	return a
}

// fakeDeploy answers a deploy that creates rev2: show returns the app as
// it was once, then as it is after the update.
func fakeDeploy(t *testing.T, env *clitest.Env, revision Revision) {
	before := app(Container{"myapp-api", "reg/api:old"})
	env.On("az", clitest.Reply{Stdout: jsonOf(t, before), Once: true}, "containerapp show")
	env.On("az", clitest.Reply{Stdout: jsonOf(t, rolled(before))}, "containerapp show")
	env.On("az", clitest.Reply{Stdout: jsonOf(t, rolled(before))}, "containerapp update")
	env.On("az", clitest.Reply{Stdout: jsonOf(t, revision)}, "containerapp revision show")
}

func TestDeployCommand(t *testing.T) {
	env := clitest.New(t)
	env.Set("CONTAINER_GROUP", "rg")
	env.Set("CONTAINER_SERVICE", "myapp-api")
	fakeDeploy(t, env, rev("myapp-api--rev2", "Provisioned", "Running", "Healthy", 1))

	r := env.Run(Command(), "aca", "deploy", "-i", "reg/api:new")
	env.Expect(r, 0)
	if r.Stdout != "myapp-api--rev2\n" {
		t.Errorf("stdout = %q, want the revision", r.Stdout)
	}
	env.MustCall("az", "containerapp update", "--name myapp-api", "--resource-group rg",
		"--container-name myapp-api", "--image reg/api:new", "--output json")
	env.MustCall("az", "revision show", "--revision myapp-api--rev2")
	env.MustNotCall("az", "--min-replicas")
	if !strings.Contains(r.Stderr, "myapp-api: reg/api:old -> reg/api:new") {
		t.Errorf("progress not logged:\n%s", r.Stderr)
	}
}

func TestDeployCommandNoWait(t *testing.T) {
	env := clitest.New(t)
	fakeDeploy(t, env, Revision{})
	r := env.Run(Command(), "aca", "deploy", "-g", "rg", "-a", "myapp-api", "-i", "reg/api:new", "--wait=false")
	env.Expect(r, 0)
	env.MustNotCall("az", "revision show")
}

func TestDeployCommandFails(t *testing.T) {
	env := clitest.New(t)
	fakeDeploy(t, env, rev("myapp-api--rev2", "Provisioned", "ActivationFailed", "None", 0))
	env.On("az", clitest.Reply{Stdout: `{"TimeStamp":"2026-12-03T05:20:01Z","Type":"Warning","RevisionName":"myapp-api--rev2","ReplicaName":"","Msg":"Failed to pull image","Reason":"ImagePullFail"}`},
		"logs show", "--type system")

	r := env.Run(Command(), "aca", "deploy", "-g", "rg", "-a", "myapp-api", "-i", "reg/api:missing")
	env.Expect(r, 1)
	if r.Stdout != "myapp-api--rev2\n" {
		t.Errorf("stdout = %q: a failed deploy still names its revision", r.Stdout)
	}
	for _, want := range []string{"Container Apps gave up starting the revision", "Recent system logs for myapp-api--rev2", "ImagePullFail"} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
}

func TestDeployCommandAzFails(t *testing.T) {
	env := clitest.New(t)
	env.On("az", clitest.Reply{Stderr: "ERROR: (ResourceNotFound)\n", Exit: 3}, "containerapp show")
	r := env.Run(Command(), "aca", "deploy", "-g", "rg", "-a", "nope", "-i", "reg/api:new")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "bh aca deploy: az containerapp show: exit status 3") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

func TestDeployCommandPinnedTraffic(t *testing.T) {
	env := clitest.New(t)
	pinned := withTraffic(t, app(Container{"myapp-api", "reg/api:old"}), "Multiple", pinnedTraffic)
	env.On("az", clitest.Reply{Stdout: jsonOf(t, pinned)}, "containerapp show")
	r := env.Run(Command(), "aca", "deploy", "-g", "rg", "-a", "myapp-api", "-i", "reg/api:new")
	env.Expect(r, 1)
	env.MustNotCall("az", "containerapp update")
	if strings.Contains(r.Stderr, "Warning:") || !strings.Contains(r.Stderr, "--allow-no-traffic") {
		t.Errorf("want the flag named, and no warning about it:\n%s", r.Stderr)
	}
	if r.Stdout != "" || !strings.Contains(r.Stderr, "myapp-api: not deployed: the app's traffic is pinned to myapp-api--rev1 (100%)") {
		t.Errorf("stdout %q, stderr:\n%s", r.Stdout, r.Stderr)
	}
}

// With --allow-no-traffic the pinned app gets its revision, and a warning
// that a flag hides once and a variable for good.
func TestDeployCommandAllowNoTraffic(t *testing.T) {
	const hide = "BH_HIDE_NO_TRAFFIC_WARNING"
	for _, tt := range []struct {
		name, env string
		args      []string
		warns     bool
	}{
		{"warns", "", nil, true},
		{"variable", "true", nil, false},
		{"variable set to false", "false", nil, true},
		{"flag", "", []string{"--hide-no-traffic-warning"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := clitest.New(t)
			env.Set(hide, tt.env)
			before := withTraffic(t, app(Container{"myapp-api", "reg/api:old"}), "Multiple", pinnedTraffic)
			env.On("az", clitest.Reply{Stdout: jsonOf(t, before), Once: true}, "containerapp show")
			env.On("az", clitest.Reply{Stdout: jsonOf(t, rolled(before))}, "containerapp show")
			env.On("az", clitest.Reply{Stdout: jsonOf(t, rolled(before))}, "containerapp update")
			env.On("az", clitest.Reply{Stdout: jsonOf(t, rev("myapp-api--rev2", "Provisioned", "Running", "Healthy", 1))}, "revision show")

			r := env.Run(Command(), append([]string{"aca", "deploy", "-g", "rg", "-a", "myapp-api", "-i", "reg/api:new", "--allow-no-traffic"}, tt.args...)...)
			env.Expect(r, 0)
			if r.Stdout != "myapp-api--rev2\n" {
				t.Errorf("stdout = %q, want only the revision", r.Stdout)
			}
			if got := strings.Contains(r.Stderr, "Warning: with --allow-no-traffic"); got != tt.warns {
				t.Errorf("warned: %v, want %v:\n%s", got, tt.warns, r.Stderr)
			}
			if tt.warns && !strings.Contains(r.Stderr, hide+"=true") {
				t.Errorf("the warning doesn't say how to hide it:\n%s", r.Stderr)
			}
			// The fact itself is always logged.
			if want := "will get 0% of the traffic; the rest stays on myapp-api--rev1 (100%)"; !strings.Contains(r.Stderr, want) {
				t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
			}
		})
	}
}

func TestCommandUsage(t *testing.T) {
	for _, args := range [][]string{
		{"aca", "deploy", "-g", "rg", "-a", "myapp-api"}, // no --image
		{"aca", "deploy", "-a", "myapp-api", "-i", "x"},  // no --group
		{"aca", "deploy", "-g", "rg", "-a", "a", "-i", "x", "extra"},
		{"aca", "scale", "-g", "rg", "-a", "myapp-api"}, // no --min-replicas
		{"aca", "scale", "-g", "rg", "-a", "myapp-api", "--min-replicas", "-1"},
		{"aca", "wait", "-g", "rg"},
		{"aca", "wait", "-g", "rg", "-a", "a", "--timeout", "soon"},
	} {
		env := clitest.New(t)
		if r := env.Run(Command(), args...); r.Code != 2 {
			t.Errorf("%q: exit %d, want 2\n%s", args, r.Code, r.Stderr)
		}
		if n := len(env.Calls()); n != 0 {
			t.Errorf("%q: az was called on bad usage", args)
		}
	}
}

func TestScaleCommand(t *testing.T) {
	env := clitest.New(t)
	before := app(Container{"myapp-api", "reg/api:old"})
	env.On("az", clitest.Reply{Stdout: jsonOf(t, before), Once: true}, "containerapp show")
	env.On("az", clitest.Reply{Stdout: jsonOf(t, rolled(before))}, "containerapp show")
	env.On("az", clitest.Reply{Stdout: jsonOf(t, rolled(before))}, "containerapp update")
	env.On("az", clitest.Reply{Stdout: jsonOf(t, rev("myapp-api--rev2", "Provisioned", "Running", "Healthy", 1))}, "revision show")

	r := env.Run(Command(), "aca", "scale", "-g", "rg", "-a", "myapp-api", "--min-replicas", "1")
	env.Expect(r, 0)
	env.MustCall("az", "containerapp update", "--min-replicas 1")
	env.MustNotCall("az", "--image")
	if !strings.Contains(r.Stderr, "min replicas unset -> 1") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

func TestScaleCommandAlreadySet(t *testing.T) {
	env := clitest.New(t)
	a := app(Container{"myapp-api", "reg/api:old"})
	zero := 0
	a.Properties.Template.Scale.MinReplicas = &zero
	env.On("az", clitest.Reply{Stdout: jsonOf(t, a)}, "containerapp show")
	env.On("az", clitest.Reply{Stdout: jsonOf(t, rev("myapp-api--rev1", "Provisioned", "ActivationFailed", "None", 0))}, "revision show")

	r := env.Run(Command(), "aca", "scale", "-g", "rg", "-a", "myapp-api", "--min-replicas", "0")
	env.Expect(r, 0) // at 0, a revision that never started is fine
	env.MustNotCall("az", "containerapp update")
}

func TestWaitCommand(t *testing.T) {
	env := clitest.New(t)
	a := app(Container{"myapp-api", "reg/api:old"})
	env.On("az", clitest.Reply{Stdout: jsonOf(t, a)}, "containerapp show")
	env.On("az", clitest.Reply{Stdout: jsonOf(t, rev("myapp-api--rev1", "Provisioned", "Running", "Healthy", 2))}, "revision show")

	r := env.Run(Command(), "aca", "wait", "-g", "rg", "-a", "myapp-api")
	env.Expect(r, 0)
	env.MustCall("az", "revision show", "--revision myapp-api--rev1")
}

func TestWaitCommandFails(t *testing.T) {
	env := clitest.New(t)
	env.On("az", clitest.Reply{Exit: 1, Stderr: "ERROR: not logged in\n"})
	r := env.Run(Command(), "aca", "wait", "-g", "rg", "-a", "myapp-api")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "not logged in") {
		t.Errorf("az's error not shown:\n%s", r.Stderr)
	}
}

// fakeCrashLoop answers a wait on a revision that stays Activating while
// its replica is in CrashLoopBackOff (the captured real response).
func fakeCrashLoop(t *testing.T, env *clitest.Env) {
	a := app(Container{"myapp-api", "reg/api:old"})
	a.Properties.LatestReadyRevisionName = "myapp-api--rev0" // rev1 isn't ready
	env.On("az", clitest.Reply{Stdout: jsonOf(t, a)}, "containerapp show")
	env.On("az", clitest.Reply{Stdout: jsonOf(t, rev("myapp-api--rev1", "Provisioned", "Activating", "None", 1))}, "revision show")
	env.On("az", clitest.Reply{Stdout: fixture(t, "replicas-crash.json")}, "replica list", "--revision myapp-api--rev1")
	env.On("az", clitest.Reply{Stdout: `{"Type":"Warning","RevisionName":"myapp-api--rev1","Msg":"Container 'myapp-api' was terminated with exit code '3' and reason 'ProcessExited'","Reason":"ContainerTerminated"}`},
		"logs show", "--type system")
}

func TestWaitCommandFailsFast(t *testing.T) {
	env := clitest.New(t)
	fakeCrashLoop(t, env)
	r := env.Run(Command(), "aca", "wait", "-g", "rg", "-a", "myapp-api")
	env.Expect(r, 1)
	for _, want := range []string{"container bh-e2e-app: CrashLoopBackOff (5 restarts)", "a replica is in CrashLoopBackOff", "exit code '3'"} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
}

func TestWaitCommandNoFailFast(t *testing.T) {
	env := clitest.New(t)
	fakeCrashLoop(t, env)
	r := env.Run(Command(), "aca", "wait", "-g", "rg", "-a", "myapp-api", "--fail-fast=false", "--timeout", "2s") // one poll, then the 10s interval outlasts it
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "CrashLoopBackOff (5 restarts)") || !strings.Contains(r.Stderr, "gave up waiting") {
		t.Errorf("want the problem reported and the wait carried on to --timeout:\n%s", r.Stderr)
	}
}
