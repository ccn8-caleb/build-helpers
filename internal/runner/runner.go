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
	"slices"
	"strconv"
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
	// Vars are extra variables for the commands, as NAME=value. They win
	// over bh's own environment and [AutomationEnv].
	Vars []string
	// Withhold throws the commands' output away, passed or failed, because
	// it may hold secrets. bh only looks for Messages in it, so there's no
	// summary. It also takes away the variables in githubFiles.
	Withhold bool
	// Messages are what to look for in the output that's withheld. When a
	// command fails, the ones that were in it are shown and recorded, or that
	// there were none, unless this is nil. None of them may give a secret away.
	Messages []string
	// Grace is how long a command that was told to stop may write nothing
	// before it's ended; 0 means [DefaultGrace].
	Grace time.Duration
	// Echo prints each command line before it runs ("+ terraform init
	// -backend=false"), as execx does: in a step of several commands, it
	// shows which one failed.
	Echo bool
	// Warn is where a failure to write the report is printed, after Who:
	// the bh command, such as "bh run".
	Warn io.Writer
	Who  string

	runID     string
	step      string // the name of the one that's running
	reportErr error
}

// memoryKills counts the programs killed for lack of memory. Tests replace it.
var memoryKills = execx.MemoryKills

// DefaultGrace is how long a command may be silent while it stops. It's
// longer than the 10 seconds between terraform's messages while it waits for a
// change to finish.
const DefaultGrace = time.Minute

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
	r.step = name
	rep := r.Reporter
	if r.Withhold {
		rep.LiveAfter, rep.LiveSize = 0, 0 // there's nothing to show
	}
	var last report.Record
	// RunTimed reads pass after the step, so it gets the codes of the
	// command that ran last: an earlier one's failure never passes as a
	// later one's "changes".
	pass := map[int]string{}
	summary := func(string) string { return tools.FormatSummary(last.Summary) }
	reported := r.reportErr
	rep.RunTimed(name, pass, summary, func() error {
		var err error
		for i, c := range cmds {
			if i == len(cmds)-1 {
				for code, word := range PassCodes(c.Argv) {
					pass[code] = word
				}
			}
			last, err = r.command(ctx, dir, c)
			r.add(last)
			if last.Outcome != report.OK && last.Outcome != report.Changes {
				return err
			}
		}
		return err
	})
	if last.OutOfMemory {
		fmt.Fprintln(r.Reporter.W, "    the job ran out of memory: the system killed a program while this ran")
	}
	if r.Withhold && r.Messages != nil && last.Outcome == report.Failed {
		fmt.Fprintf(r.Reporter.W, "    its output had %s\n", had(last.Messages))
	}
	r.warnLost(reported)
	return Result{Outcome: last.Outcome, ExitCode: last.ExitCode, Error: last.Error}
}

// had lists the messages that were found, for people.
func had(messages []string) string {
	if len(messages) == 0 {
		return "none of the known messages"
	}
	quoted := make([]string, len(messages))
	for i, m := range messages {
		quoted[i] = strconv.Quote(m)
	}
	return strings.Join(quoted, ", ")
}

// Work runs work as one step called name: something bh does itself, with
// the help of the command argv, whose output it reads instead of showing.
// work fills in what it has to say in the record, such as a Summary for the
// status line. An error that isn't argv's exit code is in the record too,
// so it mustn't hold a secret; one that wraps [exec.ErrNotFound] means argv
// isn't installed.
func (r *Runner) Work(name, dir string, argv []string, work func(*report.Record) error) Result {
	rec := r.record(name, dir, argv)
	r.addStarted(rec)
	rep := r.Reporter
	rep.LiveAfter, rep.LiveSize = 0, 0 // argv's output isn't to be shown
	summary := func(string) string { return tools.FormatSummary(rec.Summary) }
	reported := r.reportErr
	start := time.Now()
	rep.RunTimed(name, nil, summary, func() error {
		err := work(&rec)
		rec.DurationMS = time.Since(start).Milliseconds()
		res := steps.Result{Err: err}
		var exit *exec.ExitError
		switch {
		case err == nil:
			rec.Outcome = report.OK
		case errors.Is(err, exec.ErrNotFound):
			rec.Outcome, rec.ExitCode, rec.Error = report.Error, 127, err.Error()
		default:
			rec.Outcome, rec.ExitCode, rec.Signal = report.Failed, res.ExitCode(), res.Signal()
			if !errors.As(err, &exit) {
				rec.Error = err.Error()
			}
		}
		r.add(rec)
		return err
	})
	r.warnLost(reported)
	return Result{Outcome: rec.Outcome, ExitCode: rec.ExitCode, Error: rec.Error}
}

// addStarted writes that a command has started, so that the report says so if
// bh is killed before the command ends. add puts the finished record in its
// place.
func (r *Runner) addStarted(rec report.Record) {
	rec.Outcome, rec.ExitCode = report.Unfinished, -1
	r.add(rec)
}

// add writes a record to the report, if there is one. After a first failure
// it stops trying.
func (r *Runner) add(rec report.Record) {
	if r.ReportFile != "" && r.reportErr == nil {
		r.reportErr = report.Append(r.ReportFile, rec)
	}
}

// warnLost says that the report couldn't be written, if that happened in the
// step that just ended: before is the error there was when it started. It
// comes after the step's line, which says how the command went.
func (r *Runner) warnLost(before error) {
	if r.reportErr != nil && before == nil {
		fmt.Fprintf(r.Warn, "%s: %v\n", r.Who, r.reportErr)
	}
}

// ReportErr is the first error writing the report, or nil. A command that
// passed but whose record was lost should still fail the bh command.
func (r *Runner) ReportErr() error { return r.reportErr }

// record starts a record of argv, called name, that runs in dir now.
func (r *Runner) record(name, dir string, argv []string) report.Record {
	if r.runID == "" {
		r.runID = newRunID()
	}
	words, omitted := report.CommandWords(argv)
	return report.Record{
		Name: name, RunID: r.runID, Command: words, OmittedArgs: omitted, Dir: dir,
		Started: time.Now().UTC().Truncate(time.Second), BhVersion: version.Version,
		BhBuild: buildID(version.Build()), CI: report.CIOf(r.Env),
	}
}

// command runs one command in dir and returns its record and its error.
func (r *Runner) command(ctx context.Context, dir string, c Command) (report.Record, error) {
	argv := c.Argv
	name := c.Name
	if name == "" {
		name = report.Name(argv)
	}
	rec := r.record(name, dir, argv)
	r.addStarted(rec)
	if r.Echo {
		fmt.Fprintf(execx.Stderr, "+ %s %s\n", argv[0], strings.Join(argv[1:], " "))
	}
	start := time.Now()
	out, find := &tail{max: 64 << 10}, newFinder(r.Messages)
	kills, counted := memoryKills()
	err := r.exec(ctx, dir, argv, out, find)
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
			rec.Messages = find.found
			after, _ := memoryKills()
			rec.OutOfMemory = counted && after > kills
		}
	}
	return rec, err
}

// exec runs argv in dir with the automation environment and [Runner.Vars],
// its output going to execx's writers and to out, or with [Runner.Withhold]
// nowhere, or only through find when there are messages to look for. When ctx
// ends, the command is told to stop and gets the time to do that safely
// ([execx.StartWrapped]). Its output is then shown as it comes, since whoever
// stopped bh may not wait for the end.
func (r *Runner) exec(ctx context.Context, dir string, argv []string, out io.Writer, find *finder) error {
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return &startError{fmt.Errorf("%s: not found on PATH", argv[0])}
	}
	c := exec.Command(path, argv[1:]...)
	c.Args[0] = argv[0]
	c.Dir = dir
	c.Env = append(os.Environ(), AutomationEnv(argv, r.Env, os.LookupEnv)...)
	c.Env = append(c.Env, r.Vars...)
	c.Stdin = r.Stdin
	c.Stdout, c.Stderr = execx.Tee(out)
	if r.Withhold {
		c.Stdout, c.Stderr = nil, nil // thrown away
		if len(r.Messages) > 0 {
			c.Stdout, c.Stderr = find.stream(), find.stream()
		}
		c.Env = slices.DeleteFunc(c.Env, func(kv string) bool {
			name, _, _ := strings.Cut(kv, "=")
			return slices.Contains(githubFiles, name)
		})
	}
	if err := ctx.Err(); err != nil {
		return &startError{context.Cause(ctx)}
	}
	grace := r.Grace
	if grace == 0 {
		grace = DefaultGrace
	}
	wait, err := execx.StartWrapped(ctx, c, execx.Stopping{
		Grace: grace,
		Wait:  r.signalWait(),
		Told: func() {
			r.Reporter.ShowNow(fmt.Sprintf("%s: told to stop (%v), and given time to do it safely", r.step, r.why(ctx)))
		},
		Ended: func() {
			r.Reporter.ShowNow(fmt.Sprintf("%s: wrote nothing for %v after it was told to stop, so bh ends it", r.step, grace))
		},
	})
	if err != nil {
		return &startError{err}
	}
	return wait()
}

// gitlabWait is how long to hold back a SIGTERM in a GitLab job. GitLab ends
// the job before that (about 12 seconds after bh gets the signal, with runner
// 19.7), so it's only for a signal that came from something else.
const gitlabWait = 15 * time.Second

// signalWait is [execx.Stopping.Wait] here. When a job in a container is
// cancelled, GitLab's runner sends SIGTERM to each of its processes, the
// innermost first. By the time bh gets it, the command has had one, and a
// second would make terraform quit without saving its state.
func (r *Runner) signalWait() time.Duration {
	if r.Env.Platform == ci.GitLab && os.Getenv("CI_DISPOSABLE_ENVIRONMENT") == "true" {
		return gitlabWait
	}
	return 0
}

// why says what stopped bh, for a status line. In CI, a signal is how a
// job is cancelled, also at its time limit.
func (r *Runner) why(ctx context.Context) string {
	cause := context.Cause(ctx)
	var sig execx.Signalled
	if r.Env.Platform != ci.Local && (errors.As(cause, &sig) || errors.Is(cause, execx.ShellGone{})) {
		return "the job was cancelled or timed out; " + cause.Error()
	}
	return cause.Error()
}

// githubFiles are the variables with the files through which a step shows
// something in GitHub Actions: on the run's page, or in the log of the steps
// that follow. A command whose output is withheld doesn't get them, so using
// one fails instead of showing a secret.
var githubFiles = []string{"GITHUB_STEP_SUMMARY", "GITHUB_OUTPUT", "GITHUB_ENV", "GITHUB_STATE"}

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
