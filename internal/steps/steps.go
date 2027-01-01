// Package steps reports commands that work through several directories one
// at a time (bh terraform validate-all and test-all, bh kubernetes
// validate; bh terraform fmt-check is one such step), so that a passing run is a line per directory instead of
// every tool's full output.
//
// A [Reporter] runs each step with the output of its [execx] calls
// captured. [Quiet] prints one line per step and a failed step's output
// in full; [Verbose] streams everything as it happens; [GitHub] is Quiet
// with each passing step's output in a collapsed GitHub Actions log group,
// so CI keeps the whole log without showing it. The status lines follow
// bh kubernetes rollout-wait's:
//
//	==> modules/aws/eks: ok (3 passed)
//	==> modules/aws/net: FAILED
//	    + terraform test -no-color
//	    Error: Test assertion failed
package steps

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ccn8-caleb/build-helpers/internal/ci"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

// Mode is how a [Reporter] shows its steps.
type Mode int

// The modes. Quiet is the default.
const (
	Quiet   Mode = iota // a line per step; a failed step's output in full
	Verbose             // every tool's output as it happens
	GitHub              // Quiet, with passing steps' output in collapsed groups
)

// ModeFor picks the mode for a run: Verbose when asked for, GitHub in
// GitHub Actions, Quiet otherwise.
func ModeFor(verbose bool, env ci.Env) Mode {
	switch {
	case verbose:
		return Verbose
	case env.Platform == ci.GitHub:
		return GitHub
	}
	return Quiet
}

// Reporter runs steps and reports them to W (a command's stderr).
type Reporter struct {
	W    io.Writer
	Mode Mode
	// LiveAfter and LiveSize are when [Reporter.RunTimed] stops holding a
	// step's output and shows it as it comes: once the step has run for that
	// long, or written that many bytes. 0 is never. Output that bh still holds
	// is lost if bh is killed, and takes up memory.
	LiveAfter time.Duration
	LiveSize  int
}

// The usual [Reporter.LiveAfter] and [Reporter.LiveSize]: long enough that a
// quick step stays one line.
const (
	DefaultLiveAfter = 30 * time.Second
	DefaultLiveSize  = 1 << 20
)

// Run runs fn as the step called name and reports how it went. Unless the
// mode is Verbose, output that fn's execx calls write is captured while it
// runs; summary, when not nil, turns that output into a short note for the
// "ok" line, such as "3 passed". It returns fn's error. Steps must run one
// at a time: the capture swaps execx's writers.
func (r Reporter) Run(name string, summary func(out string) string, fn func() error) error {
	r.W = execx.Patient(r.W) // or a captured output could be cut short
	if r.Mode == Verbose {
		fmt.Fprintf(r.W, "==> %s\n", name)
		return fn()
	}
	var buf bytes.Buffer
	oldOut, oldErr := execx.Stdout, execx.Stderr
	execx.Stdout, execx.Stderr = &buf, &buf
	err := fn()
	execx.Stdout, execx.Stderr = oldOut, oldErr
	out := buf.String()

	if err != nil {
		fmt.Fprintf(r.W, "==> %s: FAILED\n", name)
		fmt.Fprint(r.W, indent(out))
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			// Not the tool's own failure (it's missing, or was stopped):
			// its output may not say why.
			fmt.Fprintf(r.W, "    %v\n", err)
		}
		return err
	}
	line := name + ": ok"
	if summary != nil {
		if note := summary(out); note != "" {
			line += " (" + note + ")"
		}
	}
	if r.Mode == GitHub {
		fmt.Fprintf(r.W, "::group::%s\n%s", line, out)
		if out != "" && !strings.HasSuffix(out, "\n") {
			fmt.Fprintln(r.W)
		}
		fmt.Fprintln(r.W, "::endgroup::")
		return nil
	}
	fmt.Fprintf(r.W, "==> %s\n", line)
	return nil
}

// Result is how a step run with [Reporter.RunTimed] went.
type Result struct {
	Duration time.Duration
	// Output is the step's output: all of it when captured, its last 64
	// KiB when streamed (Verbose).
	Output string
	Err    error
	// Status is "ok", the word a passing exit code was given (see
	// [Reporter.RunTimed]), or "FAILED".
	Status string
}

// Passed reports whether the step passed: it exited 0, or with a code the
// caller counts as passing.
func (r Result) Passed() bool { return r.Status != Failed }

// Failed is a failed step's [Result.Status].
const Failed = "FAILED"

// ExitCode is the exit code of the step's process: 0 when it succeeded,
// the process's own code when it exited non-zero, 128 plus the signal's
// number when a signal ended it (as a shell reports it: 143 for
// SIGTERM), and 1 for any other error.
func (r Result) ExitCode() int {
	var exit *exec.ExitError
	switch {
	case r.Err == nil:
		return 0
	case !errors.As(r.Err, &exit):
		return 1
	}
	if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	if exit.ExitCode() > 0 {
		return exit.ExitCode()
	}
	return 1
}

// Signal names the signal that ended the step's process, such as
// "SIGTERM", or "" when none did.
func (r Result) Signal() string {
	var exit *exec.ExitError
	if !errors.As(r.Err, &exit) {
		return ""
	}
	ws, ok := exit.Sys().(syscall.WaitStatus)
	if !ok || !ws.Signaled() {
		return ""
	}
	if name, ok := signalNames[ws.Signal()]; ok {
		return name
	}
	return fmt.Sprintf("signal %d", int(ws.Signal()))
}

// signalNames are the signals a CI job's command usually ends with.
var signalNames = map[syscall.Signal]string{
	syscall.SIGHUP: "SIGHUP", syscall.SIGINT: "SIGINT", syscall.SIGQUIT: "SIGQUIT",
	syscall.SIGABRT: "SIGABRT", syscall.SIGKILL: "SIGKILL", syscall.SIGSEGV: "SIGSEGV",
	syscall.SIGPIPE: "SIGPIPE", syscall.SIGTERM: "SIGTERM",
}

// RunTimed is [Reporter.Run] with the step's duration and exit code in its
// status line, which it prints in every mode (after the output, when
// Verbose). A long step's output is shown before it ends, as of
// [Reporter.LiveAfter]:
//
//	==> terraform test: ok in 4.2s (3 passed, 0 failed)
//	==> terraform plan: changes in 1.1s (1 to add, 0 to change, 0 to destroy)
//	==> terraform test: FAILED (exit 1) in 0.9s
//	==> make: FAILED (exit 143, SIGTERM) in 30.0s
//
// pass maps exit codes other than 0 that count as passing to the word the
// line shows instead of "ok" (terraform plan -detailed-exitcode's 2 is
// "changes"). It gives summary the step's output in Verbose mode too,
// keeping the last 64 KiB of it while it streams, and returns the
// duration, output and status along with fn's error.
func (r Reporter) RunTimed(name string, pass map[int]string, summary func(out string) string, fn func() error) Result {
	r.W = execx.Patient(r.W) // or a captured output could be cut short
	start := time.Now()
	oldOut, oldErr := execx.Stdout, execx.Stderr
	var res Result
	shown := r.Mode == Verbose
	if r.Mode == Verbose {
		fmt.Fprintf(r.W, "==> %s\n", name)
		tail := &tailBuffer{max: 64 << 10}
		execx.Stdout, execx.Stderr = execx.Tee(tail)
		res.Err = fn()
		res.Output = tail.String()
	} else {
		out := &capture{w: r.W, name: name, size: r.LiveSize}
		if r.LiveAfter > 0 {
			defer time.AfterFunc(r.LiveAfter, out.show).Stop()
		}
		execx.Stdout, execx.Stderr = out, out
		res.Err = fn()
		res.Output, shown = out.end()
	}
	execx.Stdout, execx.Stderr = oldOut, oldErr
	res.Duration = time.Since(start)

	took := " in " + FormatDuration(res.Duration)
	if summary != nil {
		if note := summary(res.Output); note != "" {
			took += " (" + note + ")"
		}
	}
	var exit *exec.ExitError
	res.Status = "ok"
	if res.Err != nil {
		res.Status = Failed
		if word, ok := pass[res.ExitCode()]; ok && errors.As(res.Err, &exit) {
			res.Status = word
		}
	}
	if res.Status == Failed {
		status := Failed
		if errors.As(res.Err, &exit) {
			status = fmt.Sprintf("FAILED (exit %d)", res.ExitCode())
			if sig := res.Signal(); sig != "" {
				status = fmt.Sprintf("FAILED (exit %d, %s)", res.ExitCode(), sig)
			}
		}
		fmt.Fprintf(r.W, "==> %s: %s%s\n", name, status, took)
		if !shown {
			fmt.Fprint(r.W, indent(res.Output))
		}
		if !errors.As(res.Err, &exit) {
			fmt.Fprintf(r.W, "    %v\n", res.Err)
		}
		return res
	}
	line := name + ": " + res.Status + took
	if r.Mode == GitHub && !shown {
		fmt.Fprintf(r.W, "::group::%s\n%s", line, res.Output)
		if res.Output != "" && !strings.HasSuffix(res.Output, "\n") {
			fmt.Fprintln(r.W)
		}
		fmt.Fprintln(r.W, "::endgroup::")
		return res
	}
	fmt.Fprintf(r.W, "==> %s\n", line)
	return res
}

// ShowNow prints note as a status line, and then what the step that's running
// has written so far, if it's being held. From there on its output is shown as
// it comes, and not again at the end. It's for when the step may not get to its
// end.
func (r Reporter) ShowNow(note string) {
	fmt.Fprintf(execx.Patient(r.W), "==> %s\n", note)
	if c, ok := execx.Stdout.(*capture); ok {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.goLive()
	}
}

// capture holds a step's output until the step ends, or until it goes live:
// then what there is gets shown, and the rest as it comes.
type capture struct {
	w    io.Writer
	name string // of the step
	size int    // how much to hold, or 0 for any amount

	mu    sync.Mutex
	buf   bytes.Buffer
	live  bool
	ended bool
	tail  tailBuffer // what buf is for, once it's live
}

// Write adds p, and shows it if it's time to.
func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.live && c.size > 0 && c.buf.Len()+len(p) > c.size {
		c.announce()
	}
	if c.live {
		c.tail.Write(p)
		return c.w.Write(p)
	}
	return c.buf.Write(p)
}

// show goes live with a line that says so, unless it's too late for that.
func (c *capture) show() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.live && !c.ended {
		c.announce()
	}
}

// announce says that the output will be live, and goes live. If bh is
// killed after this, it's also what shows that the step never ended.
func (c *capture) announce() {
	fmt.Fprintf(c.w, "==> %s: still running, so here is its output as it comes\n", c.name)
	c.goLive()
}

// goLive shows what there is and has the rest follow. c.mu is held.
func (c *capture) goLive() {
	if c.live {
		return
	}
	c.live, c.tail.max = true, 64<<10
	c.w.Write(c.buf.Bytes())
	c.tail.Write(c.buf.Bytes())
	c.buf = bytes.Buffer{} // it can be large
}

// end returns the output, or only the end of it if it was shown, and whether
// it was. The last line shown is ended, so that the status line gets one of
// its own.
func (c *capture) end() (out string, shown bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ended = true
	if !c.live {
		return c.buf.String(), false
	}
	out = c.tail.String()
	if out != "" && !strings.HasSuffix(out, "\n") {
		fmt.Fprintln(c.w)
	}
	return out, true
}

// FormatDuration prints a step's duration for people: tenths of a second
// under a minute (4.2s), whole seconds above (2m05s).
func FormatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	d = d.Round(time.Second)
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	buf []byte
	max int
}

// Write adds p, dropping the oldest bytes over max. It never fails.
func (t *tailBuffer) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - t.max; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	return len(p), nil
}

// String is what the buffer holds.
func (t *tailBuffer) String() string { return string(t.buf) }

// LastLine returns a summary func that finds the last line of the output
// starting with prefix and returns note applied to it; "" when there's no
// such line. Commands use it to pick a tool's own summary line.
func LastLine(prefix string, note func(line string) string) func(string) string {
	return func(out string) string {
		lines := strings.Split(out, "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			if l := strings.TrimSpace(lines[i]); strings.HasPrefix(l, prefix) {
				return note(l)
			}
		}
		return ""
	}
}

// indent prefixes every line of s with four spaces, ending with a newline
// when s isn't empty.
func indent(s string) string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return ""
	}
	return "    " + strings.ReplaceAll(s, "\n", "\n    ") + "\n"
}
