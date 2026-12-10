package runner

import (
	"reflect"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/ci"
	"github.com/ccn8-caleb/build-helpers/internal/report"
	"github.com/ccn8-caleb/build-helpers/internal/version"
)

func TestSummaries(t *testing.T) {
	for _, tt := range []struct {
		argv, out string
		want      map[string]int
	}{
		{"terraform test", "Success! 3 passed, 0 failed.", map[string]int{"passed": 3, "failed": 0}},
		{"tofu test", "Failure! 1 passed, 2 failed, 1 skipped.", map[string]int{"passed": 1, "failed": 2, "skipped": 1}},
		{"terraform test", "\x1b[31mFailure!\x1b[0m\x1b[0m 0 passed, 1 failed.", map[string]int{"passed": 0, "failed": 1}},
		{"terraform -chdir=infra plan -out tf.plan", "Plan: 1 to add, 2 to change, 0 to destroy.", map[string]int{"add": 1, "change": 2, "destroy": 0}},
		{"terraform plan", "\nNo changes. Your infrastructure matches the configuration.", map[string]int{"add": 0, "change": 0, "destroy": 0}},
		{"terraform plan", "Error: Invalid reference", nil},
		{"terraform apply tf.plan", "Apply complete! Resources: 2 added, 0 changed, 1 destroyed.", map[string]int{"added": 2, "changed": 0, "destroyed": 1}},
		{"terraform destroy -auto-approve", "Destroy complete! Resources: 2 destroyed.", map[string]int{"destroyed": 2}},
		// The last summary line counts; one that doesn't parse gives none.
		{"terraform test", "Success! 1 passed, 0 failed.\nSuccess! 4 passed, 0 failed.", map[string]int{"passed": 4, "failed": 0}},
		{"terraform test", "Success! many passed.", nil},
		{"terraform validate", "Success! The configuration is valid.", nil},
		{"kubectl apply -f x.yaml", "Plan: 1 to add, 0 to change, 0 to destroy.", nil},
	} {
		got := Summaries(strings.Fields(tt.argv))(tt.out)
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("Summaries(%s)(%q) = %v, want %v", tt.argv, tt.out, got, tt.want)
		}
	}
}

func TestFormatSummary(t *testing.T) {
	for _, tt := range []struct {
		counts map[string]int
		want   string
	}{
		{nil, ""},
		{map[string]int{"failed": 1, "passed": 2}, "2 passed, 1 failed"},
		{map[string]int{"destroy": 0, "add": 1, "change": 2}, "1 to add, 2 to change, 0 to destroy"},
		{map[string]int{"zebras": 1, "added": 3, "apples": 2}, "3 added, 2 apples, 1 zebras"},
	} {
		if got := FormatSummary(tt.counts); got != tt.want {
			t.Errorf("FormatSummary(%v) = %q, want %q", tt.counts, got, tt.want)
		}
	}
}

func TestPassCodes(t *testing.T) {
	changes := map[int]string{2: report.Changes}
	for argv, want := range map[string]map[int]string{
		"terraform plan -detailed-exitcode":                      changes,
		"tofu -chdir=infra plan -out=tf.plan -detailed-exitcode": changes,
		"terraform plan":                     nil,
		"terraform apply -detailed-exitcode": nil,
		"kubectl diff -detailed-exitcode":    nil,
	} {
		if got := PassCodes(strings.Fields(argv)); !reflect.DeepEqual(got, want) {
			t.Errorf("PassCodes(%s) = %v, want %v", argv, got, want)
		}
	}
}

func TestBuildID(t *testing.T) {
	for _, tt := range []struct {
		b    version.BuildInfo
		want string
	}{
		{version.BuildInfo{Revision: "1043b47c2a1e9f00aa11bb22cc33dd44ee55ff66"}, "1043b47c2a1e"},
		{version.BuildInfo{Revision: "1043b47c2a1e9f00", Modified: true}, "1043b47c2a1e-modified"},
		{version.BuildInfo{Revision: "1043b47"}, "1043b47"},
		{version.BuildInfo{Release: "v0.1.18"}, "v0.1.18"},
		{version.BuildInfo{}, ""},
	} {
		if got := buildID(tt.b); got != tt.want {
			t.Errorf("buildID(%+v) = %q, want %q", tt.b, got, tt.want)
		}
	}
}

func TestAutomationEnv(t *testing.T) {
	gh := ci.Env{Platform: ci.GitHub}
	unset := func(string) (string, bool) { return "", false }
	if got := AutomationEnv([]string{"terraform", "plan"}, ci.Env{Platform: ci.Local}, unset); got != nil {
		t.Errorf("local: %v", got)
	}
	if got := AutomationEnv([]string{"/opt/bin/tofu", "plan"}, gh, unset); !reflect.DeepEqual(got, []string{"TF_IN_AUTOMATION=1", "TF_INPUT=0"}) {
		t.Errorf("tofu in CI: %v", got)
	}
	if got := AutomationEnv([]string{"kubectl", "get", "pods"}, gh, unset); got != nil {
		t.Errorf("kubectl: %v", got)
	}
}
