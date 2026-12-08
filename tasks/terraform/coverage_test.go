package terraform

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// files writes name=content pairs under a new temporary directory.
func files(t *testing.T, pairs ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, p := range pairs {
		name, content, _ := strings.Cut(p, "=")
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const variablesTF = `
variable "name" {
  type = string
  validation {
    condition     = length(var.name) > 0
    error_message = "Name it."
  }
  validation {
    condition     = length(var.name) < 32
    error_message = "Too long."
  }
}

variable "size" {
  type = number
  validation {
    condition     = var.size > 0
    error_message = "Positive."
  }
}

variable "free" { type = string }

resource "null_resource" "x" {}
`

func TestMeasureCoverage(t *testing.T) {
	root := files(t,
		"variables.tf="+variablesTF,
		// One run names var.name twice: it counts once.
		"tests/inputs.tftest.hcl="+`
run "defaults" {
  command = plan
}
run "empty_name" {
  command         = plan
  variables { name = "" }
  expect_failures = [var.name, var.name, null_resource.x]
}`,
		// Test files directly in the directory count too.
		"main.tftest.hcl="+`
run "long_name" {
  expect_failures = [var.name]
}
run "not_a_list" {
  expect_failures = var.size
}`,
	)
	got, err := MeasureCoverage(root)
	if err != nil {
		t.Fatal(err)
	}
	want := Coverage{Dir: root, TestFiles: 2, Runs: 4, Validations: []Validation{
		{Variable: "name", Rules: 2, Runs: 2},
		{Variable: "size", Rules: 1, Runs: 0},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("MeasureCoverage =\n%+v\nwant\n%+v", got, want)
	}
	if rules, tested := got.Rules(); rules != 3 || tested != 2 {
		t.Errorf("Rules() = %d, %d", rules, tested)
	}
	if gaps := got.Gaps(); !reflect.DeepEqual(gaps, []string{"var.size: 1 validation rule, 0 runs expecting it to fail"}) {
		t.Errorf("Gaps() = %q", gaps)
	}

	// More runs than rules still counts each rule once.
	if v := (Validation{Rules: 1, Runs: 3}); v.Tested() != 1 {
		t.Errorf("Tested() = %d", v.Tested())
	}
}

func TestMeasureCoverageNoTests(t *testing.T) {
	root := files(t, "main.tf=resource \"null_resource\" \"x\" {}\n")
	got, err := MeasureCoverage(root)
	if err != nil {
		t.Fatal(err)
	}
	if got.Tested() || !reflect.DeepEqual(got.Gaps(), []string{"no tests: add tests/*.tftest.hcl"}) {
		t.Errorf("untested directory: %+v, gaps %q", got, got.Gaps())
	}
}

func TestMeasureCoverageParseErrors(t *testing.T) {
	for _, bad := range []string{"main.tf=variable {", "tests/x.tftest.hcl=run \"a\" {"} {
		root := files(t, "main.tf=", bad)
		if _, err := MeasureCoverage(root); err == nil || !strings.Contains(err.Error(), root) {
			t.Errorf("%s: err = %v, want one naming the file", bad, err)
		}
	}
}

func TestReportCoverage(t *testing.T) {
	var w bytes.Buffer
	got := ReportCoverage(&w, []Coverage{
		{Dir: "a", TestFiles: 1, Runs: 1},
		{Dir: "b", TestFiles: 1, Runs: 3, Validations: []Validation{{Variable: "n", Rules: 2, Runs: 2}}},
		{Dir: "c", Validations: []Validation{{Variable: "n", Rules: 1}}},
	})
	want := "==> a: ok (1 run)\n" +
		"==> b: ok (3 runs, 2 of 2 validation rules)\n" +
		"==> c: FAILED (0 runs, 0 of 1 validation rules)\n" +
		"    no tests: add tests/*.tftest.hcl\n" +
		"    var.n: 1 validation rule, 0 runs expecting it to fail\n" +
		"coverage: 2 of 3 directories tested, 2 of 3 validation rules tested\n"
	if w.String() != want {
		t.Errorf("report:\n%s\nwant:\n%s", w.String(), want)
	}
	if got != (CoverageTotals{Dirs: 3, TestedDirs: 2, Rules: 3, TestedRules: 2, Gaps: 2}) {
		t.Errorf("totals = %+v", got)
	}
}
