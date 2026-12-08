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
}

// Run runs fn as the step called name and reports how it went. Unless the
// mode is Verbose, output that fn's execx calls write is captured while it
// runs; summary, when not nil, turns that output into a short note for the
// "ok" line, such as "3 passed". It returns fn's error. Steps must run one
// at a time: the capture swaps execx's writers.
func (r Reporter) Run(name string, summary func(out string) string, fn func() error) error {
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
