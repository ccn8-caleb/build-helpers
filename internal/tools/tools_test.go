package tools

import (
	"reflect"
	"strings"
	"testing"
)

func TestSummary(t *testing.T) {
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
		got := Summary(strings.Fields(tt.argv), tt.out)
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("Summary(%s, %q) = %v, want %v", tt.argv, tt.out, got, tt.want)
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

func TestFor(t *testing.T) {
	if !For([]string{"/opt/bin/tofu", "plan"}).Subcommand {
		t.Error("tofu isn't known by its path")
	}
	for _, argv := range [][]string{nil, {"make", "build"}} {
		if !reflect.DeepEqual(For(argv), Tool{}) {
			t.Errorf("For(%q) isn't the zero Tool", argv)
		}
	}
}

func TestToolArguments(t *testing.T) {
	terraform, kubectl := For([]string{"terraform"}), For([]string{"kubectl"})
	for _, tt := range []struct {
		name string
		got  bool
		want bool
	}{
		{"terraform -chdir is a name", terraform.FlagName("-chdir"), true},
		{"kubectl -pS3cret may hold a value", kubectl.FlagName("-pS3cret"), false},
		{"kubectl -n is a name", kubectl.FlagName("-n"), true},
		{"kubectl --namespace is a name", kubectl.FlagName("--namespace"), true},
		{"terraform plan", terraform.TakesWord(nil), true},
		{"terraform plan FILE", terraform.TakesWord([]string{"plan"}), false},
		{"terraform state list", terraform.TakesWord([]string{"state"}), true},
		{"terraform state show ADDRESS", terraform.TakesWord([]string{"state", "show"}), false},
		{"kubectl rollout status", kubectl.TakesWord([]string{"rollout"}), true},
	} {
		if tt.got != tt.want {
			t.Errorf("%s: got %v, want %v", tt.name, tt.got, tt.want)
		}
	}
}
