package aca

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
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
	active     []Revision // what revision list returns
	newRev     string     // latestRevisionName after an update
	logs       string
	replicas   []string // each replica list's JSON in turn (repeating the last); none means []
	replicaErr error
	// reject is an image Azure refuses while it updates the app. As recorded
	// on real Container Apps (#48), the app is then Failed, show still gives
	// the image and minimum from before, and what was asked for is kept out of
	// sight in asked: later updates add to it, so they're refused too until
	// one names another image, and that one applies all of it.
	reject string
	asked  Update
	// updating is how many more shows find Azure still busy with an update.
	// Until then show gives the values from before it; then it's applied
	// (or refused), with what's in asked.
	updating int
}

// update applies an az containerapp update to the app, or refuses it.
func (f *fakeAZ) update(args []string) error {
	for i, a := range args[:len(args)-1] {
		switch v := args[i+1]; a {
		case "--container-name":
			f.asked.Container = v
		case "--image":
			f.asked.Image = v
		case "--min-replicas":
			n, err := strconv.Atoi(v)
			if err != nil {
				return err
			}
			f.asked.MinReplicas = &n
		}
	}
	p := &f.app.Properties
	if f.reject != "" && f.asked.Image == f.reject {
		p.ProvisioningState = "Failed"
		return fmt.Errorf("exit status 1 (%s: DENIED)", f.reject)
	}
	for i := range p.Template.Containers {
		if f.asked.Image != "" && p.Template.Containers[i].Name == f.asked.Container {
			p.Template.Containers[i].Image = f.asked.Image
		}
	}
	if f.asked.MinReplicas != nil {
		p.Template.Scale.MinReplicas = f.asked.MinReplicas
	}
	f.asked = Update{}
	p.ProvisioningState = "Succeeded"
	return nil
}

func (f *fakeAZ) run(_ context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	switch {
	case args[1] == "show":
		if f.updating > 0 {
			busy := f.app
			busy.Properties.ProvisioningState = "InProgress"
			if f.updating--; f.updating == 0 {
				_ = f.update([]string{"containerapp", "update"})
				if f.newRev != "" && f.app.Properties.ProvisioningState == "Succeeded" {
					f.app.Properties.LatestRevisionName = f.newRev
				}
			}
			return json.Marshal(busy)
		}
		return json.Marshal(f.app)
	case args[1] == "update":
		if err := f.update(args); err != nil {
			return nil, err
		}
		if f.newRev != "" {
			f.app.Properties.LatestRevisionName = f.newRev
		}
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
	case args[1] == "revision" && args[2] == "list":
		return json.Marshal(f.active)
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

// #48: an image Azure rejects at update time. Deploy puts back the image and
// the minimum the app had, in one update, and the app can be scaled again.
func TestDeployRejectedImage(t *testing.T) {
	zero, one := 0, 1
	for _, tt := range []struct {
		name            string
		before, canary  *int
		wantMin         *int
		wantUpdate, log string
	}{
		{"canary from 0", &zero, &one, &zero, "--image reg/api:old --min-replicas 0", "putting reg/api:old back, with min replicas 0"},
		{"canary that was already at 1", &one, &one, &one, "--image reg/api:old --min-replicas 1", "putting reg/api:old back, with min replicas 1"},
		// Azure's default minimum is 0. Without naming it, the canary's
		// rejected 1 would be applied with the good image.
		{"canary with no minimum set", nil, &one, &zero, "--image reg/api:old --min-replicas 0", "putting reg/api:old back, with min replicas 0"},
		{"stable", &one, nil, &one, "--image reg/api:old --min-replicas 1", "putting reg/api:old back, with min replicas 1"},
		{"stable with no minimum set", nil, nil, nil, "--image reg/api:old --output", "putting reg/api:old back\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeAZ{app: app(Container{"web", "reg/api:old"}), reject: "ghcr.io/other/api:1"}
			f.app.Properties.Template.Scale.MinReplicas = tt.before
			var log bytes.Buffer
			c := f.client(&log)
			res, err := c.Deploy(context.Background(), "rg", "myapp-api", "", "ghcr.io/other/api:1", tt.canary, true)
			if err == nil || !strings.Contains(err.Error(), "DENIED") {
				t.Fatalf("err = %v, want the rejection", err)
			}
			if res.Revision != "" || res.PreviousImage != "reg/api:old" {
				t.Errorf("result = %+v", res)
			}
			p := f.app.Properties
			if p.ProvisioningState != "Succeeded" || p.Template.Containers[0].Image != "reg/api:old" {
				t.Errorf("app left %s with %s", p.ProvisioningState, p.Template.Containers[0].Image)
			}
			if got := p.Template.Scale.MinReplicas; (got == nil) != (tt.wantMin == nil) || (got != nil && *got != *tt.wantMin) {
				t.Errorf("min replicas = %v, want %v", got, tt.wantMin)
			}
			if last := strings.Join(f.calls[len(f.calls)-1], " "); !strings.Contains(last, tt.wantUpdate) {
				t.Errorf("last call = %q, want %q in it", last, tt.wantUpdate)
			}
			for _, want := range []string{tt.log, "back on reg/api:old"} {
				if !strings.Contains(log.String(), want) {
					t.Errorf("log lacks %q:\n%s", want, log.String())
				}
			}
			if err := c.SetMinReplicas(context.Background(), "rg", "myapp-api", 0, false); err != nil {
				t.Errorf("the app can't be scaled afterwards: %v", err)
			}
		})
	}
}

// The previous image is put back even when the deploy's time has run out.
func TestDeployRejectedImageAfterTimeout(t *testing.T) {
	f := &fakeAZ{app: app(Container{"web", "reg/api:old"}), reject: "bad:1"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var log bytes.Buffer
	c := f.client(&log)
	c.Run = func(ctx context.Context, args ...string) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out, err := f.run(ctx, args...)
		if err != nil {
			cancel()
		}
		return out, err
	}
	if _, err := c.Deploy(ctx, "rg", "myapp-api", "", "bad:1", nil, true); err == nil {
		t.Fatal("rejected image accepted")
	}
	if !strings.Contains(log.String(), "back on reg/api:old") {
		t.Errorf("log:\n%s", log.String())
	}
}

// An update that failed without reaching the app changes nothing.
func TestDeployUpdateFailsElsewhere(t *testing.T) {
	f := &fakeAZ{app: app(Container{"web", "reg/api:old"})}
	updates := 0
	var log bytes.Buffer
	c := f.client(&log)
	c.Run = func(ctx context.Context, args ...string) ([]byte, error) {
		if args[1] == "update" {
			updates++
			return nil, errors.New("connection reset")
		}
		return f.run(ctx, args...)
	}
	if _, err := c.Deploy(context.Background(), "rg", "myapp-api", "", "reg/api:new", nil, true); err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Fatalf("err = %v", err)
	}
	if updates != 1 || strings.Contains(log.String(), "back") {
		t.Errorf("%d updates, want 1; log:\n%s", updates, log.String())
	}
}

// When the app can't be repaired, the log says so and the error is still
// the deploy's own.
func TestDeployRejectedImageNotPutBack(t *testing.T) {
	for _, tt := range []struct{ name, failing, want string }{
		{"reading the app fails", "show", "couldn't check the app after the failed update: myapp-api: couldn't read its status 5 times in a row: az containerapp show: expired"},
		{"the previous image is refused too", "update", "putting reg/api:old back failed too: az containerapp update: expired"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeAZ{app: app(Container{"web", "reg/api:old"}), reject: "bad:1"}
			var log bytes.Buffer
			c := f.client(&log)
			rejected := false
			c.Run = func(ctx context.Context, args ...string) ([]byte, error) {
				if rejected && args[1] == tt.failing {
					return nil, errors.New("expired")
				}
				out, err := f.run(ctx, args...)
				rejected = rejected || err != nil
				return out, err
			}
			if _, err := c.Deploy(context.Background(), "rg", "myapp-api", "", "bad:1", nil, true); err == nil || !strings.Contains(err.Error(), "DENIED") {
				t.Fatalf("err = %v, want the rejection", err)
			}
			if !strings.Contains(log.String(), tt.want) {
				t.Errorf("log lacks %q:\n%s", tt.want, log.String())
			}
		})
	}
}

// An update somebody else started, or one whose az was stopped, is still
// running: show gives the minimum from before it. Recorded on real Container
// Apps, bh said "already 0" and Azure then set it to 1.
func TestSetMinReplicasDuringUpdate(t *testing.T) {
	zero, one := 0, 1
	f := &fakeAZ{
		app: app(Container{"web", "reg/api:old"}), newRev: "myapp-api--rev2",
		asked: Update{Image: "reg/api:new", Container: "web", MinReplicas: &one}, updating: 2,
	}
	f.app.Properties.Template.Scale.MinReplicas = &zero
	var log bytes.Buffer
	if err := f.client(&log).SetMinReplicas(context.Background(), "rg", "myapp-api", 0, false); err != nil {
		t.Fatalf("SetMinReplicas: %v\n%s", err, log.String())
	}
	p := f.app.Properties.Template
	if *p.Scale.MinReplicas != 0 || p.Containers[0].Image != "reg/api:new" {
		t.Errorf("app left at a minimum of %d with %s", *p.Scale.MinReplicas, p.Containers[0].Image)
	}
	if n := strings.Count(log.String(), "waiting for Azure to finish an update"); n != 1 {
		t.Errorf("said it's waiting %d times, want once:\n%s", n, log.String())
	}
	if !strings.Contains(log.String(), "min replicas 1 -> 0") {
		t.Errorf("log:\n%s", log.String())
	}
}

// az is stopped at the time limit while Azure updates the app. Once Azure is
// done, a good image is left alone, and a rejected one is undone.
func TestDeployStoppedMidUpdate(t *testing.T) {
	for _, tt := range []struct {
		name, image, want string
		updates           int
	}{
		{"good image", "reg/api:new", "reg/api:new", 1},
		{"rejected image", "bad:1", "reg/api:old", 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeAZ{app: app(Container{"web", "reg/api:old"}), newRev: "myapp-api--rev2", reject: "bad:1"}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			updates := 0
			var log bytes.Buffer
			c := f.client(&log)
			c.Run = func(ctx context.Context, args ...string) ([]byte, error) {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if args[1] == "update" {
					if updates++; updates == 1 {
						f.asked, f.updating = Update{Image: tt.image, Container: "web"}, 2
						cancel()
						return nil, errors.New("stopped: the time ran out")
					}
				}
				return f.run(ctx, args...)
			}
			_, err := c.Deploy(ctx, "rg", "myapp-api", "", tt.image, nil, true)
			if err == nil || !strings.Contains(err.Error(), "the time ran out") {
				t.Fatalf("err = %v, want the update's own", err)
			}
			p := f.app.Properties
			if p.ProvisioningState != "Succeeded" || p.Template.Containers[0].Image != tt.want || updates != tt.updates {
				t.Errorf("app left %s with %s after %d updates\n%s", p.ProvisioningState, p.Template.Containers[0].Image, updates, log.String())
			}
		})
	}
}

// An update that never finishes ends the command at its time limit.
func TestUpdateNeverFinishes(t *testing.T) {
	f := &fakeAZ{app: app(Container{"web", "reg/api:old"}), updating: 1 << 30}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	var log bytes.Buffer
	_, err := f.client(&log).Deploy(ctx, "rg", "myapp-api", "", "reg/api:new", nil, true)
	if err == nil || !strings.Contains(err.Error(), "gave up waiting (waiting for Azure to finish an update") {
		t.Errorf("err = %v", err)
	}
	if f.called("update") != "" {
		t.Error("updated the app anyway")
	}
}

// During an update the latest revision is still the one before it, and
// waiting for that would succeed at once.
func TestWaitLatestDuringUpdate(t *testing.T) {
	f := &fakeAZ{
		app: app(Container{"web", "reg/api:old"}), newRev: "myapp-api--rev2", updating: 2,
		asked:     Update{Image: "reg/api:new", Container: "web"},
		revisions: []Revision{rev("myapp-api--rev2", "Provisioned", "Running", "Healthy", 1)},
	}
	var log bytes.Buffer
	if err := f.client(&log).WaitLatest(context.Background(), "rg", "myapp-api"); err != nil {
		t.Fatalf("WaitLatest: %v\n%s", err, log.String())
	}
	if got := f.called("revision"); !strings.Contains(got, "--revision myapp-api--rev2") {
		t.Errorf("waited with %q, want the new revision", got)
	}
}

// withTraffic is a with the configuration Azure gives an app in mode with
// these traffic rules, in the JSON the API uses.
func withTraffic(t *testing.T, a App, mode, traffic string) App {
	t.Helper()
	cfg := `{"activeRevisionsMode":"` + mode + `","ingress":` + traffic + `}`
	if err := json.Unmarshal([]byte(cfg), &a.Properties.Configuration); err != nil {
		t.Fatal(err)
	}
	return a
}

// The rules as recorded on real Container Apps, after az containerapp ingress
// traffic set --revision-weight with a revision's name.
const pinnedTraffic = `{"traffic":[{"revisionName":"myapp-api--rev1","weight":100}]}`

func TestNewRevisionTraffic(t *testing.T) {
	for _, tt := range []struct {
		name, mode, ingress string
		percent             int
		rest                string
	}{
		{"single", "Single", `{"traffic":[{"latestRevision":true,"weight":100}]}`, 100, ""},
		{"single ignores the rules", "Single", pinnedTraffic, 100, ""},
		{"multiple, all to the latest", "Multiple", `{"traffic":[{"latestRevision":true,"weight":100}]}`, 100, ""},
		{"pinned", "Multiple", pinnedTraffic, 0, "myapp-api--rev1 (100%)"},
		{"pinned to two", "Multiple", `{"traffic":[{"revisionName":"a","weight":80},{"revisionName":"b","weight":20}]}`, 0, "a (80%), b (20%)"},
		{"split", "Multiple", `{"traffic":[{"latestRevision":true,"weight":20},{"revisionName":"a","weight":80}]}`, 20, "a (80%)"},
		{"a revision at 0 doesn't count", "Multiple", `{"traffic":[{"latestRevision":true,"weight":100},{"revisionName":"a","weight":0}]}`, 100, ""},
		{"no ingress", "Multiple", `null`, 100, ""},
		{"no rules", "Multiple", `{"traffic":null}`, 100, ""},
	} {
		percent, rest := NewRevisionTraffic(withTraffic(t, app(), tt.mode, tt.ingress))
		if percent != tt.percent || rest != tt.rest {
			t.Errorf("%s: %d%%, rest %q; want %d%%, rest %q", tt.name, percent, rest, tt.percent, tt.rest)
		}
	}
}

// A new revision would be healthy and get no requests, so nothing is
// deployed, and the error says how to change that.
func TestDeployPinnedTraffic(t *testing.T) {
	f := &fakeAZ{
		app:       withTraffic(t, app(Container{"web", "reg/api:old"}), "Multiple", pinnedTraffic),
		newRev:    "myapp-api--rev2",
		revisions: []Revision{rev("myapp-api--rev2", "Provisioned", "Running", "Healthy", 1)},
	}
	var log bytes.Buffer
	one := 1
	res, err := f.client(&log).Deploy(context.Background(), "rg", "myapp-api", "", "reg/api:new", &one, true)
	if err == nil {
		t.Fatal("the deploy succeeded, though nobody would reach the new revision")
	}
	for _, want := range []string{"not deployed", "pinned to myapp-api--rev1 (100%)",
		"az containerapp ingress traffic set --name myapp-api --resource-group rg --revision-weight latest=100"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
	if res.Revision != "" || len(f.calls) != 1 {
		t.Errorf("result %+v after calls %q, want only the app read", res, f.calls)
	}
}

// A split is somebody's choice, so the deploy goes ahead, and says so.
func TestDeploySplitTraffic(t *testing.T) {
	f := &fakeAZ{
		app: withTraffic(t, app(Container{"web", "reg/api:old"}), "Multiple",
			`{"traffic":[{"latestRevision":true,"weight":20},{"revisionName":"myapp-api--rev0","weight":80}]}`),
		newRev:    "myapp-api--rev2",
		revisions: []Revision{rev("myapp-api--rev2", "Provisioned", "Running", "Healthy", 1)},
	}
	var log bytes.Buffer
	res, err := f.client(&log).Deploy(context.Background(), "rg", "myapp-api", "", "reg/api:new", nil, true)
	if err != nil || res.Revision != "myapp-api--rev2" {
		t.Fatalf("result %+v, err %v", res, err)
	}
	if want := "will get 20% of the traffic; the rest stays on myapp-api--rev0 (80%)"; !strings.Contains(log.String(), want) {
		t.Errorf("log lacks %q:\n%s", want, log.String())
	}
}

// failReads makes reads fail for a moment, as Azure's 503 did in a real run
// on 2027-01-01: the calls to sub after the first ok ones, n times.
func failReads(f *fakeAZ, sub string, ok, n int) func(context.Context, ...string) ([]byte, error) {
	seen := 0
	return func(ctx context.Context, args ...string) ([]byte, error) {
		if args[1] == sub {
			if seen++; seen > ok && seen <= ok+n {
				return nil, errors.New("exit status 1 (Service Unavailable)")
			}
		}
		return f.run(ctx, args...)
	}
}

// A status read that fails says nothing about the deploy, which goes on.
func TestDeploySurvivesFailedRead(t *testing.T) {
	for _, tt := range []struct {
		name, sub string
		ok, n     int
		updating  int
		reject    string
		want      string // in the log
	}{
		// The first `show` is the one before the deploy.
		{"the revision, once", "revision", 1, 1, 0, "", "trying again (1 of 5): az containerapp revision: exit status 1"},
		{"the app, right after the update", "show", 1, 4, 0, "", "trying again (4 of 5)"},
		{"the app, during an earlier update", "show", 1, 2, 3, "", "trying again (2 of 5)"},
		{"the app, after Azure rejected the image", "show", 1, 1, 0, "reg/api:new", "back on reg/api:old"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeAZ{
				app: app(Container{"web", "reg/api:old"}), newRev: "myapp-api--rev2", updating: tt.updating, reject: tt.reject,
				revisions: []Revision{
					rev("myapp-api--rev2", "Provisioned", "Activating", "None", 1),
					rev("myapp-api--rev2", "Provisioned", "Running", "Healthy", 1),
				},
			}
			var log bytes.Buffer
			c := f.client(&log)
			c.Run = failReads(f, tt.sub, tt.ok, tt.n)
			_, err := c.Deploy(context.Background(), "rg", "myapp-api", "", "reg/api:new", nil, true)
			if (err != nil) != (tt.reject != "") {
				t.Errorf("err = %v", err)
			}
			if !strings.Contains(log.String(), tt.want) {
				t.Errorf("log lacks %q:\n%s", tt.want, log.String())
			}
		})
	}
}

// Before anything has changed, a failed read ends the command at once: it's
// probably a mistyped name.
func TestDeployFirstReadFails(t *testing.T) {
	f := &fakeAZ{app: app(Container{"web", "reg/api:old"})}
	var log bytes.Buffer
	c := f.client(&log)
	c.Run = failReads(f, "show", 0, 1)
	_, err := c.Deploy(context.Background(), "rg", "nope", "", "reg/api:new", nil, true)
	if err == nil || !strings.Contains(err.Error(), "az containerapp show: exit status 1") || log.Len() != 0 {
		t.Errorf("err = %v, log:\n%s", err, log.String())
	}
}

// activeRevision is a revision as revision list returns it, from a real app
// whose traffic was pinned.
func activeRevision(name string, minimum, traffic int) Revision {
	r := rev(name, "Provisioned", "Running", "Healthy", minimum)
	r.Properties.Active, r.Properties.TrafficWeight = true, traffic
	r.Properties.Template.Scale.MinReplicas = &minimum
	return r
}

// On real Container Apps (2027-01-01), scaling a pinned app to 0 left the
// revision with the traffic running, and one without any but with a minimum
// of 1. Only the new revision got the 0.
func TestSetMinReplicasOthersRunning(t *testing.T) {
	const move = "az containerapp ingress traffic set --name myapp-api --resource-group rg --revision-weight latest=100"
	const stop = "az containerapp revision deactivate --name myapp-api --resource-group rg --revision "
	unset := activeRevision("myapp-api--unset", 0, 0)
	unset.Properties.Template.Scale.MinReplicas = nil
	inactive := activeRevision("myapp-api--inactive", 1, 0)
	inactive.Properties.Active = false
	latest := activeRevision("myapp-api--rev3", 0, 0)
	for _, tt := range []struct {
		name    string
		before  int // the minimum before
		others  []Revision
		want    []string // in the error; none means no error
		without string
	}{
		{"pinned", 1, []Revision{activeRevision("myapp-api--rev1", 1, 100), activeRevision("myapp-api--rev2", 2, 0)},
			[]string{"myapp-api--rev1: minimum 1, 100% of the traffic", "myapp-api--rev2: minimum 2, 0% of the traffic",
				move, stop + "myapp-api--rev1", stop + "myapp-api--rev2"}, "myapp-api--rev3"},
		{"already 0", 0, []Revision{activeRevision("myapp-api--rev1", 1, 100)}, []string{"myapp-api--rev1: minimum 1"}, "myapp-api--rev3"},
		{"no traffic to move", 1, []Revision{activeRevision("myapp-api--rev2", 1, 0)}, []string{stop + "myapp-api--rev2"}, "ingress traffic"},
		{"the others are idle", 1, []Revision{activeRevision("myapp-api--rev1", 0, 100), unset, inactive}, nil, ""},
	} {
		for _, wait := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, wait %v", tt.name, wait), func(t *testing.T) {
				f := &fakeAZ{
					app: withTraffic(t, app(Container{"web", "a"}), "Multiple", pinnedTraffic), newRev: "myapp-api--rev3",
					active: append([]Revision{latest}, tt.others...), revisions: []Revision{latest},
				}
				f.app.Properties.Template.Scale.MinReplicas = &tt.before
				if tt.before == 0 {
					f.app.Properties.LatestRevisionName = "myapp-api--rev3"
				}
				var log bytes.Buffer
				err := f.client(&log).SetMinReplicas(context.Background(), "rg", "myapp-api", 0, wait)
				if len(tt.want) == 0 {
					if err != nil {
						t.Errorf("err = %v, want none", err)
					}
					return
				}
				if err == nil {
					t.Fatal("no error, though the app keeps running")
				}
				for _, want := range tt.want {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error lacks %q:\n%v", want, err)
					}
				}
				if strings.Contains(err.Error(), tt.without) {
					t.Errorf("error mentions %q:\n%v", tt.without, err)
				}
			})
		}
	}
}

// Above 0 there's nothing left running by mistake, but the count doesn't
// reach the revision with the traffic.
func TestSetMinReplicasPinnedScaleUp(t *testing.T) {
	f := &fakeAZ{app: withTraffic(t, app(Container{"web", "a"}), "Multiple", pinnedTraffic)}
	var log bytes.Buffer
	if err := f.client(&log).SetMinReplicas(context.Background(), "rg", "myapp-api", 2, false); err != nil {
		t.Fatal(err)
	}
	if want := "the traffic is on myapp-api--rev1 (100%), which keeps its own minimum"; !strings.Contains(log.String(), want) {
		t.Errorf("log lacks %q:\n%s", want, log.String())
	}
}

// Revisions that can't be listed are an error too: the app may be running.
func TestSetMinReplicasCannotListRevisions(t *testing.T) {
	f := &fakeAZ{app: withTraffic(t, app(Container{"web", "a"}), "Multiple", pinnedTraffic)}
	var log bytes.Buffer
	c := f.client(&log)
	c.Run = failReads(f, "revision", 0, 99)
	err := c.SetMinReplicas(context.Background(), "rg", "myapp-api", 0, false)
	if err == nil || !strings.Contains(err.Error(), "couldn't check whether other revisions keep running") {
		t.Errorf("err = %v", err)
	}
	c.Run = failReads(f, "revision", 0, 1)
	if err := c.SetMinReplicas(context.Background(), "rg", "myapp-api", 0, false); err != nil {
		t.Errorf("one failed read: %v", err)
	}
}
