package align

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestAnchors(t *testing.T) {
	md := "# Project conventions\n\n## CI permissions\n```sh\n# not a heading\n```\n## What `bh run` does: a step's report\n## Checks\n## Checks\n"
	want := []string{"project-conventions", "ci-permissions", "what-bh-run-does-a-steps-report", "checks", "checks-1"}
	if got := anchors(md); !slices.Equal(got, want) {
		t.Errorf("anchors = %q, want %q", got, want)
	}
}

func TestCheckDecoding(t *testing.T) {
	for in, want := range map[string]string{
		`{"kind":"file","path":"README.md"}`:          "",
		`{"kind":"nope"}`:                             `unknown kind of check "nope"`,
		`{"kind":"file","path":"a","min":"v1.0.0"}`:   `unknown field "min"`,
		`{"kind":"file"}`:                             "needs path",
		`{"kind":"repository-setting","setting":"x"}`: "needs setting and equals",
		`{"kind":"branch-rules","branch":"master"}`:   "needs branch and require",
		`{"kind":"branch-rules","branch":"m","require":["deletion"],"merge-methods":["merge"]}`: "merge-methods needs pull_request",
		`{"kind":"workflows-match","matches":[]}`:                                               "needs matches",
		`{"kind":"workflows-match","matches":["("]}`:                                            "missing closing )",
		`{"kind":"workflow-version","env":"V","min":"0.2"}`:                                     "min as a version",
		`{"kind":"workflow-permissions"}`:                                                       "",
	} {
		var c Check
		err := json.Unmarshal([]byte(in), &c)
		if want == "" && err != nil {
			t.Errorf("%s: %v", in, err)
		}
		if want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: err = %v, want %q", in, err, want)
		}
	}
}
