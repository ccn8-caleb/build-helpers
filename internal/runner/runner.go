// Package runner runs commands the way `bh run` does (decision 004): a
// step of one or more commands is one status line with its duration, and
// each command that runs is one report record. `bh run` and the bh
// terraform commands that work through many directories are built on it.
//
// What bh knows about particular tools comes from [tools.For]:
// [AutomationEnv] is the environment bh adds for them in CI, and
// [PassCodes] are the exit codes other than 0 that pass.
package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/ccn8-caleb/build-helpers/internal/ci"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
	"github.com/ccn8-caleb/build-helpers/internal/report"
	"github.com/ccn8-caleb/build-helpers/internal/steps"
	"github.com/ccn8-caleb/build-helpers/internal/tools"
	"github.com/ccn8-caleb/build-helpers/internal/version"
)

// Runner runs the steps of one bh command. Their records share a run ID
// and go to one report.
type Runner struct {
	// Reporter prints the status lines.
	Reporter steps.Reporter
	// Env is the CI context, for the records and [AutomationEnv].
	Env ci.Env
	// Stdin is the commands' stdin: bh's own (os.Stdin outside tests), so
	// a command on a terminal can prompt.
	Stdin io.Reader
	// ReportFile, when set, gets a record of every command, added as each
	// one ends.
	ReportFile string
	// Echo prints each command line before it runs ("+ terraform init
	// -backend=false"), as execx does: in a step of several commands, it
	// shows which one failed.
	Echo bool
	// Warn is where a failure to write the report is printed, after Who:
	// the bh command, such as "bh run".
	Warn io.Writer
	Who  string

	runID     string
	reportErr error
}

// Command is one command of a step.
type Command struct {
	// Name is the record's name; "" means [report.Name] of Argv.
	Name string
	Argv []string
}

// Result is how a step went: the outcome (report.OK, Changes, Failed or
// Error) and exit code of the last command that ran, and with Error, why
// it couldn't start.
type Result struct {
	Outcome  string
	ExitCode int
	Error    string
}

// Passed reports whether the step passed: every command exited 0 or with
// one of its [PassCodes].
func (r Result) Passed() bool { return r.Outcome == report.OK || r.Outcome == report.Changes }

// Step runs cmds in dir one after another as one step called name: one
// status line, with the last command's summary. It stops at the first
// command that doesn't pass, records every command that ran, and returns
// the last one's result. Steps run one at a time, as [steps.Reporter]
// needs.
func (r *Runner) Step(ctx context.Context, name, dir string, cmds ...Command) Result {
	if r.runID == "" {
		r.runID = newRunID()
	}
	var last report.Record
	// RunTimed reads pass after the step, so it gets the codes of the
	// command that ran last: an earlier one's failure never passes as a
	// later one's "changes".
	pass := map[int]string{}
	summary := func(string) string { return tools.FormatSummary(last.Summary) }
	failedReport := false
	r.Reporter.RunTimed(name, pass, summary, func() error {
		var err error
		for i, c := range cmds {
			if i == len(cmds)-1 {
				for code, word := range PassCodes(c.Argv) {
					pass[code] = word
				}
			}
			last, err = r.command(ctx, dir, c)
			if r.ReportFile != "" && r.reportErr == nil {
				r.reportErr = report.Append(r.ReportFile, last)
				failedReport = r.reportErr != nil
			}
			if last.Outcome != report.OK && last.Outcome != report.Changes {
				return err
			}
		}
		return err
	})
	if failedReport {
		// After the step's line, which says how the command went.
		fmt.Fprintf(r.Warn, "%s: %v\n", r.Who, r.reportErr)
	}
	return Result{Outcome: last.Outcome, ExitCode: last.ExitCode, Error: last.Error}
}

// ReportErr is the first error writing the report, or nil. A command that
// passed but whose record was lost should still fail the bh command.
func (r *Runner) ReportErr() error { return r.reportErr }

// command runs one command in dir and returns its record and its error.
func (r *Runner) command(ctx context.Context, dir string, c Command) (report.Record, error) {
	argv := c.Argv
	words, omitted := report.CommandWords(argv)
	name := c.Name
	if name == "" {
		name = report.Name(argv)
	}
	rec := report.Record{
		Name: name, RunID: r.runID, Command: words, OmittedArgs: omitted, Dir: dir,
		Started: time.Now().UTC().Truncate(time.Second), BhVersion: version.Version,
		BhBuild: buildID(version.Build()), CI: report.CIOf(r.Env),
	}
	if r.Echo {
		fmt.Fprintf(execx.Stderr, "+ %s %s\n", argv[0], strings.Join(argv[1:], " "))
	}
	start := time.Now()
	out := &tail{max: 64 << 10}
	err := r.exec(ctx, dir, argv, out)
	rec.DurationMS = time.Since(start).Milliseconds()
	rec.Summary = tools.Summary(argv, out.String())

	res := steps.Result{Err: err}
	var serr *startError
	switch {
	case err == nil:
		rec.Outcome = report.OK
	case errors.As(err, &serr):
		rec.Outcome, rec.ExitCode, rec.Error = report.Error, 127, serr.Error()
	default:
		rec.ExitCode = res.ExitCode()
		if _, ok := PassCodes(argv)[rec.ExitCode]; ok {
			rec.Outcome = report.Changes
		} else {
			rec.Outcome, rec.Signal = report.Failed, res.Signal()
		}
	}
	return rec, err
}

// exec runs argv in dir with the automation environment, its output going
// to execx's writers and to out.
func (r *Runner) exec(ctx context.Context, dir string, argv []string, out io.Writer) error {
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return &startError{fmt.Errorf("%s: not found on PATH", argv[0])}
	}
	c := exec.CommandContext(ctx, path, argv[1:]...)
	c.Args[0] = argv[0]
	c.Dir = dir
	c.Env = append(os.Environ(), AutomationEnv(argv, r.Env, os.LookupEnv)...)
	c.Stdin = r.Stdin
	c.Stdout, c.Stderr = io.MultiWriter(execx.Stdout, out), io.MultiWriter(execx.Stderr, out)
	if err := c.Start(); err != nil {
		return &startError{err}
	}
	return c.Wait()
}

// tail keeps the last max bytes written to it: enough for a tool's
// summary line, however long its output.
type tail struct {
	buf []byte
	max int
}

// Write adds p, dropping the oldest bytes over max. It never fails, so it
// can't break the tool's own output next to it.
func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - t.max; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	return len(p), nil
}

// String is what the tail holds.
func (t *tail) String() string { return string(t.buf) }
