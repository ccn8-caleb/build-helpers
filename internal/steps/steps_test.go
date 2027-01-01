package steps

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ccn8-caleb/build-helpers/internal/ci"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

// tool writes as an execx call would: to execx's writers.
func tool(out string, err error) func() error {
	return func() error {
		fmt.Fprint(execx.Stderr, out)
		return err
	}
}

func run(mode Mode, name, out string, err error, summary func(string) string) (string, error) {
	var w bytes.Buffer
	got := Reporter{W: &w, Mode: mode}.Run(name, summary, tool(out, err))
	return w.String(), got
}

func exitErr(t *testing.T) error {
	t.Helper()
	err := exec.Command("sh", "-c", "exit 1").Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("no exit error: %v", err)
	}
	return err
}

func TestQuiet(t *testing.T) {
	passed := LastLine("Success!", func(l string) string { return "3 passed" })
	got, err := run(Quiet, "mod/a", "+ terraform test\nSuccess! 3 passed, 0 failed.\n", nil, passed)
	if err != nil || got != "==> mod/a: ok (3 passed)\n" {
		t.Errorf("passing step: %q, %v", got, err)
	}

	got, err = run(Quiet, "mod/b", "+ terraform test\nError: Test assertion failed", exitErr(t), passed)
	want := "==> mod/b: FAILED\n    + terraform test\n    Error: Test assertion failed\n"
	if err == nil || got != want {
		t.Errorf("failing step:\n%q\nwant\n%q (err %v)", got, want, err)
	}

	// A failure that isn't the tool's own exit: the error is shown too.
	got, _ = run(Quiet, "mod/c", "", errors.New("terraform not found on PATH"), nil)
	if got != "==> mod/c: FAILED\n    terraform not found on PATH\n" {
		t.Errorf("missing tool: %q", got)
	}

	// The capture ends with the step.
	before := execx.Stderr
	run(Quiet, "mod/d", "x", nil, nil)
	if execx.Stderr != before {
		t.Error("execx.Stderr not restored after the step")
	}
}

func TestVerbose(t *testing.T) {
	var w, streamed bytes.Buffer
	old := execx.Stderr
	execx.Stderr = &streamed
	defer func() { execx.Stderr = old }()
	err := Reporter{W: &w, Mode: Verbose}.Run("mod/a", nil, tool("all of it\n", nil))
	if err != nil || w.String() != "==> mod/a\n" || streamed.String() != "all of it\n" {
		t.Errorf("verbose: %q, streamed %q, %v", w.String(), streamed.String(), err)
	}
}

func TestGitHub(t *testing.T) {
	got, _ := run(GitHub, "mod/a", "init\ntest", nil, nil)
	if got != "::group::mod/a: ok\ninit\ntest\n::endgroup::\n" {
		t.Errorf("passing step: %q", got)
	}
	// A failure is shown in the open, as in Quiet.
	got, _ = run(GitHub, "mod/b", "boom\n", exitErr(t), nil)
	if got != "==> mod/b: FAILED\n    boom\n" {
		t.Errorf("failing step: %q", got)
	}
}

func TestModeFor(t *testing.T) {
	gh := ci.Env{Platform: ci.GitHub}
	for _, tt := range []struct {
		verbose bool
		env     ci.Env
		want    Mode
	}{
		{false, ci.Env{}, Quiet},
		{false, ci.Env{Platform: ci.GitLab}, Quiet},
		{false, gh, GitHub},
		{true, gh, Verbose},
		{true, ci.Env{}, Verbose},
	} {
		if got := ModeFor(tt.verbose, tt.env); got != tt.want {
			t.Errorf("ModeFor(%v, %q) = %v, want %v", tt.verbose, tt.env.Platform, got, tt.want)
		}
	}
}

func TestLastLine(t *testing.T) {
	f := LastLine("Summary:", strings.ToUpper)
	if got := f("Summary: old\nx\n  Summary: new\n"); got != "SUMMARY: NEW" {
		t.Errorf("LastLine = %q", got)
	}
	if got := f("nothing here"); got != "" {
		t.Errorf("LastLine with no match = %q", got)
	}
}

// timed runs RunTimed and returns its output with the duration replaced
// by "T", so the lines can be compared exactly.
func timed(mode Mode, name, out string, err error, summary func(string) string) (string, Result) {
	var w bytes.Buffer
	res := Reporter{W: &w, Mode: mode}.RunTimed(name, nil, summary, tool(out, err))
	return durations.ReplaceAllString(w.String(), " in T"), res
}

var durations = regexp.MustCompile(` in [0-9.ms]+`)

func TestRunTimed(t *testing.T) {
	count := func(out string) string {
		if strings.Contains(out, "Success!") {
			return "3 passed"
		}
		return ""
	}
	got, res := timed(Quiet, "terraform test", "Success! 3 passed\n", nil, count)
	if got != "==> terraform test: ok in T (3 passed)\n" || res.ExitCode() != 0 || res.Output != "Success! 3 passed\n" {
		t.Errorf("passing step: %q, %+v", got, res)
	}

	// A failure shows the exit code, the summary and the output.
	got, res = timed(Quiet, "plan", "Success! but\nError: boom\n", exitErr(t), count)
	if got != "==> plan: FAILED (exit 1) in T (3 passed)\n    Success! but\n    Error: boom\n" || res.ExitCode() != 1 {
		t.Errorf("failing step: %q, exit %d", got, res.ExitCode())
	}

	// An error that isn't the command's exit: no code, and the message.
	got, res = timed(Quiet, "x", "", errors.New("x: not found on PATH"), nil)
	if got != "==> x: FAILED in T\n    x: not found on PATH\n" || res.ExitCode() != 1 {
		t.Errorf("start failure: %q, exit %d", got, res.ExitCode())
	}

	// An exit code the caller counts as passing gets its own word.
	var w bytes.Buffer
	planErr := exec.Command("sh", "-c", "exit 2").Run()
	res = Reporter{W: &w, Mode: Quiet}.RunTimed("plan", map[int]string{2: "changes"}, nil, tool("", planErr))
	if got := durations.ReplaceAllString(w.String(), " in T"); got != "==> plan: changes in T\n" || !res.Passed() || res.ExitCode() != 2 || res.Status != "changes" {
		t.Errorf("pass code: %q, %+v", got, res)
	}
	w.Reset()
	res = Reporter{W: &w, Mode: Quiet}.RunTimed("plan", map[int]string{2: "changes"}, nil, tool("", exitErr(t)))
	if res.Passed() || res.Status != Failed {
		t.Errorf("exit 1 with pass codes: %+v", res)
	}

	// A signal: the exit code a shell reports, and the signal's name.
	killed := exec.Command("sh", "-c", "kill -TERM $$").Run()
	got, res = timed(Quiet, "make", "", killed, nil)
	if got != "==> make: FAILED (exit 143, SIGTERM) in T\n" || res.ExitCode() != 143 || res.Signal() != "SIGTERM" {
		t.Errorf("signal: %q, exit %d, %q", got, res.ExitCode(), res.Signal())
	}
	if (Result{Err: exitErr(t)}).Signal() != "" || (Result{}).Signal() != "" || (Result{Err: errors.New("x")}).Signal() != "" {
		t.Error("Signal without one")
	}
	killed = exec.Command("sh", "-c", "kill -USR1 $$").Run()
	if sig := (Result{Err: killed}).Signal(); sig != "signal 10" && sig != "signal 30" {
		t.Errorf("unnamed signal: %q", sig)
	}

	// Verbose streams the output between a header and the result line,
	// and still keeps it for the summary.
	var streamed bytes.Buffer
	before := execx.Stderr
	execx.Stderr = &streamed
	got, res = timed(Verbose, "test", "Success!\n", nil, count)
	execx.Stderr = before
	if got != "==> test\n==> test: ok in T (3 passed)\n" || streamed.String() != "Success!\n" || res.Output != "Success!\n" {
		t.Errorf("verbose: %q, streamed %q", got, streamed.String())
	}
	execx.Stderr = &streamed
	got, _ = timed(Verbose, "test", "boom\n", exitErr(t), nil)
	execx.Stderr = before
	if got != "==> test\n==> test: FAILED (exit 1) in T\n" {
		t.Errorf("verbose failure repeats the output: %q", got)
	}

	// GitHub folds a passing run's output into a group.
	got, _ = timed(GitHub, "test", "a\nb", nil, nil)
	if got != "::group::test: ok in T\na\nb\n::endgroup::\n" {
		t.Errorf("github: %q", got)
	}
}

func TestTailBuffer(t *testing.T) {
	b := &tailBuffer{max: 4}
	b.Write([]byte("abc"))
	b.Write([]byte("defg"))
	if b.String() != "defg" {
		t.Errorf("tail = %q", b.String())
	}
}

func TestFormatDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		40 * time.Millisecond:   "0.0s",
		4200 * time.Millisecond: "4.2s",
		59 * time.Second:        "59.0s",
		125 * time.Second:       "2m05s",
		61 * time.Minute:        "61m00s",
	} {
		if got := FormatDuration(d); got != want {
			t.Errorf("FormatDuration(%v) = %q, want %q", d, got, want)
		}
	}
}

// safeBuffer is a buffer that a step's timer may write to as well.
type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestLive: a step's output is shown before it ends, once it takes long or
// writes a lot, and then not again.
func TestLive(t *testing.T) {
	const live = "==> apply: still running, so here is its output as it comes\n"
	durations := regexp.MustCompile(`in [0-9.]+s`)
	for _, c := range []struct {
		name string
		r    Reporter
		fail bool
		want string
	}{
		{"long, passes", Reporter{Mode: GitHub, LiveAfter: time.Millisecond}, false, live + "one\ntwo\n==> apply: ok in Xs (note)\n"},
		{"long, fails", Reporter{Mode: Quiet, LiveAfter: time.Millisecond}, true, live + "one\ntwo\n==> apply: FAILED (exit 1) in Xs (note)\n"},
		{"a lot", Reporter{Mode: Quiet, LiveSize: 5}, false, live + "one\ntwo\n==> apply: ok in Xs (note)\n"},
		{"short", Reporter{Mode: Quiet, LiveAfter: time.Hour, LiveSize: 100}, true, "==> apply: FAILED (exit 1) in Xs (note)\n    one\n    two\n"},
		{"never", Reporter{Mode: Quiet}, false, "==> apply: ok in Xs (note)\n"},
	} {
		out := &safeBuffer{}
		c.r.W = out
		var err error
		if c.fail {
			err = exitErr(t)
		}
		res := c.r.RunTimed("apply", nil, func(string) string { return "note" }, func() error {
			fmt.Fprint(execx.Stdout, "one\n")
			for i := 0; c.r.LiveAfter == time.Millisecond && !strings.Contains(out.String(), "one") && i < 1000; i++ {
				time.Sleep(5 * time.Millisecond)
			}
			fmt.Fprint(execx.Stdout, "two") // the line is ended for it
			return err
		})
		if got := durations.ReplaceAllString(out.String(), "in Xs"); got != c.want {
			t.Errorf("%s:\n%s\nwant:\n%s", c.name, got, c.want)
		}
		if res.Output != "one\ntwo" {
			t.Errorf("%s: Output = %q", c.name, res.Output)
		}
	}
}

// TestLiveHoldsLittle: what was shown isn't kept in memory.
func TestLiveHoldsLittle(t *testing.T) {
	out := &safeBuffer{}
	res := Reporter{W: out, Mode: Quiet, LiveSize: 1000}.RunTimed("x", nil, nil, func() error {
		for range 200 {
			fmt.Fprintln(execx.Stdout, strings.Repeat("x", 999))
		}
		return nil
	})
	if len(res.Output) > 64<<10 || strings.Count(out.String(), "x\n") != 200 {
		t.Errorf("kept %d bytes, showed %d lines of 200", len(res.Output), strings.Count(out.String(), "x\n"))
	}
}
