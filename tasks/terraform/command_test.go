package terraform

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
	"github.com/ccn8-caleb/build-helpers/internal/report"
)

// These tests run the bh terraform commands end to end against a fake
// terraform, which records the directory it was run in.

const recordDir = `printf '%s %s\n' "$1" "$(pwd)" >> "$HOME/dirs"`

func dirs(t *testing.T, env *clitest.Env) string {
	t.Helper()
	data, _ := os.ReadFile(filepath.Join(env.Dir(), "dirs"))
	return string(data)
}

func tree(t *testing.T, files ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, f := range files {
		path := filepath.Join(root, f)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestFmtCheck(t *testing.T) {
	root := tree(t, "main.tf")
	env := clitest.New(t)
	env.On("terraform", clitest.Reply{Script: recordDir})
	r := env.Run(Command(), "terraform", "fmt-check", root)
	env.Expect(r, 0)
	env.MustCall("terraform", "fmt -check -recursive -diff")
	if got := dirs(t, env); got != "fmt "+root+"\n" {
		t.Errorf("ran in %q", got)
	}
	if !regexp.MustCompile(`^==> ` + regexp.QuoteMeta(root) + `: ok in [0-9.]+s\n$`).MatchString(r.Stderr) {
		t.Errorf("passing stderr: %q", r.Stderr)
	}

	env = clitest.New(t)
	rep := filepath.Join(env.Dir(), "bh.json")
	env.On("terraform", clitest.Reply{Exit: 3, Stdout: "main.tf\n"})
	r = env.Run(Command(), "tf", "fmt-check", "--report", rep, root)
	env.Expect(r, 1)
	for _, want := range []string{
		"==> " + root + ": FAILED (exit 3) in ",
		"    + terraform fmt -check -recursive -diff\n    main.tf\n",
		"files need formatting; run: terraform fmt -recursive " + root + " (exit status 3)",
	} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
	data, _ := os.ReadFile(rep)
	var doc report.Document
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Records) != 1 || doc.Records[0].Name != "terraform fmt" || doc.Records[0].ExitCode != 3 ||
		strings.Join(doc.Records[0].Command, " ") != "terraform fmt -check -recursive -diff" {
		t.Errorf("records: %+v", doc.Records)
	}

	// No terraform: says so, rather than that files need formatting.
	env = clitest.New(t)
	r = env.Run(Command(), "tf", "fmt-check", root)
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "bh terraform fmt-check: terraform: not found on PATH") || strings.Contains(r.Stderr, "need formatting") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}

	// Formatted, but the record was lost.
	os.WriteFile(rep, []byte("notes"), 0o644)
	env = clitest.New(t)
	env.On("terraform", clitest.Reply{})
	env.Expect(env.Run(Command(), "tf", "fmt-check", "--report", rep, root), 1)
}

func TestValidateAll(t *testing.T) {
	root := tree(t, "main.tf", "modules/net/main.tf", "modules/empty/README.md", ".terraform/modules/x/main.tf")
	env := clitest.New(t)
	env.On("terraform", clitest.Reply{Script: recordDir})

	r := env.Run(Command(), "terraform", "validate-all", root)
	env.Expect(r, 0)
	want := "init " + root + "\nvalidate " + root + "\ninit " + root + "/modules/net\nvalidate " + root + "/modules/net\n"
	if got := dirs(t, env); got != want {
		t.Errorf("ran:\n%s\nwant:\n%s", got, want)
	}
	if !strings.Contains(r.Stderr, "all 2 directories valid") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

func TestValidateAllFailures(t *testing.T) {
	root := tree(t, "a/main.tf", "b/main.tf")
	env := clitest.New(t)
	// b fails to validate; a still gets checked, and both are reported.
	env.On("terraform", clitest.Reply{Script: `case "$(pwd)" in */b) exit 1 ;; esac`})
	r := env.Run(Command(), "terraform", "validate-all", root)
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "1 of 2 directories failed validation:\n  "+filepath.Join(root, "b")) {
		t.Errorf("stderr:\n%s", r.Stderr)
	}

	env.Expect(env.Run(Command(), "terraform", "validate-all", tree(t, "README.md")), 1)
	env.Expect(env.Run(Command(), "terraform", "validate-all", filepath.Join(root, "missing")), 1)
}

func TestValidateAllReport(t *testing.T) {
	root := tree(t, "a/main.tf", "b/main.tf", "c/main.tf")
	env := clitest.New(t)
	rep := filepath.Join(env.Dir(), "bh.json")
	env.Set("BH_REPORT", rep)
	// b can't init, c doesn't validate.
	env.On("terraform", clitest.Reply{Script: `
case "$1 $(pwd)" in
"init "*/b) echo "Error: Failed to query provider"; exit 1 ;;
"validate "*/c) echo "Error: Invalid reference"; exit 1 ;;
esac
echo "Success! The configuration is valid."`})

	r := env.Run(Command(), "tf", "validate-all", root)
	env.Expect(r, 1)
	a, b, c := filepath.Join(root, "a"), filepath.Join(root, "b"), filepath.Join(root, "c")
	for _, want := range []string{
		"==> " + a + ": ok in ",
		// A failure shows each command line, so which one failed.
		"==> " + b + ": FAILED (exit 1) in ",
		"    + terraform init -backend=false -input=false -no-color\n    Error: Failed to query provider\n",
		"==> " + c + ": FAILED (exit 1) in ",
		"    + terraform validate -no-color\n    Error: Invalid reference\n",
		"2 of 3 directories failed validation:\n  " + b + "\n  " + c + "\n",
	} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
	// b's validate never ran.
	if got := dirs(t, env); got != "" {
		t.Errorf("unexpected record of dirs: %q", got)
	}

	data, _ := os.ReadFile(rep)
	var doc report.Document
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, rec := range doc.Records {
		got = append(got, fmt.Sprintf("%s %s %s %d", filepath.Base(rec.Dir), rec.Name, rec.Outcome, rec.ExitCode))
		if rec.RunID != doc.Records[0].RunID {
			t.Errorf("run_id differs: %+v", rec)
		}
	}
	want := []string{
		"a terraform init ok 0", "a terraform validate ok 0",
		"b terraform init failed 1",
		"c terraform init ok 0", "c terraform validate failed 1",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("records:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if cmd := strings.Join(doc.Records[0].Command, " "); cmd != "terraform init -backend=false -input=false -no-color" {
		t.Errorf("command: %s", cmd)
	}

	// All valid, but the record couldn't be written: exit 1.
	os.WriteFile(rep, []byte("notes"), 0o644)
	env = clitest.New(t)
	env.On("terraform", clitest.Reply{})
	r = env.Run(Command(), "tf", "validate-all", "--report", rep, a)
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "bh terraform validate-all: report "+rep+" isn't a bh report") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

func TestTestAll(t *testing.T) {
	root := tree(t, "main.tf", "tests/root.tftest.hcl", "modules/net/main.tf", "modules/net/net.tftest.hcl", "modules/untested/main.tf")
	env := clitest.New(t)
	env.On("terraform", clitest.Reply{Script: recordDir})

	r := env.Run(Command(), "tf", "test-all", root)
	env.Expect(r, 0)
	want := "init " + root + "\ntest " + root + "\ninit " + root + "/modules/net\ntest " + root + "/modules/net\n"
	if got := dirs(t, env); got != want {
		t.Errorf("ran:\n%s\nwant:\n%s", got, want)
	}
	env.MustCall("terraform", "init -backend=false -input=false -no-color")
	env.MustCall("terraform", "test -no-color")
	if !strings.Contains(r.Stderr, "tests passed in all 2 directories") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

func TestTestAllFailures(t *testing.T) {
	root := tree(t, "a/main.tf", "a/tests/a.tftest.hcl", "b/main.tf", "b/tests/b.tftest.hcl", "c/main.tf", "c/c.tftest.hcl")
	env := clitest.New(t)
	// b's tests fail and c can't init; every directory still runs, and both
	// are reported.
	env.On("terraform", clitest.Reply{Script: `case "$1 $(pwd)" in "test "*/b|"init "*/c) exit 1 ;; esac`})
	r := env.Run(Command(), "terraform", "test-all", root)
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "tests failed in 2 of 3 directories:\n  "+filepath.Join(root, "b")+"\n  "+filepath.Join(root, "c")) {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	if _, ok := env.Called("terraform", "test -no-color"); !ok {
		t.Error("terraform test never ran")
	}

	// No tests at all fails instead of passing.
	r = env.Run(Command(), "terraform", "test-all", tree(t, "main.tf"))
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "no Terraform tests") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	env.Expect(env.Run(Command(), "terraform", "test-all", filepath.Join(root, "missing")), 1)
	env.Expect(env.Run(Command(), "terraform", "test-all", "a", "b"), 2)
}

func TestTestAllReport(t *testing.T) {
	root := tree(t, "a/main.tf", "a/tests/a.tftest.hcl", "b/main.tf", "b/tests/b.tftest.hcl")
	env := clitest.New(t)
	rep := filepath.Join(env.Dir(), "bh.json")
	env.Set("BH_REPORT", rep)
	env.On("terraform", clitest.Reply{Script: `case "$(pwd)" in */b) echo "Failure! 1 passed, 1 failed."; exit 1 ;; esac
echo "Success! 2 passed, 0 failed."`}, "test")
	env.On("terraform", clitest.Reply{})

	r := env.Run(Command(), "tf", "test-all", root)
	env.Expect(r, 1)
	// A failure shows terraform's counts too.
	if !strings.Contains(r.Stderr, ": FAILED (exit 1) in ") || !strings.Contains(r.Stderr, " (1 passed, 1 failed)\n") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	data, _ := os.ReadFile(rep)
	var doc report.Document
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, rec := range doc.Records {
		got = append(got, fmt.Sprintf("%s %s %s %v", filepath.Base(rec.Dir), rec.Name, rec.Outcome, rec.Summary))
		if rec.RunID != doc.Records[0].RunID {
			t.Errorf("run_id differs: %+v", rec)
		}
	}
	want := []string{
		"a terraform init ok map[]", "a terraform test ok map[failed:0 passed:2]",
		"b terraform init ok map[]", "b terraform test failed map[failed:1 passed:1]",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("records:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestTestAllOutput(t *testing.T) {
	root := tree(t, "a/main.tf", "a/tests/a.tftest.hcl", "b/main.tf", "b/tests/b.tftest.hcl")
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	fake := func(env *clitest.Env) {
		env.On("terraform", clitest.Reply{Script: `case "$(pwd)" in */b) echo "Error: Test assertion failed"; exit 1 ;; esac`, Stdout: "Success! 2 passed, 0 failed.\n"}, "test")
		env.On("terraform", clitest.Reply{Stdout: "Terraform has been successfully initialized!\n"})
	}

	// Quiet (the default): a line for a, b's whole output.
	env := clitest.New(t)
	fake(env)
	r := env.Run(Command(), "tf", "test-all", root)
	env.Expect(r, 1)
	for _, want := range []string{
		": ok in ",
		" (2 passed, 0 failed)\n",
		"==> " + b + ": FAILED (exit 1) in ",
		"    + terraform init -backend=false -input=false -no-color\n    Terraform has been successfully initialized!\n    + terraform test -no-color\n    Error: Test assertion failed\n",
	} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("quiet stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
	if strings.Count(r.Stderr, "successfully initialized") != 1 {
		t.Errorf("quiet stderr shows a passing directory's output:\n%s", r.Stderr)
	}

	// -v: everything, as it happens.
	env = clitest.New(t)
	fake(env)
	r = env.Run(Command(), "tf", "test-all", "-v", root)
	if strings.Count(r.Stderr, "successfully initialized") != 2 || !strings.Contains(r.Stderr, "==> "+a+"\n") {
		t.Errorf("verbose stderr:\n%s", r.Stderr)
	}

	// GitHub Actions: a's output in a collapsed group.
	env = clitest.New(t)
	env.Set("GITHUB_ACTIONS", "true")
	fake(env)
	r = env.Run(Command(), "tf", "test-all", root)
	if !strings.Contains(r.Stderr, "::group::"+a+": ok in ") || !strings.Contains(r.Stderr, "(2 passed, 0 failed)\n+ terraform init") ||
		!strings.Contains(r.Stderr, "::endgroup::\n==> "+b+": FAILED") {
		t.Errorf("GitHub Actions stderr:\n%s", r.Stderr)
	}
}

const destroyPlan = `{"format_version":"1.2","resource_changes":[
	{"address":"aws_s3_bucket.logs","change":{"actions":["delete"]}},
	{"address":"aws_instance.web","change":{"actions":["create"]}}]}`

func TestPlanSummary(t *testing.T) {
	env := clitest.New(t)
	env.On("terraform", clitest.Reply{Stdout: destroyPlan, Script: recordDir}, "show -json tfplan")
	infra := t.TempDir()

	r := env.Run(Command(), "terraform", "plan-summary", "--plan", "tfplan", "-C", infra)
	env.Expect(r, 0)
	if r.Stdout != "Plan: 1 to add, 0 to change, 0 to replace, 1 to destroy\n  +   aws_instance.web\n  -   aws_s3_bucket.logs\n" {
		t.Errorf("stdout = %q", r.Stdout)
	}
	if got := dirs(t, env); got != "show "+infra+"\n" {
		t.Errorf("terraform show ran in %q", got)
	}

	r = env.RunStdin(destroyPlan, Command(), "terraform", "plan-summary", "--json", "-", "-o", "markdown", "--deny-destroy")
	env.Expect(r, 1)
	if !strings.Contains(r.Stdout, "> [!WARNING]") || !strings.Contains(r.Stderr, "plan destroys 1 resource(s)") {
		t.Errorf("stdout:\n%s\nstderr:\n%s", r.Stdout, r.Stderr)
	}

	file := filepath.Join(env.Dir(), "plan.json")
	os.WriteFile(file, []byte(`{"format_version":"1.2"}`), 0o644)
	r = env.Run(Command(), "terraform", "plan-summary", "--json", file, "--deny-destroy")
	env.Expect(r, 0)
	if r.Stdout != "No changes.\n" {
		t.Errorf("stdout = %q", r.Stdout)
	}
}

func TestPlanSummaryErrors(t *testing.T) {
	env := clitest.New(t)
	env.On("terraform", clitest.Reply{Exit: 1, Stderr: "no such plan\n"})
	for _, tt := range []struct {
		args []string
		code int
	}{
		{[]string{"--plan", "tfplan"}, 1},
		{[]string{"--json", filepath.Join(env.Dir(), "missing.json")}, 1},
		{[]string{}, 2},
		{[]string{"--plan", "a", "--json", "b"}, 2},
		{[]string{"--json", "-", "-o", "html"}, 2},
	} {
		if r := env.Run(Command(), append([]string{"terraform", "plan-summary"}, tt.args...)...); r.Code != tt.code {
			t.Errorf("%q: exit %d, want %d\n%s", tt.args, r.Code, tt.code, r.Stderr)
		}
	}
	if r := env.RunStdin("{}", Command(), "terraform", "plan-summary", "--json", "-"); r.Code != 1 {
		t.Errorf("non-plan JSON: exit %d, want 1", r.Code)
	}
}

func TestCoverage(t *testing.T) {
	root := files(t,
		"modules/net/main.tf="+variablesTF,
		"modules/net/tests/net.tftest.hcl=run \"bad\" {\n  expect_failures = [var.name, var.size]\n}\nrun \"long\" {\n  expect_failures = [var.name]\n}\n",
		"envs/dev/main.tf=module \"net\" {\n  source = \"../../modules/net\"\n}\n",
	)
	env := clitest.New(t)

	// Every gap is reported, then the command fails.
	r := env.Run(Command(), "tf", "coverage", filepath.Join(root, "modules"), filepath.Join(root, "envs"))
	env.Expect(r, 1)
	for _, want := range []string{
		"==> " + filepath.Join(root, "modules/net") + ": ok (2 runs, 3 of 3 validation rules)\n",
		"==> " + filepath.Join(root, "envs/dev") + ": FAILED (0 runs)\n    no tests: add tests/*.tftest.hcl\n",
		"coverage: 1 of 2 directories tested, 3 of 3 validation rules tested\n",
		"1 gap in coverage",
	} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}

	env.Expect(env.Run(Command(), "tf", "coverage", filepath.Join(root, "modules")), 0)

	r = env.Run(Command(), "tf", "coverage", filepath.Join(root, "modules/net/tests"))
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "no Terraform directories") {
		t.Errorf("no directories: %s", r.Stderr)
	}
	env.Expect(env.Run(Command(), "tf", "coverage", filepath.Join(root, "missing")), 1)

	bad := files(t, "main.tf=variable {")
	env.Expect(env.Run(Command(), "tf", "coverage", bad), 1)
}
