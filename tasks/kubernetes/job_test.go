package kubernetes

import (
	"strings"
	"testing"
)

func TestJobProgress(t *testing.T) {
	for _, tt := range []struct {
		name, json string
		want       State
		summary    string
	}{
		{"running", `{"status":{"active":1}}`, InProgress, "1 active, 0/1 succeeded, 0 failed"},
		{"complete", `{"status":{"succeeded":1,"conditions":[{"type":"Complete","status":"True"}]}}`, Completed, "0 active, 1/1 succeeded, 0 failed"},
		{"success criteria met", `{"spec":{"completions":2},"status":{"succeeded":2,"conditions":[{"type":"SuccessCriteriaMet","status":"True"}]}}`, Completed, "2/2 succeeded"},
		{"failed", `{"status":{"failed":4,"conditions":[{"type":"Failed","status":"True","reason":"BackoffLimitExceeded","message":"Job has reached the specified backoff limit"}]}}`, Failed, "BackoffLimitExceeded: Job has reached the specified backoff limit (0 active, 0/1 succeeded, 4 failed)"},
		{"failure target", `{"status":{"active":1,"conditions":[{"type":"FailureTarget","status":"True","reason":"DeadlineExceeded"}]}}`, Failed, "DeadlineExceeded ("},
		{"condition not true", `{"status":{"active":1,"conditions":[{"type":"Failed","status":"False"}]}}`, InProgress, "1 active"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			j, err := SingleJob([]byte(`{"kind":"Job","metadata":{"name":"x"},` + tt.json[1:]))
			if err != nil {
				t.Fatal(err)
			}
			got, summary := JobProgress(j)
			if got != tt.want || !strings.Contains(summary, tt.summary) {
				t.Errorf("JobProgress = %v, %q; want %v, containing %q", got, summary, tt.want, tt.summary)
			}
		})
	}
}

func TestSingleJob(t *testing.T) {
	for _, tt := range []struct {
		name, json, wantErr string
	}{
		{"object", `{"kind":"Job","metadata":{"name":"smoke","namespace":"app"}}`, ""},
		{"generateName", `{"kind":"Job","metadata":{"generateName":"smoke-"}}`, ""},
		{"list of one", `{"kind":"List","items":[{"kind":"Job","metadata":{"name":"smoke"}}]}`, ""},
		{"list of two", `{"kind":"List","items":[{"kind":"Job"},{"kind":"Job"}]}`, "holds 2 objects"},
		{"not a job", `{"kind":"Deployment","metadata":{"name":"api"}}`, "holds a Deployment"},
		{"no name", `{"kind":"Job","metadata":{}}`, "neither metadata.name"},
		{"not json", `nope`, "invalid character"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			j, err := SingleJob([]byte(tt.json))
			if tt.wantErr == "" {
				if err != nil || j.Kind != "Job" {
					t.Errorf("SingleJob = %+v, %v", j, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestExitSummary(t *testing.T) {
	var p Pod
	cs := ContainerStatus{Name: "check"}
	cs.State.Terminated = &struct {
		ExitCode int    `json:"exitCode"`
		Reason   string `json:"reason"`
	}{1, "Error"}
	p.Status.ContainerStatuses = []ContainerStatus{cs}
	if got := exitSummary(p); got != " (container check: exit code 1, Error)" {
		t.Errorf("exitSummary = %q", got)
	}
	if got := exitSummary(Pod{}); got != "" {
		t.Errorf("exitSummary of a pod with no exits = %q", got)
	}
}

func TestStarted(t *testing.T) {
	pull := pod("a", "img", "ImagePullBackOff", 0, nil)
	if started(pull) {
		t.Error("a pod stuck pulling its image counts as started")
	}
	one := 1
	if !started(pod("b", "img", "CrashLoopBackOff", 2, &one)) {
		t.Error("a crash-looping pod has run, so it has logs")
	}
	if !started(pod("c", "img", "", 0, nil)) {
		t.Error("a running pod counts as started")
	}
	if started(Pod{}) {
		t.Error("a pod with no container statuses counts as started")
	}
}
