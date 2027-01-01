package runner

import (
	"reflect"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/ci"
	"github.com/ccn8-caleb/build-helpers/internal/report"
	"github.com/ccn8-caleb/build-helpers/internal/version"
)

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
