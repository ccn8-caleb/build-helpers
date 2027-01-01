package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// TestUnfinishedRecord: the report has a command from when it starts, and
// only once when it has ended.
func TestUnfinishedRecord(t *testing.T) {
	env := clitest.New(t)
	rep := filepath.Join(env.Dir(), "bh.json")
	seen := filepath.Join(env.Dir(), "seen.json")
	env.On("apply", clitest.Reply{Script: "cat " + rep + " > " + seen})
	env.On("init", clitest.Reply{})
	r := &Runner{Reporter: steps.Reporter{W: &bytes.Buffer{}, Mode: steps.Quiet}, ReportFile: rep}
	r.Step(context.Background(), "a", ".", argv("init"), argv("apply"))
	records := func(path string) []report.Record {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := report.Parse(path, data)
		if err != nil {
			t.Fatal(err)
		}
		return doc.Records
	}
	if got := records(seen); len(got) != 2 || got[0].Outcome != report.OK || got[1].Outcome != report.Unfinished || got[1].ExitCode != -1 || got[1].Name != "apply" {
		t.Errorf("while it ran: %+v", got)
	}
	if got := records(rep); len(got) != 2 || got[1].Outcome != report.OK || got[1].ExitCode != 0 {
		t.Errorf("afterwards: %+v", got)
	}
}

// TestOutOfMemory: a failure says so when the system killed something while
// the command ran, and a pass doesn't.
func TestOutOfMemory(t *testing.T) {
	defer func(f func() (int, bool)) { memoryKills = f }(memoryKills)
	env := clitest.New(t)
	for _, c := range []struct {
		name  string
		exit  int
		kills []int
		ok    bool
		want  bool
	}{
		{"killed", 9, []int{1, 2}, true, true},
		{"earlier kills", 9, []int{1, 1}, true, false},
		{"passed", 0, []int{1, 2}, true, false},
		{"not counted", 9, []int{0, 0}, false, false},
	} {
		n := -1
		memoryKills = func() (int, bool) { n++; return c.kills[min(n, 1)], c.ok }
		env.On("apply", clitest.Reply{Exit: c.exit}, c.name)
		_, out, recs := step(t, env, false, Command{Argv: []string{"apply", c.name}})
		if got := strings.Contains(out, "    the job ran out of memory: "); got != c.want || recs[0].OutOfMemory != c.want {
			t.Errorf("%s: said %v, recorded %v\n%s", c.name, got, recs[0].OutOfMemory, out)
		}
	}
}

// TestSignalWait: only in a GitLab job in a container is the command
// signalled by someone else too.
func TestSignalWait(t *testing.T) {
	for _, c := range []struct {
		platform, disposable string
		want                 time.Duration
	}{{ci.GitLab, "true", gitlabWait}, {ci.GitLab, "", 0}, {ci.GitHub, "true", 0}, {ci.Local, "", 0}} {
		t.Setenv("CI_DISPOSABLE_ENVIRONMENT", c.disposable)
		if got := (&Runner{Env: ci.Env{Platform: c.platform}}).signalWait(); got != c.want {
			t.Errorf("%s, %q: %v, want %v", c.platform, c.disposable, got, c.want)
		}
	}
}
