// Package execx runs external tools (terraform, kubectl, ...) with
// consistent logging and a friendly error when a tool is missing.
package execx

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// Stdout and Stderr are where streamed tool output goes; swap them in tests.
var (
	Stdout io.Writer = os.Stdout
	Stderr io.Writer = os.Stderr
)

// command prepares a tool's process: it checks the tool is on PATH, logs the
// command line to [Stderr] as "+ name args", and ties the process to ctx.
// Every function in this package starts here, so they all behave the same.
func command(ctx context.Context, dir, name string, args []string) (*exec.Cmd, error) {
	if _, err := exec.LookPath(name); err != nil {
		return nil, fmt.Errorf("%s not found on PATH", name)
	}
	fmt.Fprintf(Stderr, "+ %s %s\n", name, strings.Join(args, " "))
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	return cmd, nil
}

// Run runs a command, streaming its stdout and stderr.
func Run(ctx context.Context, dir, name string, args ...string) error {
	cmd, err := command(ctx, dir, name, args)
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = Stdout, Stderr
	return cmd.Run()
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
	return cmd.Run()
}

// Output runs a command and returns its stdout; stderr is streamed.
func Output(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	cmd, err := command(ctx, dir, name, args)
	if err != nil {
		return nil, err
	}
	cmd.Stderr = Stderr
	return cmd.Output()
}

// Combined runs a command and returns stdout and stderr interleaved.
// Useful when running several commands in parallel to keep logs grouped.
func Combined(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	cmd, err := command(ctx, dir, name, args)
	if err != nil {
		return nil, err
	}
	return cmd.CombinedOutput()
}
