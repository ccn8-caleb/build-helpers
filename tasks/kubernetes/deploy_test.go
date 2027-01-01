package kubernetes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// dep builds a Deployment for tests.
func dep(image string, gen, observed int64, desired, total, updated, available int) Deployment {
	var d Deployment
	d.Metadata.Name, d.Metadata.Generation = "api", gen
	d.Spec.Replicas = &desired
	d.Spec.Selector.MatchLabels = map[string]string{"app": "api"}
	d.Spec.Template.Spec.Containers = append(d.Spec.Template.Spec.Containers, struct {
		Name  string `json:"name"`
		Image string `json:"image"`
	}{"api", image})
	d.Status.ObservedGeneration, d.Status.Replicas, d.Status.UpdatedReplicas, d.Status.AvailableReplicas = observed, total, updated, available
	return d
}

func TestProgress(t *testing.T) {
	deadline := dep("new", 2, 2, 2, 3, 1, 2)
	deadline.Status.Conditions = append(deadline.Status.Conditions, struct {
		Type    string `json:"type"`
		Status  string `json:"status"`
		Reason  string `json:"reason"`
		Message string `json:"message"`
	}{"Progressing", "False", "ProgressDeadlineExceeded", `ReplicaSet "api-7d4" has timed out progressing.`})
	tests := []struct {
		name string
		d    Deployment
		want State
	}{
		{"controller hasn't seen it", dep("new", 2, 1, 2, 2, 2, 2), InProgress},
		{"updating", dep("new", 2, 2, 2, 3, 1, 2), InProgress},
		{"old pods terminating", dep("new", 2, 2, 2, 3, 2, 2), InProgress},
		{"not yet available", dep("new", 2, 2, 2, 2, 2, 1), InProgress},
		{"done", dep("new", 2, 2, 2, 2, 2, 2), Completed},
		{"done at zero replicas", dep("new", 2, 2, 0, 0, 0, 0), Completed},
		{"rolled back", dep("old", 3, 3, 2, 2, 2, 2), Failed},
		{"progress deadline", deadline, Failed},
	}
	for _, tt := range tests {
		if got, msg := Progress(tt.d, 2, "api", "new"); got != tt.want {
			t.Errorf("%s: Progress = %v (%s), want %v", tt.name, got, msg, tt.want)
		}
	}
	if s, _ := ScaleProgress(dep("x", 1, 1, 0, 1, 1, 1), 0); s != InProgress {
		t.Error("scaling to 0 with a pod left should still be in progress")
	}
	if s, _ := ScaleProgress(dep("x", 1, 1, 0, 0, 0, 0), 0); s != Completed {
		t.Error("scaled to 0 should be complete")
	}
	if s, _ := ScaleProgress(dep("x", 1, 1, 3, 3, 3, 3), 0); s != Failed {
		t.Error("replicas changed by someone else should fail")
	}
}

func pod(name, image, reason string, restarts int, exit *int) Pod {
	var p Pod
	p.Metadata.Name = name
	p.Spec.Containers = append(p.Spec.Containers, struct {
		Name  string `json:"name"`
		Image string `json:"image"`
	}{"api", image})
	cs := ContainerStatus{Name: "api", RestartCount: restarts}
	if reason != "" {
		cs.State.Waiting = &struct {
			Reason  string `json:"reason"`
			Message string `json:"message"`
		}{reason, "details"}
	}
	if exit != nil {
		cs.LastState.Terminated = &struct {
			ExitCode int    `json:"exitCode"`
			Reason   string `json:"reason"`
		}{*exit, "Error"}
	}
	p.Status.ContainerStatuses = []ContainerStatus{cs}
	return p
}

func TestPodProblems(t *testing.T) {
	one := 1
	pods := []Pod{
		pod("api-old-1", "old", "CrashLoopBackOff", 9, &one), // old pod: ignored
		pod("api-new-1", "new", "ContainerCreating", 0, nil), // normal start: ignored
		pod("api-new-2", "new", "ErrImagePull", 0, nil),      // first pull failure: reported, not fatal
		pod("api-new-3", "new", "CrashLoopBackOff", 3, &one), // fatal, with exit code
		pod("api-new-4", "new", "", 0, nil),                  // running
	}
	got := PodProblems(pods, "api", "new")
	if len(got) != 2 || got[0].Pod != "api-new-2" || got[0].Fatal || got[1].Pod != "api-new-3" || !got[1].Fatal {
		t.Fatalf("PodProblems = %+v", got)
	}
	if s := got[1].String(); !strings.Contains(s, "CrashLoopBackOff (last exit code 1, 3 restarts)") {
		t.Errorf("String = %q", s)
	}
}

// fakeKubectl serves a deployment whose status steps through states, and
// pods, and records calls.
type fakeKubectl struct {
	states []Deployment // successive `get deployment` results after set image
	before Deployment
	pods   []Pod
	set    bool
	calls  []string
}

func (f *fakeKubectl) run(_ context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	switch {
	case args[0] == "get" && args[1] == "deployment":
		if !f.set {
			return json.Marshal(f.before)
		}
		d := f.states[0]
		if len(f.states) > 1 {
			f.states = f.states[1:]
		}
		return json.Marshal(d)
	case args[0] == "get" && args[1] == "pods":
		return json.Marshal(map[string]any{"items": f.pods})
	case args[0] == "set":
		f.set = true
		return nil, nil
	case args[0] == "scale":
		return nil, nil
	case args[0] == "logs":
		return []byte("panic: config missing\n"), nil
	}
	return nil, fmt.Errorf("unexpected %v", args)
}

func (f *fakeKubectl) client(log *bytes.Buffer) *Client {
	return &Client{Run: f.run, Context: "ctx", Namespace: "prod", Log: log, Poll: time.Millisecond, FailFast: true}
}

func TestDeployCompletes(t *testing.T) {
	f := &fakeKubectl{
		before: dep("old", 1, 1, 2, 2, 2, 2),
		states: []Deployment{dep("new", 2, 2, 2, 2, 2, 2), dep("new", 2, 2, 2, 3, 1, 2), dep("new", 2, 2, 2, 2, 2, 2)},
	}
	var log bytes.Buffer
	res, err := f.client(&log).Deploy(context.Background(), "api", "", "new", nil, true)
	if err != nil {
		t.Fatalf("Deploy: %v\n%s", err, log.String())
	}
	if res.Container != "api" || res.PreviousImage != "old" {
		t.Errorf("result = %+v", res)
	}
	var setCall string
	for _, c := range f.calls {
		if strings.HasPrefix(c, "set ") {
			setCall = c
		}
	}
	if setCall != "set image deployment/api api=new -n prod --context ctx" {
		t.Errorf("set call = %q", setCall)
	}
}

// The API server can be away for a moment, both right after the image change
// and while the rollout goes on.
func TestDeploySurvivesFailedReads(t *testing.T) {
	f := &fakeKubectl{
		before: dep("old", 1, 1, 2, 2, 2, 2),
		states: []Deployment{dep("new", 2, 1, 2, 2, 0, 2), dep("new", 2, 2, 2, 2, 2, 2)},
	}
	var log bytes.Buffer
	c := f.client(&log)
	reads := 0
	c.Run = func(ctx context.Context, args ...string) ([]byte, error) {
		if args[0] == "get" && args[1] == "deployment" {
			if reads++; reads == 2 || reads == 4 {
				return nil, errors.New("connection refused")
			}
		}
		return f.run(ctx, args...)
	}
	if _, err := c.Deploy(context.Background(), "api", "", "new", nil, true); err != nil {
		t.Fatalf("Deploy: %v\n%s", err, log.String())
	}
	if n := strings.Count(log.String(), "trying again (1 of 5)"); n != 2 {
		t.Errorf("%d reads tried again, want 2:\n%s", n, log.String())
	}
}

func TestDeployFailsFastAndExplains(t *testing.T) {
	one := 1
	f := &fakeKubectl{
		before: dep("old", 1, 1, 1, 1, 1, 1),
		states: []Deployment{dep("bad", 2, 2, 1, 2, 1, 1)},
		pods:   []Pod{pod("api-new-1", "bad", "CrashLoopBackOff", 2, &one)},
	}
	var log bytes.Buffer
	_, err := f.client(&log).Deploy(context.Background(), "api", "", "bad", nil, true)
	if err == nil || !strings.Contains(err.Error(), "CrashLoopBackOff") {
		t.Fatalf("err = %v", err)
	}
	out := log.String()
	if !strings.Contains(out, "Last logs of api-new-1") || !strings.Contains(out, "panic: config missing") {
		t.Errorf("crash logs missing:\n%s", out)
	}
}

func TestDeployCanaryScalesFirst(t *testing.T) {
	f := &fakeKubectl{before: dep("old", 1, 1, 0, 0, 0, 0), states: []Deployment{dep("new", 3, 3, 1, 1, 1, 1)}}
	one := 1
	if _, err := f.client(&bytes.Buffer{}).Deploy(context.Background(), "api", "", "new", &one, true); err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, c := range f.calls {
		if strings.HasPrefix(c, "scale") || strings.HasPrefix(c, "set") {
			order = append(order, strings.Fields(c)[0])
		}
	}
	if strings.Join(order, ",") != "scale,set" {
		t.Errorf("order = %v, want scale before set image", order)
	}
}

func TestCredentialsCommand(t *testing.T) {
	aks, err := CredentialsCommand(Cluster{Provider: "azure", Name: "c1", Group: "rg"}, "/tmp/kc")
	if err != nil || strings.Join(aks, " ") != "az aks get-credentials --resource-group rg --name c1 --file /tmp/kc --overwrite-existing" {
		t.Errorf("AKS: %v %v", aks, err)
	}
	eks, err := CredentialsCommand(Cluster{Provider: "aws", Name: "c2", Region: "eu-west-1"}, "/tmp/kc")
	if err != nil || strings.Join(eks, " ") != "aws eks update-kubeconfig --name c2 --kubeconfig /tmp/kc --region eu-west-1" {
		t.Errorf("EKS: %v %v", eks, err)
	}
	if _, err := CredentialsCommand(Cluster{Provider: "azure", Name: "c1"}, "x"); err == nil {
		t.Error("AKS without a resource group accepted")
	}
	if _, err := CredentialsCommand(Cluster{Provider: "gcp", Name: "c"}, "x"); err == nil {
		t.Error("unknown provider accepted")
	}
	if KubeloginCommand([]byte("users:\n- user:\n    exec:\n      command: kubelogin\n"), "/tmp/kc") == nil {
		t.Error("kubelogin kubeconfig not converted")
	}
	if KubeloginCommand([]byte("users:\n- user:\n    client-certificate-data: x\n"), "/tmp/kc") != nil {
		t.Error("certificate kubeconfig converted")
	}
}
