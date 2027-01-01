// Package execx runs external tools (terraform, kubectl, ...) with
// consistent logging and a friendly error when a tool is missing.
package execx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Stdout and Stderr are where streamed tool output goes; swap them in tests.
var (
	Stdout io.Writer = os.Stdout
	Stderr io.Writer = os.Stderr
)

// Tee returns writers for a command's stdout and stderr that write to
// [Stdout] and [Stderr], and both also to w.
//
// A command's two streams are copied at the same time, unless they have the
// same writer: then it gets one pipe for both. So when Stdout and Stderr are
// the same (a step's output that is captured), Tee returns one writer, which
// also keeps the output in the order it was written. When they differ, w is
// written to by one at a time, so it doesn't need a lock of its own.
func Tee(w io.Writer) (stdout, stderr io.Writer) {
	if Stdout == Stderr {
		both := io.MultiWriter(Stdout, w)
		return both, both
	}
	shared := &lockedWriter{w: w}
	return io.MultiWriter(Stdout, shared), io.MultiWriter(Stderr, shared)
}

// lockedWriter lets two streams write to w, one at a time.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

// Write writes p to w when no other write is going on.
func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// grace is how long a tool that's told to stop may take to do it, before
// it's killed.
var grace = 10 * time.Second

// tool is a tool's process, and how it's stopped when its context ends.
type tool struct {
	*exec.Cmd
	ctx     context.Context
	group   bool // it has a process group of its own (ownGroup)
	stopped bool // bh stopped it
}

// command prepares a tool's process: it checks the tool is on PATH, logs the
// command line to [Stderr] as "+ name args", and ties the process to ctx.
// Every function in this package starts here and ends with result, so they
// all behave the same.
//
// When ctx ends, the tool is told to stop, and killed if it's still there
// after grace. Many tools are scripts that start another program (az starts
// Python), so this has to reach that program too: stopping only the script
// would leave it working, and bh waiting for its output.
func command(ctx context.Context, dir, name string, args []string) (*tool, error) {
	if _, err := exec.LookPath(name); err != nil {
		return nil, fmt.Errorf("%s not found on PATH", name)
	}
	fmt.Fprintf(Stderr, "+ %s %s\n", name, strings.Join(args, " "))
	t := &tool{Cmd: exec.CommandContext(ctx, name, args...), ctx: ctx}
	t.Dir = dir
	t.group = ownGroup(t.Cmd)
	t.Cancel = func() error {
		t.stopped = true
		return terminate(t.Process, t.group)
	}
	t.WaitDelay = grace
	return t, nil
}

// result turns the error the process ended with into the one to return: it
// says so when bh stopped the tool, which the error itself ("signal:
// terminated") doesn't.
func (t *tool) result(err error) error {
	if !t.stopped {
		if errors.Is(err, exec.ErrWaitDelay) {
			return nil // it succeeded, but left something running that holds its output
		}
		return err
	}
	if t.group {
		killGroup(t.Process)
	}
	if err == nil {
		return nil // it finished just in time
	}
	why := "interrupted"
	if errors.Is(t.ctx.Err(), context.DeadlineExceeded) {
		why = "the time ran out"
	}
	return fmt.Errorf("stopped: %s (%w)", why, err)
}

// Run runs a command, streaming its stdout and stderr.
func Run(ctx context.Context, dir, name string, args ...string) error {
	cmd, err := command(ctx, dir, name, args)
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = Stdout, Stderr
	return cmd.result(cmd.Run())
}

// RunLog is Run with the tool's stdout sent to Stderr as well, for
// commands that keep their own stdout for results (bh docker push prints
// only the pushed references there).
func RunLog(ctx context.Context, dir, name string, args ...string) error {
	return RunInput(ctx, dir, nil, name, args...)
}

// RunInput is RunLog with stdin read from in. Use it to hand a tool a
// secret (docker login --password-stdin) instead of putting it in the
// arguments, which are logged and visible to other processes.
func RunInput(ctx context.Context, dir string, in io.Reader, name string, args ...string) error {
	cmd, err := command(ctx, dir, name, args)
	if err != nil {
		return err
	}
	cmd.Stdin = in
	cmd.Stdout, cmd.Stderr = Stderr, Stderr
	return cmd.result(cmd.Run())
}

// Output runs a command and returns its stdout; stderr is streamed.
func Output(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	cmd, err := command(ctx, dir, name, args)
	if err != nil {
		return nil, err
	}
	cmd.Stderr = Stderr
	out, err := cmd.Output()
	return out, cmd.result(err)
}

// Combined runs a command and returns stdout and stderr interleaved.
// Useful when running several commands in parallel to keep logs grouped.
func Combined(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	cmd, err := command(ctx, dir, name, args)
	if err != nil {
		return nil, err
	}
	out, err := cmd.CombinedOutput()
	return out, cmd.result(err)
}
