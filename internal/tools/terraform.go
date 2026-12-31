package tools

import (
	"regexp"
	"slices"
	"strings"
)

// terraform is terraform, and tofu, which works the same.
var terraform = Tool{
	LongFlags: true, Subcommand: true,
	Nested: set("state", "workspace", "providers", "metadata"),
	Safe: set("-chdir", "-filter", "-target", "-replace", "-var-file", "-out", "-test-directory", "-parallelism",
		"-backend", "-input", "-lock"),
	// TF_IN_AUTOMATION drops the "next steps" hints written for people.
	// TF_INPUT=0 makes a missing variable fail instead of waiting for an
	// answer nobody gives.
	CIEnv:       []string{"TF_IN_AUTOMATION=1", "TF_INPUT=0"},
	ChangesCode: planChangesCode,
	Summaries: map[string]func(string) map[string]int{
		"test":    lastMatch(testLine),
		"plan":    planSummary,
		"apply":   lastMatch(applyLine),
		"destroy": lastMatch(applyLine),
	},
}

// planChangesCode is 2 for `plan -detailed-exitcode`, which exits 1 for
// errors and 2 when the plan has changes.
func planChangesCode(argv []string) int {
	if subcommand(argv) == "plan" &&
		(slices.Contains(argv, "-detailed-exitcode") || slices.Contains(argv, "--detailed-exitcode")) {
		return 2
	}
	return 0
}

// terraform's summary lines, each capturing its counts.
var (
	// testLine is terraform test's: "Success! 3 passed, 0 failed."
	testLine = regexp.MustCompile(`(?m)^\s*(?:Success|Failure)! (.+?)\.?\s*$`)
	// planLine is terraform plan's: "Plan: 1 to add, 0 to change, 2 to
	// destroy."
	planLine = regexp.MustCompile(`(?m)^\s*Plan: (.+?)\.?\s*$`)
	// applyLine is terraform apply's, and destroy's: "Apply complete!
	// Resources: 1 added, 0 changed, 0 destroyed."
	applyLine = regexp.MustCompile(`(?m)^\s*(?:Apply|Destroy) complete! Resources: (.+?)\.?\s*$`)
)

// planSummary reads terraform plan's counts, which are zeros when it says
// there are no changes.
func planSummary(out string) map[string]int {
	if m := lastMatch(planLine)(out); m != nil {
		return m
	}
	if strings.Contains(out, "No changes.") {
		return map[string]int{"add": 0, "change": 0, "destroy": 0}
	}
	return nil
}
