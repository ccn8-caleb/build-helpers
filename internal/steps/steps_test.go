package steps

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"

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
