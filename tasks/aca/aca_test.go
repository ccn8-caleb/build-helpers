package aca

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// fakeAZ answers az CLI calls. Each `revision show` returns the next
// revision state (repeating the last); `show` returns the app, whose
// latest ready revision follows the revision once it's Provisioned.
type fakeAZ struct {
	app       App
	revisions []Revision
	calls     [][]string
	newRev    string // latestRevisionName after an update
	logs      string
}

func (f *fakeAZ) run(_ context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	switch {
	case args[1] == "show":
		return json.Marshal(f.app)
	case args[1] == "update":
		if f.newRev != "" {
			f.app.Properties.LatestRevisionName = f.newRev
		}
		f.app.Properties.ProvisioningState = "Succeeded"
		return json.Marshal(f.app)
	case args[1] == "revision" && args[2] == "show":
		r := f.revisions[0]
		if len(f.revisions) > 1 {
			f.revisions = f.revisions[1:]
		}
		if r.Properties.ProvisioningState == "Provisioned" && !strings.HasSuffix(r.Properties.RunningState, "Failed") {
			f.app.Properties.LatestReadyRevisionName = r.Name
		}
		return json.Marshal(r)
	case args[1] == "logs":
		return []byte(f.logs), nil
	}
	return nil, fmt.Errorf("unexpected call %v", args)
}

func (f *fakeAZ) client(log *bytes.Buffer) *Client {
	return &Client{Run: f.run, Log: log, Poll: time.Millisecond}
}

func (f *fakeAZ) called(sub string) string {
	for _, c := range f.calls {
		if c[1] == sub {
			return strings.Join(c, " ")
		}
	}
	return ""
}

func app(containers ...Container) App {
	var a App
	a.Name = "myapp-api"
	a.Properties.ProvisioningState = "Succeeded"
	a.Properties.LatestRevisionName = "myapp-api--rev1"
	a.Properties.LatestReadyRevisionName = "myapp-api--rev1"
	a.Properties.Template.Containers = containers
	return a
}

func rev(name, prov, running, health string, replicas int) Revision {
	var r Revision
	r.Name = name
	r.Properties.ProvisioningState, r.Properties.RunningState, r.Properties.HealthState = prov, running, health
	r.Properties.Replicas = replicas
	return r
}

func TestDeployCompletes(t *testing.T) {
	f := &fakeAZ{
		app:    app(Container{"myapp-api", "reg/api:old"}, Container{"sidecar", "envoy:1"}),
		newRev: "myapp-api--rev2",
		revisions: []Revision{
			rev("myapp-api--rev2", "Provisioning", "Processing", "None", 0),
			rev("myapp-api--rev2", "Provisioned", "Running", "Unhealthy", 1),
			rev("myapp-api--rev2", "Provisioned", "Running", "Healthy", 1),
		},
	}
	var log bytes.Buffer
	one := 1
	res, err := f.client(&log).Deploy(context.Background(), "rg", "myapp-api", "", "reg/api:new", &one, true)
	if err != nil {
		t.Fatalf("Deploy: %v\n%s", err, log.String())
	}
	if res.Revision != "myapp-api--rev2" || res.PreviousImage != "reg/api:old" {
		t.Errorf("result = %+v", res)
	}
	up := f.called("update")
	for _, want := range []string{"--container-name myapp-api", "--image reg/api:new", "--min-replicas 1", "--resource-group rg", "--output json"} {
		if !strings.Contains(up, want) {
			t.Errorf("update call %q lacks %q", up, want)
		}
	}
	if !strings.Contains(log.String(), "health Healthy, 1 replicas") {
		t.Errorf("progress not logged:\n%s", log.String())
	}
}

func TestDeployFailureShowsSystemLogs(t *testing.T) {
	failed := rev("myapp-api--rev2", "Failed", "Failed", "Unhealthy", 0)
	failed.Properties.ProvisioningError = "Failed to pull image reg/api:bad"
	f := &fakeAZ{
		app:       app(Container{"web", "reg/api:old"}),
		newRev:    "myapp-api--rev2",
		revisions: []Revision{failed},
		logs: `{"TimeStamp":"2026-12-03T04:42:10Z","Type":"Warning","RevisionName":"myapp-api--rev2","ReplicaName":"myapp-api--rev2-abc","Msg":"manifest unknown","Reason":"ImagePullBackOff"}` + "\n" +
			`{"TimeStamp":"2026-12-03T04:40:00Z","Type":"Normal","RevisionName":"myapp-api--rev1","Msg":"old revision noise","Reason":"Started"}` + "\n",
	}
	var log bytes.Buffer
	_, err := f.client(&log).Deploy(context.Background(), "rg", "myapp-api", "", "reg/api:bad", nil, true)
	if err == nil || !strings.Contains(err.Error(), "Failed to pull image") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(log.String(), "Warning  ImagePullBackOff  myapp-api--rev2-abc  manifest unknown") {
		t.Errorf("system logs missing:\n%s", log.String())
	}
	if strings.Contains(log.String(), "old revision noise") {
		t.Errorf("another revision's entries shown:\n%s", log.String())
	}
	// az 2.94 rejects --revision and --format text with --type system.
	if l := f.called("logs"); strings.Contains(l, "--revision") || !strings.Contains(l, "--type system") || !strings.Contains(l, "--format json") {
		t.Errorf("logs call = %q", l)
	}
	if strings.Contains(f.called("update"), "--min-replicas") {
		t.Error("min replicas set without being asked")
	}
}

// A canary whose image can't be pulled, as seen on real Container Apps:
// Activating for about 10 minutes, then ActivationFailed for good. That's
// a failure, not something to wait out until --timeout.
func TestDeployActivationFailed(t *testing.T) {
	f := &fakeAZ{
		app:    app(Container{"web", "reg/api:old"}),
		newRev: "myapp-api--rev2",
		revisions: []Revision{
			rev("myapp-api--rev2", "Provisioned", "Activating", "None", 1),
			rev("myapp-api--rev2", "Provisioned", "ActivationFailed", "Unhealthy", 1),
		},
		logs: "not json: ImagePullFailure: manifest unknown\n",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var log bytes.Buffer
	_, err := f.client(&log).Deploy(ctx, "rg", "myapp-api", "", "reg/api:missing", nil, true)
	if err == nil || !strings.Contains(err.Error(), "gave up starting the revision") || strings.Contains(err.Error(), "gave up waiting") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(log.String(), "not json: ImagePullFailure: manifest unknown") {
		t.Errorf("system logs missing:\n%s", log.String())
	}
}

func TestDeployTimeout(t *testing.T) {
	f := &fakeAZ{
		app:       app(Container{"web", "reg/api:old"}),
		newRev:    "myapp-api--rev2",
		revisions: []Revision{rev("myapp-api--rev2", "Provisioned", "Degraded", "Unhealthy", 1)},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	var log bytes.Buffer
	_, err := f.client(&log).Deploy(ctx, "rg", "myapp-api", "", "reg/api:crashloop", nil, true)
	if err == nil || !strings.Contains(err.Error(), "gave up waiting") {
		t.Fatalf("err = %v", err)
	}
}

func TestProgress(t *testing.T) {
	ready := app()
	ready.Properties.LatestReadyRevisionName = "r2"
	notReady := app()
	failedApp := app()
	failedApp.Properties.ProvisioningState = "Failed"
	tests := []struct {
		name string
		app  App
		rev  Revision
		goal Goal
		want State
	}{
		{"provisioning", notReady, rev("r2", "Provisioning", "Processing", "None", 0), Healthy, InProgress},
		{"provisioned, not ready yet", notReady, rev("r2", "Provisioned", "Running", "Healthy", 1), Healthy, InProgress},
		{"ready and healthy", ready, rev("r2", "Provisioned", "Running", "Healthy", 1), Healthy, Completed},
		{"ready, health not reported", ready, rev("r2", "Provisioned", "Running", "None", 1), Healthy, Completed},
		{"ready but degraded", ready, rev("r2", "Provisioned", "Degraded", "Healthy", 1), Healthy, InProgress},
		{"ready but unhealthy", ready, rev("r2", "Provisioned", "Running", "Unhealthy", 1), Healthy, InProgress},
		{"ready but unhealthy, health not needed", ready, rev("r2", "Provisioned", "Running", "Unhealthy", 1), Ready, Completed},
		{"scaled to zero, health not needed", ready, rev("r2", "Provisioned", "Stopped", "None", 0), Ready, Completed},
		{"provisioning failed", notReady, rev("r2", "Failed", "", "", 0), Healthy, Failed},
		{"running failed", ready, rev("r2", "Provisioned", "Failed", "Unhealthy", 0), Healthy, Failed},
		{"app failed", failedApp, rev("r2", "Provisioning", "", "", 0), Healthy, Failed},
		{"activating", notReady, rev("r2", "Provisioned", "Activating", "None", 1), Healthy, InProgress},
		{"activation failed", notReady, rev("r2", "Provisioned", "ActivationFailed", "Unhealthy", 1), Healthy, Failed},
		{"activation failed, scaling up", notReady, rev("r2", "Provisioned", "ActivationFailed", "None", 0), Ready, Failed},
		{"undocumented state", notReady, rev("r2", "Provisioned", "SomethingNew", "None", 0), Healthy, InProgress},
		{"scaling to zero: still provisioning", notReady, rev("r2", "Provisioning", "Processing", "None", 0), Provisioned, InProgress},
		{"scaling to zero: activation failed", notReady, rev("r2", "Provisioned", "ActivationFailed", "None", 0), Provisioned, Completed},
		{"scaling to zero: provisioning failed", notReady, rev("r2", "Failed", "", "", 0), Provisioned, Failed},
		{"scaling to zero: app failed", failedApp, rev("r2", "Provisioned", "", "", 0), Provisioned, Failed},
	}
	for _, tt := range tests {
		if got, msg := Progress(tt.app, tt.rev, tt.goal); got != tt.want {
			t.Errorf("%s: Progress = %v (%s), want %v", tt.name, got, msg, tt.want)
		}
	}
}

func TestSelectContainer(t *testing.T) {
	two := []Container{{"myapp-api", "a"}, {"sidecar", "b"}}
	if n, img, err := SelectContainer(two, "", "myapp-api"); err != nil || n != "myapp-api" || img != "a" {
		t.Errorf("named like the app: %q %q %v", n, img, err)
	}
	if _, _, err := SelectContainer(two, "", "other"); err == nil || !strings.Contains(err.Error(), "myapp-api, sidecar") {
		t.Errorf("ambiguous: %v", err)
	}
	if n, _, err := SelectContainer(two, "sidecar", "x"); err != nil || n != "sidecar" {
		t.Errorf("explicit: %q %v", n, err)
	}
	if _, _, err := SelectContainer(two, "nope", "x"); err == nil {
		t.Error("unknown container accepted")
	}
	if n, _, err := SelectContainer([]Container{{"web", "a"}}, "", "x"); err != nil || n != "web" {
		t.Errorf("single: %q %v", n, err)
	}
	if _, _, err := SelectContainer(nil, "", "x"); err == nil {
		t.Error("no containers accepted")
	}
}

func TestSetMinReplicas(t *testing.T) {
	f := &fakeAZ{
		app:       app(Container{"web", "a"}),
		newRev:    "myapp-api--rev3",
		revisions: []Revision{rev("myapp-api--rev3", "Provisioned", "Stopped", "None", 0)},
	}
	var log bytes.Buffer
	if err := f.client(&log).SetMinReplicas(context.Background(), "rg", "myapp-api", 0, true); err != nil {
		t.Fatalf("SetMinReplicas: %v\n%s", err, log.String())
	}
	up := f.called("update")
	if !strings.Contains(up, "--min-replicas 0") || strings.Contains(up, "--image") {
		t.Errorf("update = %q", up)
	}
	if !strings.Contains(log.String(), "min replicas unset -> 0") {
		t.Errorf("log:\n%s", log.String())
	}
}

// bh release cleanup after a failed canary, as in the first real-cloud run:
// the new revision keeps the image that never started. Scaling to zero
// only needs it provisioned, not ready.
func TestSetMinReplicasToZeroAfterFailedCanary(t *testing.T) {
	one := 1
	a := app(Container{"web", "reg/api:crash"})
	a.Properties.Template.Scale.MinReplicas = &one
	f := &fakeAZ{
		app:       a,
		newRev:    "myapp-api--rev5",
		revisions: []Revision{rev("myapp-api--rev5", "Provisioned", "ActivationFailed", "None", 0)},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var log bytes.Buffer
	if err := f.client(&log).SetMinReplicas(ctx, "rg", "myapp-api", 0, true); err != nil {
		t.Fatalf("SetMinReplicas: %v\n%s", err, log.String())
	}
	if f.called("logs") != "" {
		t.Error("read system logs for a successful scale-down")
	}
}

// At the count already set, nothing changes: an update would create
// another revision for nothing.
func TestSetMinReplicasUnchanged(t *testing.T) {
	zero := 0
	a := app(Container{"web", "a"})
	a.Properties.Template.Scale.MinReplicas = &zero
	f := &fakeAZ{
		app:       a,
		revisions: []Revision{rev("myapp-api--rev1", "Provisioned", "ActivationFailed", "None", 0)},
	}
	var log bytes.Buffer
	if err := f.client(&log).SetMinReplicas(context.Background(), "rg", "myapp-api", 0, true); err != nil {
		t.Fatalf("SetMinReplicas: %v\n%s", err, log.String())
	}
	if f.called("update") != "" {
		t.Errorf("updated anyway: %q", f.called("update"))
	}
	if !strings.Contains(log.String(), "min replicas already 0") {
		t.Errorf("log:\n%s", log.String())
	}
}

func TestFormatSystemLog(t *testing.T) {
	tests := []struct {
		name, raw, want string
		show            bool
	}{
		{"entry", `{"TimeStamp":"t","Type":"Warning","RevisionName":"r2","ReplicaName":"r2-x","Msg":"Back-off pulling image","Reason":"BackOff"}`, "t  Warning  BackOff  r2-x  Back-off pulling image", true},
		{"no revision named", `{"Msg":"Connecting to the events collector...","Reason":"StartingGettingEvents"}`, "StartingGettingEvents  Connecting to the events collector...", true},
		{"other revision", `{"RevisionName":"r1","Msg":"x"}`, "", false},
		{"not json", "WARNING: something az printed", "WARNING: something az printed", true},
		{"json without a message", `{"other":"shape"}`, `{"other":"shape"}`, true},
		{"blank", "   ", "", false},
	}
	for _, tt := range tests {
		got, show := FormatSystemLog(tt.raw, "r2")
		if got != tt.want || show != tt.show {
			t.Errorf("%s: FormatSystemLog = %q, %v; want %q, %v", tt.name, got, show, tt.want, tt.show)
		}
	}
}
