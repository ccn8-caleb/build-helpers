package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

// TestStepKeepsAllOutput: a command that writes to stdout and stderr at the
// same time loses none of it, whether it's captured or streamed, and
// captured output is in the order it was written.
func TestStepKeepsAllOutput(t *testing.T) {
	const n = 3000
	env := clitest.New(t)
	env.On("busy", clitest.Reply{Script: fmt.Sprintf(
		`f() { i=0; while [ $i -lt %d ]; do echo "$1 $i."; i=$((i+1)); done; }; f out & f err >&2; wait; exit 1`, n)})
	env.On("turns", clitest.Reply{Script: `i=0; while [ $i -lt 300 ]; do echo "out $i."; echo "err $i." >&2; i=$((i+1)); done; exit 1`})
	complete := func(what, out string, streams ...string) {
		t.Helper()
		lost := 0
		for _, s := range streams {
			for i := range n {
				if strings.Count(out, fmt.Sprintf("%s %d.\n", s, i)) != 1 {
					lost++
				}
			}
		}
		if lost > 0 {
			t.Errorf("%s: %d of %d lines are lost or broken", what, lost, n*len(streams))
		}
	}

	_, out, _ := step(t, env, false, argv("busy"))
	complete("captured", out, "out", "err")

	_, out, _ = step(t, env, false, argv("turns"))
	var want strings.Builder
	for i := range 300 {
		fmt.Fprintf(&want, "    out %d.\n    err %d.\n", i, i)
	}
	if !strings.HasSuffix(out, want.String()) {
		t.Error("captured output isn't in the order it was written")
	}

	var stdout, stderr bytes.Buffer
	oldOut, oldErr := execx.Stdout, execx.Stderr
	execx.Stdout, execx.Stderr = &stdout, &stderr
	defer func() { execx.Stdout, execx.Stderr = oldOut, oldErr }()
	r := &Runner{Reporter: steps.Reporter{W: &bytes.Buffer{}, Mode: steps.Verbose}}
	r.Step(context.Background(), "x", ".", argv("busy"))
	complete("streamed stdout", stdout.String(), "out")
	complete("streamed stderr", stderr.String(), "err")
	kept := &tail{max: 1 << 20}
	if err := r.exec(context.Background(), ".", []string{"busy"}, kept, newFinder(nil)); err == nil {
		t.Error("busy passed")
	}
	complete("kept for the summary", kept.String(), "out", "err")
}
