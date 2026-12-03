package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func leaf(use string, run func() error) *cobra.Command {
	c := &cobra.Command{Use: use, Args: Args(cobra.NoArgs), RunE: func(*cobra.Command, []string) error { return run() }}
	c.Flags().Bool("x", false, "")
	return c
}

func testRoot() *cobra.Command {
	root := Group("bh", "test root", nil,
		Group("demo", "demo group", []string{"d"},
			leaf("ok", func() error { return nil }),
			leaf("usage", func() error { return Usagef("bad args") }),
			leaf("fail", func() error { return Failf("check failed") }),
			leaf("boom", func() error { return errors.New("boom") }),
		),
	)
	return root
}

func TestExecuteExitCodes(t *testing.T) {
	tests := []struct {
		args    []string
		want    int
		wantErr string
	}{
		{nil, 2, ""},
		{[]string{"--help"}, 0, ""},
		{[]string{"help"}, 0, ""},
		{[]string{"nope"}, 2, `unknown command "nope" for "bh"`},
		{[]string{"demo"}, 2, ""},
		{[]string{"d", "ok"}, 0, ""},
		{[]string{"demo", "ok", "--x"}, 0, ""},
		{[]string{"demo", "okk"}, 2, "Did you mean this?\n\tok"},
		{[]string{"demo", "usage"}, 2, "bh demo usage: bad args"},
		{[]string{"demo", "fail"}, 1, "bh demo fail: check failed"},
		{[]string{"demo", "boom"}, 1, "bh demo boom: boom"},
		{[]string{"demo", "ok", "--bogus"}, 2, "unknown flag: --bogus"},
		{[]string{"demo", "ok", "extra"}, 2, `unknown command "extra" for "bh demo ok"`},
	}
	for _, tt := range tests {
		root := testRoot()
		root.SetArgs(tt.args)
		root.SetOut(&bytes.Buffer{})
		var errOut bytes.Buffer
		got := Execute(context.Background(), root, &errOut)
		if got != tt.want {
			t.Errorf("bh %q: exit %d, want %d (stderr: %s)", tt.args, got, tt.want, errOut.String())
		}
		if tt.wantErr != "" && !strings.Contains(errOut.String(), tt.wantErr) {
			t.Errorf("bh %q: stderr = %q, want it to contain %q", tt.args, errOut.String(), tt.wantErr)
		}
	}
}

func TestCompletionScriptsGenerate(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		root := testRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs([]string{"completion", shell})
		if code := Execute(context.Background(), root, &bytes.Buffer{}); code != 0 || out.Len() == 0 {
			t.Errorf("completion %s: exit %d, %d bytes", shell, code, out.Len())
		}
	}
}

func TestErrorsAndCompletions(t *testing.T) {
	if err := Usagef("bad %s", "flag"); err.Error() != "bad flag" {
		t.Errorf("UsageError = %q", err)
	}
	if err := Failf("%d problems", 2); err.Error() != "2 problems" {
		t.Errorf("ExitError = %q", err)
	}
	if got, dir := NoFileCompletions(nil, nil, ""); got != nil || dir != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("NoFileCompletions = %v, %v", got, dir)
	}
	if got, dir := FixedCompletions("a", "b")(nil, nil, ""); strings.Join(got, ",") != "a,b" || dir != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("FixedCompletions = %v, %v", got, dir)
	}
}
