package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/ci"
	"github.com/ccn8-caleb/build-helpers/internal/clitest"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
	"github.com/ccn8-caleb/build-helpers/internal/report"
	"github.com/ccn8-caleb/build-helpers/internal/steps"
)

// step runs one Step against the fakes in env and returns its result, the
// status lines and the report's records.
func step(t *testing.T, env *clitest.Env, echo bool, cmds ...Command) (Result, string, []report.Record) {
	t.Helper()
	var out bytes.Buffer
	before := execx.Stderr
	execx.Stderr = &out
	defer func() { execx.Stderr = before }()
	rep := filepath.Join(t.TempDir(), "bh.json")
	r := &Runner{Reporter: steps.Reporter{W: &out, Mode: steps.Quiet}, ReportFile: rep, Echo: echo, Warn: &out, Who: "bh test"}
	res := r.Step(context.Background(), "mod", ".", cmds...)
	var doc report.Document
	data, _ := os.ReadFile(rep)
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("report: %v\n%s", err, data)
	}
	return res, out.String(), doc.Records
}

func argv(s string) Command { return Command{Argv: strings.Fields(s)} }

func TestStep(t *testing.T) {
	env := clitest.New(t)
	env.On("terraform", clitest.Reply{Stdout: "Plan: 1 to add, 0 to change, 0 to destroy.\n", Exit: 2}, "plan")
	env.On("terraform", clitest.Reply{Stdout: "Initialized\n"}, "init")

	// Every command is recorded; the line has the last one's summary and
	// its pass code counts.
	res, out, recs := step(t, env, true, argv("terraform init -backend=false"), argv("terraform plan -detailed-exitcode"))
	if res.Outcome != report.Changes || res.ExitCode != 2 || !res.Passed() {
		t.Errorf("result: %+v", res)
	}
	if !strings.Contains(out, "==> mod: changes in ") || !strings.Contains(out, "(1 to add, 0 to change, 0 to destroy)") {
		t.Errorf("output:\n%s", out)
	}
	if len(recs) != 2 || recs[0].Name != "terraform init" || recs[1].Name != "terraform plan" || recs[0].RunID != recs[1].RunID ||
		recs[0].Outcome != report.OK || recs[1].Outcome != report.Changes || recs[1].Summary["add"] != 1 || recs[0].Summary != nil {
		t.Errorf("records: %+v", recs)
	}
}

func TestStepStopsAtFailure(t *testing.T) {
	env := clitest.New(t)
	env.On("terraform", clitest.Reply{Stdout: "Error: no provider\n", Exit: 2}, "init")
	env.On("terraform", clitest.Reply{}, "plan")

	// init's 2 is a failure, though 2 passes for the plan after it.
	res, out, recs := step(t, env, true, argv("terraform init"), argv("terraform plan -detailed-exitcode"))
	if res.Outcome != report.Failed || res.ExitCode != 2 || res.Passed() {
		t.Errorf("result: %+v", res)
	}
	if !strings.Contains(out, "==> mod: FAILED (exit 2) in ") || !strings.Contains(out, "    + terraform init\n    Error: no provider\n") {
		t.Errorf("output:\n%s", out)
	}
	if len(recs) != 1 || recs[0].Outcome != report.Failed {
		t.Errorf("records: %+v", recs)
	}
	env.MustNotCall("terraform", "plan")

	// A command that isn't there: an error record, 127.
	res, _, recs = step(t, env, false, argv("nosuchtool"))
	if res.Outcome != report.Error || res.ExitCode != 127 || recs[0].Error != "nosuchtool: not found on PATH" {
		t.Errorf("missing tool: %+v, %+v", res, recs)
	}
}

func TestStepEnv(t *testing.T) {
	env := clitest.New(t)
	env.On("terraform", clitest.Reply{Script: `echo "$TF_IN_AUTOMATION" > "$HOME/tfa"`})
	r := &Runner{Reporter: steps.Reporter{W: &bytes.Buffer{}, Mode: steps.Quiet}, Env: ci.Env{Platform: ci.GitHub, Job: "check"}}
	if res := r.Step(context.Background(), "x", ".", argv("terraform validate")); !res.Passed() {
		t.Fatalf("result: %+v", res)
	}
	if data, _ := os.ReadFile(filepath.Join(env.Dir(), "tfa")); string(data) != "1\n" {
		t.Errorf("TF_IN_AUTOMATION in CI: %q", data)
	}
	if r.ReportErr() != nil {
		t.Error(r.ReportErr())
	}
}

func TestTail(t *testing.T) {
	b := &tail{max: 4}
	b.Write([]byte("abc"))
	b.Write([]byte("defg"))
	if b.String() != "defg" {
		t.Errorf("tail = %q", b.String())
	}
}
