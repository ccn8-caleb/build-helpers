package report

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
	records "github.com/ccn8-caleb/build-helpers/internal/report"
)

// These tests run bh report summary end to end on reports written with
// the same code bh run uses.

func write(t *testing.T, recs ...records.Record) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bh.json")
	if err := records.Append(path, recs...); err != nil {
		t.Fatal(err)
	}
	return path
}

var at = time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC)

func rec(name, dir, outcome string, ms int64) records.Record {
	return records.Record{Name: name, Dir: dir, Outcome: outcome, DurationMS: ms, Started: at, BhVersion: "0.1.19"}
}

func sample() []records.Record {
	test := rec("terraform test", "modules/aws/eks", records.Failed, 1400)
	test.ExitCode, test.Summary = 1, map[string]int{"passed": 2, "failed": 1}
	plan := rec("terraform plan", "envs/prod", records.Changes, 3100)
	plan.ExitCode, plan.Summary = 2, map[string]int{"add": 1, "change": 0, "destroy": 0}
	killed := rec("make | tee", ".", records.Failed, 30000)
	killed.ExitCode, killed.Signal = 143, "SIGTERM"
	missing := rec("tflint", ".", records.Error, 0)
	missing.ExitCode, missing.Error = 127, "tflint: not found on PATH"
	return []records.Record{rec("terraform init", "modules/aws/eks", records.OK, 900), test, plan, killed, missing}
}

func TestSummaryText(t *testing.T) {
	env := clitest.New(t)
	r := env.Run(Command(), "report", "summary", write(t, sample()...))
	env.Expect(r, 0)
	want := `STEP            DIR              OUTCOME  DURATION  DETAILS
terraform init  modules/aws/eks  ok       0.9s
terraform test  modules/aws/eks  FAILED   1.4s      exit 1; 2 passed, 1 failed
terraform plan  envs/prod        changes  3.1s      exit 2; 1 to add, 0 to change, 0 to destroy
make | tee      .                FAILED   30.0s     exit 143 (SIGTERM)
tflint          .                FAILED   0.0s      tflint: not found on PATH

5 commands: 1 ok, 1 with changes, 2 failed, 1 couldn't start; 35.4s in all
`
	if r.Stdout != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", r.Stdout, want)
	}
}

func TestSummaryMessages(t *testing.T) {
	failed := rec("./migrate.sh", ".", records.Failed, 4100)
	failed.ExitCode, failed.Messages = 7, []string{"step 2: backfill", "connection refused"}
	env := clitest.New(t)
	r := env.Run(Command(), "report", "summary", write(t, failed))
	env.Expect(r, 0)
	if !strings.Contains(r.Stdout, `exit 7; "step 2: backfill"; "connection refused"`) {
		t.Errorf("stdout:\n%s", r.Stdout)
	}
}

func TestSummaryMarkdown(t *testing.T) {
	env := clitest.New(t)
	// BH_REPORT names the report when no FILE is given.
	env.Set("BH_REPORT", write(t, sample()...))
	r := env.Run(Command(), "report", "summary", "--format", "markdown")
	env.Expect(r, 0)
	want := "### bh report: 3 of 5 commands failed\n\n" +
		"| | Step | Directory | Duration | Details |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| ✅ | terraform init | `modules/aws/eks` | 0.9s |  |\n" +
		"| ❌ | terraform test | `modules/aws/eks` | 1.4s | exit 1; 2 passed, 1 failed |\n" +
		"| 🟡 | terraform plan | `envs/prod` | 3.1s | exit 2; 1 to add, 0 to change, 0 to destroy |\n" +
		"| ❌ | make \\| tee | `.` | 30.0s | exit 143 (SIGTERM) |\n" +
		"| ❌ | tflint | `.` | 0.0s | tflint: not found on PATH |\n" +
		"\n5 commands: 1 ok, 1 with changes, 2 failed, 1 couldn't start; 35.4s in all\n"
	if r.Stdout != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", r.Stdout, want)
	}

	// Passing headings.
	r = env.Run(Command(), "report", "summary", "-o", "markdown", write(t, rec("a", ".", records.OK, 1), rec("b", ".", records.Changes, 1)))
	if !strings.HasPrefix(r.Stdout, "### bh report: all 2 commands passed\n") {
		t.Errorf("all passed: %q", r.Stdout)
	}
	r = env.Run(Command(), "report", "summary", "-o", "markdown", write(t, rec("a", ".", records.OK, 1)))
	if !strings.HasPrefix(r.Stdout, "### bh report: the command passed\n") || !strings.Contains(r.Stdout, "1 command: 1 ok;") {
		t.Errorf("one passed: %q", r.Stdout)
	}
}

// TestSummaryUnfinished: a command that bh didn't see the end of stands out,
// and so does one that ran out of memory.
func TestSummaryUnfinished(t *testing.T) {
	oom := rec("test", ".", records.Failed, 1000)
	oom.ExitCode, oom.Signal, oom.OutOfMemory = 137, "SIGKILL", true
	killed := rec("apply", ".", records.Unfinished, 0)
	killed.ExitCode = -1
	path := write(t, rec("init", ".", records.OK, 1000), oom, killed)
	env := clitest.New(t)
	r := env.Run(Command(), "report", "summary", path)
	env.Expect(r, 0)
	for _, want := range []string{"exit 137 (SIGKILL); out of memory\n", "UNFINISHED  ?", "the job was cancelled or killed",
		"3 commands: 1 ok, 1 failed, 1 didn't finish; 2.0s in all"} {
		if !strings.Contains(r.Stdout, want) {
			t.Errorf("no %q in:\n%s", want, r.Stdout)
		}
	}
	r = env.Run(Command(), "report", "summary", "-o", "markdown", path)
	env.Expect(r, 0)
	for _, want := range []string{"### bh report: 2 of 3 commands failed or didn't finish\n", "| ❌ | apply |"} {
		if !strings.Contains(r.Stdout, want) {
			t.Errorf("no %q in:\n%s", want, r.Stdout)
		}
	}
}

func TestSummaryJobs(t *testing.T) {
	a := rec("terraform test", ".", records.OK, 1000)
	a.CI = &records.CI{Platform: "github", Pipeline: "212", Job: "test"}
	b := rec("bh release deploy", ".", records.OK, 2000)
	b.CI = &records.CI{Platform: "github", Pipeline: "212", Job: "deploy"}
	env := clitest.New(t)

	// Records from more than one job get a Job column.
	r := env.Run(Command(), "report", "summary", write(t, a, b, rec("make", ".", records.OK, 10)))
	env.Expect(r, 0)
	want := `JOB          STEP               DIR  OUTCOME  DURATION  DETAILS
test #212    terraform test     .    ok       1.0s
deploy #212  bh release deploy  .    ok       2.0s
local        make               .    ok       0.0s

3 commands: 3 ok; 3.0s in all
`
	if r.Stdout != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", r.Stdout, want)
	}
	r = env.Run(Command(), "report", "summary", "-o", "markdown", write(t, a, b))
	if !strings.Contains(r.Stdout, "| | Job | Step |") || !strings.Contains(r.Stdout, "| ✅ | deploy #212 | bh release deploy |") {
		t.Errorf("markdown:\n%s", r.Stdout)
	}
	// One job: no column.
	r = env.Run(Command(), "report", "summary", write(t, a))
	if strings.Contains(r.Stdout, "JOB") {
		t.Errorf("one job has a Job column:\n%s", r.Stdout)
	}
}

func TestSummaryInput(t *testing.T) {
	env := clitest.New(t)
	data, err := os.ReadFile(write(t, rec("make", ".", records.OK, 10)))
	if err != nil {
		t.Fatal(err)
	}
	// - reads stdin.
	r := env.RunStdin(string(data), Command(), "report", "summary", "-")
	env.Expect(r, 0)
	if !strings.Contains(r.Stdout, "1 command: 1 ok; 0.0s in all") {
		t.Errorf("stdin:\n%s", r.Stdout)
	}

	// An empty report says so.
	empty := filepath.Join(env.Dir(), "empty.json")
	os.WriteFile(empty, nil, 0o644)
	r = env.Run(Command(), "report", "summary", empty)
	env.Expect(r, 0)
	if r.Stdout != "no commands recorded\n" {
		t.Errorf("empty: %q", r.Stdout)
	}
	r = env.Run(Command(), "report", "summary", "-o", "markdown", empty)
	if r.Stdout != "### bh report: no commands recorded\n" {
		t.Errorf("empty markdown: %q", r.Stdout)
	}

	// Missing, not a report, or no report named.
	notes := filepath.Join(env.Dir(), "notes.json")
	os.WriteFile(notes, []byte("notes"), 0o644)
	for _, tt := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"report", "summary", filepath.Join(env.Dir(), "missing.json")}, 1, "no such file"},
		{[]string{"report", "summary", notes}, 1, "isn't a bh report"},
		{[]string{"report", "summary"}, 2, "give a report FILE, or set BH_REPORT"},
		{[]string{"report", "summary", "-o", "html", empty}, 2, "--format must be text or markdown"},
	} {
		r := env.Run(Command(), tt.args...)
		env.Expect(r, tt.code)
		if !strings.Contains(r.Stderr, tt.want) {
			t.Errorf("%v: stderr lacks %q:\n%s", tt.args, tt.want, r.Stderr)
		}
	}
}
