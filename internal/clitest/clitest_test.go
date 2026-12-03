package clitest

import (
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

// echoGroup is a `bh t echo <tool> [args]` group: it runs the tool,
// prints its stdout and fails with exit 1 when the tool fails.
func echoGroup() *cobra.Command {
	var input string
	echo := &cobra.Command{
		Use:  "echo",
		Args: cli.Args(cobra.MinimumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if input != "" {
				if err := execx.RunInput(cmd.Context(), "", strings.NewReader(input), args[0], args[1:]...); err != nil {
					return cli.Failf("%v", err)
				}
				return nil
			}
			out, err := execx.Output(cmd.Context(), "", args[0], args[1:]...)
			cmd.Print(string(out))
			if err != nil {
				return cli.Failf("%v", err)
			}
			return nil
		},
	}
	echo.Flags().StringVar(&input, "stdin", "", "send this to the tool's stdin")
	echo.Flags().SetInterspersed(false) // the tool's flags are its own
	return cli.Group("t", "test group", nil, echo)
}

func TestReplies(t *testing.T) {
	env := New(t)
	env.On("az", Reply{Stdout: "first\n", Once: true}, "revision show")
	env.On("az", Reply{Stdout: "second\n"}, "revision show")
	env.On("az", Reply{Stderr: "boom\n", Exit: 3}, "update", "--image")

	for _, want := range []string{"first\n", "second\n", "second\n"} {
		r := env.Run(echoGroup(), "t", "echo", "az", "containerapp", "revision", "show")
		env.Expect(r, 0)
		if r.Stdout != want {
			t.Errorf("stdout = %q, want %q", r.Stdout, want)
		}
	}

	r := env.Run(echoGroup(), "t", "echo", "az", "containerapp", "update", "--image", "x")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "boom") || !strings.Contains(r.Stderr, "exit status 3") {
		t.Errorf("stderr = %q", r.Stderr)
	}
	if !strings.Contains(r.Stderr, "+ az containerapp update --image x") {
		t.Errorf("command line not logged: %q", r.Stderr)
	}

	r = env.Run(echoGroup(), "t", "echo", "az", "containerapp", "update")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "fake az: no reply for: containerapp update") {
		t.Errorf("unmatched call not reported: %q", r.Stderr)
	}

	if n := len(env.Calls()); n != 5 {
		t.Errorf("%d calls recorded, want 5", n)
	}
	env.MustCall("az", "update", "--image x")
	env.MustNotCall("az", "delete")
}

func TestStdinAndArgs(t *testing.T) {
	env := New(t)
	env.On("docker", Reply{})
	r := env.Run(echoGroup(), "t", "echo", "--stdin", "s3cret", "docker", "login", "a b", "--password-stdin")
	env.Expect(r, 0)
	c := env.MustCall("docker", "login")
	if c.Stdin != "s3cret" {
		t.Errorf("stdin = %q", c.Stdin)
	}
	if len(c.Args) != 3 || c.Args[1] != "a b" {
		t.Errorf("args = %q, want spaces kept inside an argument", c.Args)
	}
}

func TestOnlyFakesOnPath(t *testing.T) {
	env := New(t)
	r := env.Run(echoGroup(), "t", "echo", "sh", "-c", "true")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "sh not found on PATH") {
		t.Errorf("a real tool was reachable: %q", r.Stderr)
	}
	if r := env.Run(echoGroup(), "t", "echo"); r.Code != 2 {
		t.Errorf("missing argument: exit %d, want 2", r.Code)
	}
}

func TestEnvironmentIsolatedAndRestored(t *testing.T) {
	t.Setenv("BH_CLITEST_OUTER", "kept")
	t.Run("inner", func(t *testing.T) {
		env := New(t)
		if _, ok := os.LookupEnv("BH_CLITEST_OUTER"); ok {
			t.Error("outer environment leaked into the test")
		}
		env.Set("CONTAINER_GROUP", "rg")
		if !strings.HasPrefix(os.Getenv("HOME"), os.Getenv("TMPDIR")[:len(os.Getenv("TMPDIR"))-len("tmp")]) {
			t.Errorf("HOME %q and TMPDIR %q aren't in the test's directory", os.Getenv("HOME"), os.Getenv("TMPDIR"))
		}
		if env.Dir() != os.Getenv("HOME") {
			t.Errorf("Dir() = %q, want HOME", env.Dir())
		}
	})
	if os.Getenv("BH_CLITEST_OUTER") != "kept" || os.Getenv("CONTAINER_GROUP") != "" {
		t.Error("environment not restored")
	}
}

func TestScript(t *testing.T) {
	env := New(t)
	out := env.Dir() + "/written"
	env.On("az", Reply{Script: `printf 'kubelogin' > "$2"`, Stdout: "done\n"}, "write")
	r := env.Run(echoGroup(), "t", "echo", "az", "write", out)
	env.Expect(r, 0)
	if data, err := os.ReadFile(out); err != nil || string(data) != "kubelogin" {
		t.Errorf("script didn't write the file: %q, %v", data, err)
	}
	if r.Stdout != "done\n" {
		t.Errorf("stdout = %q", r.Stdout)
	}
}
