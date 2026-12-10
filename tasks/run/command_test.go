package run

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/ci"
	"github.com/ccn8-caleb/build-helpers/internal/clitest"
	"github.com/ccn8-caleb/build-helpers/internal/report"
)

// These tests run bh run end to end against fake tools. The fakes' Script
// records what the command saw (its directory and environment) in files
// under the test's HOME.

func readReport(t *testing.T, path string) []report.Record {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc report.Document
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("report: %v\n%s", err, data)
	}
	return doc.Records
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, _ := os.ReadFile(path)
	return string(data)
}

func dirs(t *testing.T, names ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, n := range names {
		path := filepath.Join(root, n)
		var err error
		if strings.HasSuffix(n, "/") {
			err = os.MkdirAll(path, 0o755)
		} else {
			err = os.WriteFile(path, nil, 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestRun(t *testing.T) {
	work := dirs(t, "infra/")
	env := clitest.New(t)
	rep := filepath.Join(env.Dir(), "reports", "bh.json")
	env.On("terraform", clitest.Reply{
		Script: `pwd > "$HOME/pwd"; echo "${TF_IN_AUTOMATION-unset}" > "$HOME/tfa"`,
		Stdout: "\x1b[32mSuccess!\x1b[0m 2 passed, 0 failed.\n",
	})

	// The command gets its arguments and stdin unchanged, and runs where
	// -C says; on a terminal its output streams.
	r := env.RunStdin("yes\n", Command(), "run", "--report", rep, "-C", filepath.Join(work, "infra"), "--",
		"terraform", "test", "-filter=tests/a.tftest.hcl", "-verbose")
	env.Expect(r, 0)
	call := env.MustCall("terraform", "test -filter=tests/a.tftest.hcl -verbose")
	if call.Stdin != "yes\n" {
		t.Errorf("stdin: %q", call.Stdin)
	}
	if got := strings.TrimSpace(read(t, filepath.Join(env.Dir(), "pwd"))); got != filepath.Join(work, "infra") {
		t.Errorf("ran in %s", got)
	}
	// Outside CI bh adds nothing to the environment.
	if got := read(t, filepath.Join(env.Dir(), "tfa")); got != "unset\n" {
		t.Errorf("TF_IN_AUTOMATION outside CI: %q", got)
	}
	for _, want := range []string{"==> terraform test\n", "Success!", "==> terraform test: ok in ", " (2 passed, 0 failed)\n"} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}

	recs := readReport(t, rep)
	if len(recs) != 1 {
		t.Fatalf("records: %+v", recs)
	}
	got := recs[0]
	if got.Name != "terraform test" || strings.Join(got.Command, " ") != "terraform test -filter -verbose" ||
		got.OmittedArgs != 1 || got.Dir != filepath.Join(work, "infra") || got.Outcome != report.OK ||
		got.ExitCode != 0 || got.CI != nil || got.BhVersion == "" || got.Started.IsZero() ||
		!reflect.DeepEqual(got.Summary, map[string]int{"passed": 2, "failed": 0}) {
		t.Errorf("record: %+v", got)
	}
}

func TestRunExitCode(t *testing.T) {
	env := clitest.New(t)
	rep := filepath.Join(env.Dir(), "bh.json")
	env.Set("BH_REPORT", rep)
	env.On("kubectl", clitest.Reply{Stderr: "error: timed out\n", Exit: 3})

	// bh exits with the command's own code, and --name names the step.
	r := env.Run(Command(), "run", "--name", "rollout", "--", "kubectl", "rollout", "status", "deploy/api", "-n", "prod")
	env.Expect(r, 3)
	if !strings.Contains(r.Stderr, "==> rollout: FAILED (exit 3) in ") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	recs := readReport(t, rep)
	if len(recs) != 1 || recs[0].Name != "rollout" || recs[0].Outcome != report.Failed || recs[0].ExitCode != 3 ||
		strings.Join(recs[0].Command, " ") != "kubectl rollout status deploy/api -n" || recs[0].OmittedArgs != 1 {
		t.Errorf("records: %+v", recs)
	}

	// A command that isn't there: 127, as from a shell, and an error record.
	r = env.Run(Command(), "run", "--", "nosuchtool", "--version")
	env.Expect(r, 127)
	if !strings.Contains(r.Stderr, "nosuchtool: not found on PATH") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	recs = readReport(t, rep)
	if len(recs) != 2 || recs[1].Outcome != report.Error || recs[1].ExitCode != 127 || recs[1].Error != "nosuchtool: not found on PATH" {
		t.Errorf("records: %+v", recs)
	}
}

func TestRunEach(t *testing.T) {
	root := dirs(t, "mods/a/", "mods/b/", "mods/c/", "mods/notes.md", "other/")
	env := clitest.New(t)
	for k, v := range map[string]string{
		"GITHUB_ACTIONS": "true", "GITHUB_JOB": "check", "GITHUB_RUN_NUMBER": "212", "GITHUB_SHA": "abc123",
		"GITHUB_REF_NAME": "development", "TF_INPUT": "1",
	} {
		env.Set(k, v)
	}
	rep := filepath.Join(env.Dir(), "bh.json")
	env.On("terraform", clitest.Reply{Script: `
env | grep '^TF_' | sort > "$HOME/env-$(basename "$(pwd)")"
case "$(pwd)" in */b) echo "Failure! 1 passed, 1 failed."; exit 1 ;; esac
echo "Success! 2 passed, 0 failed."`})

	// Every directory runs, even after b fails; repeats run once.
	r := env.Run(Command(), "run", "--report", rep, "-C", root, "--each", "mods/*", "--each", "mods/a", "--", "terraform", "test")
	env.Expect(r, 1)
	a, b, c := filepath.Join(root, "mods/a"), filepath.Join(root, "mods/b"), filepath.Join(root, "mods/c")
	for _, want := range []string{
		"::group::" + a + ": terraform test: ok in ",
		"==> " + b + ": terraform test: FAILED (exit 1) in ",
		" (1 passed, 1 failed)\n    Failure! 1 passed, 1 failed.\n",
		"::group::" + c + ": terraform test: ok in ",
		"terraform test failed in 1 of 3 directories:\n  " + b + "\n",
	} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
	// In CI bh adds the automation variables that aren't already set.
	if got := read(t, filepath.Join(env.Dir(), "env-a")); got != "TF_INPUT=1\nTF_IN_AUTOMATION=1\n" {
		t.Errorf("environment in CI:\n%s", got)
	}

	recs := readReport(t, rep)
	if len(recs) != 3 {
		t.Fatalf("records: %+v", recs)
	}
	for i, want := range []struct {
		dir     string
		outcome string
		failed  int
	}{{a, report.OK, 0}, {b, report.Failed, 1}, {c, report.OK, 0}} {
		got := recs[i]
		if got.Dir != want.dir || got.Outcome != want.outcome || got.Summary["failed"] != want.failed ||
			got.CI == nil || got.CI.Platform != ci.GitHub || got.CI.Job != "check" || got.CI.Commit != "abc123" {
			t.Errorf("record %d: %+v (ci %+v)", i, got, got.CI)
		}
	}

	// All passing: one closing line, exit 0. Quiet keeps output out.
	env.On("make", clitest.Reply{Stdout: "built\n"})
	r = env.Run(Command(), "run", "-q", "-C", root, "--each", "mods/[ac]", "--", "make")
	env.Expect(r, 0)
	if strings.Contains(r.Stderr, "built") || !strings.Contains(r.Stderr, "==> make: ok in all 2 directories\n") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}

	// No directory matches: a check that ran nowhere hasn't passed.
	r = env.Run(Command(), "run", "-C", root, "--each", "nothing/*", "--", "make")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "no directories match --each nothing/*") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	env.Expect(env.Run(Command(), "run", "--each", "[", "--", "make"), 2)
}

func TestRunReportError(t *testing.T) {
	env := clitest.New(t)
	notes := filepath.Join(env.Dir(), "notes.json")
	os.WriteFile(notes, []byte("my notes"), 0o644)
	env.On("make", clitest.Reply{})

	// The command passed but its record was lost: bh says so and fails.
	r := env.Run(Command(), "run", "--report", notes, "--", "make")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "isn't a bh report") || read(t, notes) != "my notes" {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	root := dirs(t, "a/")
	env.Expect(env.Run(Command(), "run", "--report", notes, "-C", root, "--each", "*", "--", "make"), 1)
}

func TestRunUsage(t *testing.T) {
	env := clitest.New(t)
	for _, args := range [][]string{
		{"run", "terraform", "test"},
		{"run", "--"},
		{"run", "-q", "-v", "--", "make"},
	} {
		r := env.Run(Command(), args...)
		env.Expect(r, 2)
	}
	r := env.Run(Command(), "run", "terraform", "test")
	if !strings.Contains(r.Stderr, "put the command after --") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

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
