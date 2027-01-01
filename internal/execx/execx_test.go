package execx_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

// capture sends execx's streamed output to a buffer for the test.
func capture(t *testing.T) *bytes.Buffer {
	var b bytes.Buffer
	oldOut, oldErr := execx.Stdout, execx.Stderr
	execx.Stdout, execx.Stderr = &b, &b
	t.Cleanup(func() { execx.Stdout, execx.Stderr = oldOut, oldErr })
	return &b
}

func TestRunners(t *testing.T) {
	env := clitest.New(t)
	env.On("tool", clitest.Reply{Stdout: "out\n", Stderr: "err\n"})
	ctx := context.Background()
	log := capture(t)

	if err := execx.Run(ctx, "", "tool", "run"); err != nil {
		t.Fatal(err)
	}
	if got := log.String(); got != "+ tool run\nout\nerr\n" {
		t.Errorf("Run streamed %q", got)
	}

	log.Reset()
	if err := execx.RunLog(ctx, "", "tool", "log"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "out\n") {
		t.Errorf("RunLog didn't send stdout to Stderr: %q", log.String())
	}

	if err := execx.RunInput(ctx, "", strings.NewReader("secret"), "tool", "input"); err != nil {
		t.Fatal(err)
	}
	if c := env.MustCall("tool", "input"); c.Stdin != "secret" {
		t.Errorf("RunInput stdin = %q", c.Stdin)
	}

	log.Reset()
	out, err := execx.Output(ctx, "", "tool", "output")
	if err != nil || string(out) != "out\n" {
		t.Errorf("Output = %q, %v", out, err)
	}
	if !strings.Contains(log.String(), "err\n") || strings.Contains(log.String(), "out\n") {
		t.Errorf("Output should stream only stderr: %q", log.String())
	}

	out, err = execx.Combined(ctx, "", "tool", "combined")
	if err != nil || !strings.Contains(string(out), "out\n") || !strings.Contains(string(out), "err\n") {
		t.Errorf("Combined = %q, %v", out, err)
	}
}

func TestMissingTool(t *testing.T) {
	clitest.New(t)
	capture(t)
	ctx := context.Background()
	for name, run := range map[string]func() error{
		"Run":      func() error { return execx.Run(ctx, "", "nope") },
		"RunLog":   func() error { return execx.RunLog(ctx, "", "nope") },
		"RunInput": func() error { return execx.RunInput(ctx, "", nil, "nope") },
		"Output":   func() error { _, err := execx.Output(ctx, "", "nope"); return err },
		"Combined": func() error { _, err := execx.Combined(ctx, "", "nope"); return err },
	} {
		if err := run(); err == nil || err.Error() != "nope not found on PATH" {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestDir(t *testing.T) {
	env := clitest.New(t)
	env.On("tool", clitest.Reply{})
	capture(t)
	// The fake records the call; the directory only has to exist.
	if err := execx.Run(context.Background(), env.Dir(), "tool", "x"); err != nil {
		t.Fatal(err)
	}
}

func TestTee(t *testing.T) {
	oldOut, oldErr := execx.Stdout, execx.Stderr
	defer func() { execx.Stdout, execx.Stderr = oldOut, oldErr }()

	// Two writers: each gets its own stream, and w gets both.
	var a, b, w bytes.Buffer
	execx.Stdout, execx.Stderr = &a, &b
	stdout, stderr := execx.Tee(&w)
	stdout.Write([]byte("out "))
	stderr.Write([]byte("err "))
	if a.String() != "out " || b.String() != "err " || w.String() != "out err " {
		t.Errorf("stdout %q, stderr %q, w %q", a.String(), b.String(), w.String())
	}

	// One writer for both stays one, so that os/exec uses one pipe.
	execx.Stdout, execx.Stderr = &a, &a
	if stdout, stderr = execx.Tee(&w); stdout != stderr {
		t.Error("two writers for one destination")
	}
}
