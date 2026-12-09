package aca

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeAZ answers az CLI calls. Each `revision show` returns the next
// revision state (repeating the last); `show` returns the app, whose
// latest ready revision follows the revision once it's Provisioned and
// neither activating nor failed, as on real Container Apps.
type fakeAZ struct {
	app        App
	revisions  []Revision
	calls      [][]string
	newRev     string // latestRevisionName after an update
	logs       string
	replicas   []string // each replica list's JSON in turn (repeating the last); none means []
	replicaErr error
	// reject is an image Azure refuses at update time, as it did for a
	// registry the app can't pull from: the update fails and leaves the app
	// Failed with that image in its template, and every update that still
	// carries it fails too.
	reject string
}

// arg returns the value after flag in args, or "".
func arg(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func (f *fakeAZ) run(_ context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	switch {
	case args[1] == "show":
		return json.Marshal(f.app)
	case args[1] == "update":
		cs := f.app.Properties.Template.Containers
		if img := arg(args, "--image"); img != "" {
			for i := range cs {
				if cs[i].Name == arg(args, "--container-name") {
					cs[i].Image = img
				}
			}
		}
		for _, ct := range cs {
			if f.reject != "" && ct.Image == f.reject {
				f.app.Properties.ProvisioningState = "Failed"
				return nil, fmt.Errorf("exit status 1 (image %s is invalid: DENIED)", ct.Image)
			}
		}
		if m := arg(args, "--min-replicas"); m != "" {
			n := 0
			fmt.Sscan(m, &n)
			f.app.Properties.Template.Scale.MinReplicas = &n
		}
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
		if r.Properties.ProvisioningState == "Provisioned" && !strings.HasPrefix(r.Properties.RunningState, "Activat") && r.Properties.RunningState != "Failed" {
			f.app.Properties.LatestReadyRevisionName = r.Name
		}
		return json.Marshal(r)
	case args[1] == "logs":
		return []byte(f.logs), nil
	case args[1] == "replica" && args[2] == "list":
		if f.replicaErr != nil {
			return nil, f.replicaErr
		}
		if len(f.replicas) == 0 {
			return []byte("[]"), nil
		}
		r := f.replicas[0]
		if len(f.replicas) > 1 {
			f.replicas = f.replicas[1:]
		}
		return []byte(r), nil
	}
	return nil, fmt.Errorf("unexpected call %v", args)
}

func (f *fakeAZ) client(log *bytes.Buffer) *Client {
	return &Client{Run: f.run, Log: log, Poll: time.Millisecond, FailFast: true}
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
		{"az's own entry", `{"TimeStamp":"t","Type":"Normal","Msg":"Connecting to the events collector...","Reason":"StartingGettingEvents"}`, "", false},
		{"revision only in the message", `{"Type":"Warning","Msg":"Revision 'r2' provisioning timed out after progression deadline.","Reason":"Deployment Progress Deadline Exceeded."}`, "Warning  Deployment Progress Deadline Exceeded.  Revision 'r2' provisioning timed out after progression deadline.", true},
		{"line breaks", `{"RevisionName":"r2","Msg":"Image reg/api:x not found in registry. Error: {}\n.","Reason":"ImagePullFail"}`, "ImagePullFail  Image reg/api:x not found in registry. Error: {}.", true},
		{"line breaks between words", `{"RevisionName":"r2","Msg":"first line\r\nsecond line"}`, "first line second line", true},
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

// fixture reads a trimmed capture of az containerapp replica list from a
// real Container Apps run (December 2026, az 2.94), with IDs removed.
func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestReplicaProblems(t *testing.T) {
	decode := func(raw string) []Replica {
		var rs []Replica
		if err := json.Unmarshal([]byte(raw), &rs); err != nil {
			t.Fatal(err)
		}
		return rs
	}
	if got := ReplicaProblems(decode(fixture(t, "replicas-missing-image.json"))); len(got) != 1 ||
		got[0] != (Problem{Replica: "bh-e2e-app-pre--0000002-694998c4ff-ttxrf", Container: "bh-e2e-app", Reason: "ImagePullBackOff", Fatal: true}) {
		t.Errorf("missing image: %+v", got)
	}
	got := ReplicaProblems(decode(fixture(t, "replicas-crash.json")))
	if len(got) != 1 || got[0].Reason != "CrashLoopBackOff" || got[0].Restarts != 5 || !got[0].Fatal {
		t.Fatalf("crash: %+v", got)
	}
	if s := got[0].String(); s != "replica bh-e2e-app-pre--0000004-6df866b88d-lm8zj, container bh-e2e-app: CrashLoopBackOff (5 restarts)" {
		t.Errorf("String() = %q", s)
	}

	var r Replica
	r.Name = "r2-x"
	r.Properties.Containers = []ReplicaContainer{
		{Name: "running", RunningState: "Running"},
		{Name: "creating", RunningState: "Waiting", RunningStateDetails: "Container is waiting with reason: ContainerCreating on node-1."},
		{Name: "pulling-image", RunningState: "Waiting", RunningStateDetails: "Container is waiting with reason: PullingImage on node-1."},
		{Name: "between-pulls", RunningState: "Waiting", RunningStateDetails: "Container is waiting with reason: Unknown on node-1."},
		{Name: "unreadable", RunningState: "Waiting", RunningStateDetails: "Waiting."},
		{Name: "pulling", RunningState: "Waiting", RunningStateDetails: "Container is waiting with reason: ErrImagePull on node-1."},
		{Name: "exited", RunningState: "Terminated", RestartCount: 1},
	}
	got = ReplicaProblems([]Replica{r})
	if len(got) != 1 || got[0].Container != "pulling" || got[0].Fatal {
		t.Errorf("only the first pull failure, not fatal yet: %+v", got)
	}
}

func TestWaitingReason(t *testing.T) {
	for details, want := range map[string]string{
		"Container is waiting with reason: CrashLoopBackOff on node-1.": "CrashLoopBackOff",
		"Container is waiting with reason: ImagePullBackOff":            "ImagePullBackOff",
		"System Identity Container is still running.":                   "",
		"": "",
	} {
		if got := WaitingReason(details); got != want {
			t.Errorf("WaitingReason(%q) = %q, want %q", details, got, want)
		}
	}
}

// A missing image, as seen on real Container Apps: the revision stays
// Activating, but its replica says ImagePullBackOff, so the deploy fails
// then, not 10 minutes later at ActivationFailed.
func TestDeployFailsFastOnMissingImage(t *testing.T) {
	f := &fakeAZ{
		app:       app(Container{"bh-e2e-app", "reg/api:old"}),
		newRev:    "myapp-api--rev2",
		revisions: []Revision{rev("myapp-api--rev2", "Provisioned", "Activating", "None", 1)},
		replicas:  []string{"[]", fixture(t, "replicas-missing-image.json")},
		logs:      `{"TimeStamp":"t1","Type":"Warning","RevisionName":"myapp-api--rev2","ReplicaName":"r2-x","Msg":"Image reg/api:missing not found in registry.\n.","Reason":"ImagePullFail"}` + "\n",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var log bytes.Buffer
	_, err := f.client(&log).Deploy(ctx, "rg", "myapp-api", "", "reg/api:missing", nil, true)
	if err == nil || !strings.Contains(err.Error(), "a replica is in ImagePullBackOff") {
		t.Fatalf("err = %v\n%s", err, log.String())
	}
	for _, want := range []string{
		"  replica bh-e2e-app-pre--0000002-694998c4ff-ttxrf, container bh-e2e-app: ImagePullBackOff\n",
		"t1  Warning  ImagePullFail  r2-x  Image reg/api:missing not found in registry.\n",
	} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, log.String())
		}
	}
	if l := f.called("replica"); !strings.Contains(l, "--revision myapp-api--rev2") || !strings.Contains(l, "--resource-group rg") {
		t.Errorf("replica call = %q", l)
	}
}

// With FailFast off, a crash loop is reported once but the wait goes on to
// Azure's verdict.
func TestDeployWithoutFailFast(t *testing.T) {
	crash := fixture(t, "replicas-crash.json")
	f := &fakeAZ{
		app:    app(Container{"bh-e2e-app", "reg/api:old"}),
		newRev: "myapp-api--rev2",
		revisions: []Revision{
			rev("myapp-api--rev2", "Provisioned", "Activating", "None", 1),
			rev("myapp-api--rev2", "Provisioned", "Activating", "None", 1),
			rev("myapp-api--rev2", "Provisioned", "ActivationFailed", "Unhealthy", 1),
		},
		replicas: []string{crash},
	}
	var log bytes.Buffer
	c := f.client(&log)
	c.FailFast = false
	_, err := c.Deploy(context.Background(), "rg", "myapp-api", "", "reg/api:crash", nil, true)
	if err == nil || !strings.Contains(err.Error(), "gave up starting the revision") {
		t.Fatalf("err = %v", err)
	}
	if n := strings.Count(log.String(), "CrashLoopBackOff (5 restarts)"); n != 1 {
		t.Errorf("problem logged %d times, want once:\n%s", n, log.String())
	}
}

// A replica list that fails is no signal: the wait carries on.
func TestDeployReplicaListFails(t *testing.T) {
	f := &fakeAZ{
		app:    app(Container{"web", "reg/api:old"}),
		newRev: "myapp-api--rev2",
		revisions: []Revision{
			rev("myapp-api--rev2", "Provisioned", "Activating", "None", 1),
			rev("myapp-api--rev2", "Provisioned", "Running", "Healthy", 1),
		},
		replicaErr: fmt.Errorf("ResourceNotFound"),
	}
	var log bytes.Buffer
	if _, err := f.client(&log).Deploy(context.Background(), "rg", "myapp-api", "", "reg/api:new", nil, true); err != nil {
		t.Fatalf("Deploy: %v\n%s", err, log.String())
	}
}

// An image Azure rejects at update time (seen on real Container Apps with
// a registry the app can't pull from): Deploy puts the previous image and
// replica count back, so the canary's scale-down that follows works.
func TestDeployRejectedImageIsUndone(t *testing.T) {
	f := &fakeAZ{
		app:    app(Container{"web", "reg/api:old"}),
		newRev: "myapp-api--rev2",
		reject: "ghcr.io/other/api:1",
	}
	var log bytes.Buffer
	one := 1
	c := f.client(&log)
	_, err := c.Deploy(context.Background(), "rg", "myapp-api", "", "ghcr.io/other/api:1", &one, true)
	if err == nil || !strings.Contains(err.Error(), "DENIED") {
		t.Fatalf("err = %v", err)
	}
	a := f.app.Properties
	if a.ProvisioningState != "Succeeded" || a.Template.Containers[0].Image != "reg/api:old" {
		t.Errorf("app left %s with %s", a.ProvisioningState, a.Template.Containers[0].Image)
	}
	if m := a.Template.Scale.MinReplicas; m == nil || *m != 0 {
		t.Errorf("min replicas = %v, want 0 again", m)
	}
	for _, want := range []string{"Azure rejected the update and left the app Failed with ghcr.io/other/api:1; putting reg/api:old back", "back on reg/api:old"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, log.String())
		}
	}
	if err := c.SetMinReplicas(context.Background(), "rg", "myapp-api", 0, false); err != nil {
		t.Errorf("the app can't be scaled afterwards: %v", err)
	}
}

// Without the fix, this is what the canary's scale-down ran into.
func TestFakeKeepsRejecting(t *testing.T) {
	f := &fakeAZ{app: app(Container{"web", "reg/api:old"}), reject: "bad:1"}
	var log bytes.Buffer
	c := f.client(&log)
	if _, err := c.UpdateApp(context.Background(), "rg", "myapp-api", Update{Image: "bad:1", Container: "web"}); err == nil {
		t.Fatal("rejected image accepted")
	}
	if err := c.SetMinReplicas(context.Background(), "rg", "myapp-api", 0, false); err == nil {
		t.Error("an update carrying the rejected image was accepted")
	}
}

// A failed update that left the app as it was needs no undoing.
func TestRestoreLeavesAnUnchangedApp(t *testing.T) {
	for _, tt := range []struct {
		name, state, image string
	}{
		{"not failed", "Succeeded", "bad:1"},
		{"failed, other image", "Failed", "reg/api:old"},
	} {
		f := &fakeAZ{app: app(Container{"web", tt.image})}
		f.app.Properties.ProvisioningState = tt.state
		var log bytes.Buffer
		f.client(&log).Restore("rg", "myapp-api", "web", "bad:1", "reg/api:old", nil)
		if l := f.called("update"); l != "" {
			t.Errorf("%s: updated anyway: %q", tt.name, l)
		}
	}
}

func TestRestoreFails(t *testing.T) {
	f := &fakeAZ{app: app(Container{"web", "bad:1"}), reject: "bad:1"}
	f.app.Properties.ProvisioningState = "Failed"
	var log bytes.Buffer
	// prev is rejected too: nothing to go back to.
	f.client(&log).Restore("rg", "myapp-api", "web", "bad:1", "bad:1", nil)
	if !strings.Contains(log.String(), "putting bad:1 back failed too") {
		t.Errorf("log:\n%s", log.String())
	}
}
