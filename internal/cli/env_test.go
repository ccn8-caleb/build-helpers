package cli

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

type envResult struct {
	code     int
	stderr   string
	registry string
	tags     []string
}

// runWithEnv builds a fresh command with env-backed flags and runs it.
func runWithEnv(t *testing.T, env map[string]string, args ...string) envResult {
	t.Helper()
	LookupEnv = func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	t.Cleanup(func() { LookupEnv = os.LookupEnv })

	var res envResult
	var count int
	run := &cobra.Command{
		Use:  "run",
		Args: Args(cobra.NoArgs),
		RunE: func(*cobra.Command, []string) error { return nil },
	}
	run.Flags().StringVar(&res.registry, "registry", "", "registry host")
	run.Flags().StringSliceVar(&res.tags, "tag", []string{"auto"}, "tags")
	run.Flags().IntVar(&count, "count", 1, "count")
	FlagEnv(run, "registry", "REG")
	FlagEnv(run, "tag", "TAGS")
	FlagEnv(run, "count", "COUNT")
	_ = run.MarkFlagRequired("registry")

	var stderr bytes.Buffer
	root := Group("bh", "test", nil, run)
	root.SetArgs(append([]string{"run"}, args...))
	res.code = Execute(context.Background(), root, &stderr)
	res.stderr = stderr.String()
	return res
}

func TestFlagEnv(t *testing.T) {
	// Missing required flag, no variable: usage error (exit 2).
	if r := runWithEnv(t, nil); r.code != 2 || !strings.Contains(r.stderr, `"registry" not set`) {
		t.Errorf("no env: code %d, %q", r.code, r.stderr)
	}

	// The variable satisfies the required flag; slices split on commas.
	env := map[string]string{"REG": "ghcr.io", "TAGS": "v1,stable"}
	if r := runWithEnv(t, env); r.code != 0 || r.registry != "ghcr.io" || strings.Join(r.tags, " ") != "v1 stable" {
		t.Errorf("env: %+v", r)
	}

	// Defaults stay when the variable is unset.
	if r := runWithEnv(t, map[string]string{"REG": "ghcr.io"}); strings.Join(r.tags, " ") != "auto" {
		t.Errorf("default tags = %v", r.tags)
	}

	// An explicit flag wins over the variable.
	if r := runWithEnv(t, env, "--registry", "quay.io"); r.code != 0 || r.registry != "quay.io" {
		t.Errorf("flag override: %+v", r)
	}

	// Empty variables are ignored.
	if r := runWithEnv(t, map[string]string{"REG": ""}); r.code != 2 {
		t.Errorf("empty env: code %d, want 2", r.code)
	}

	// A bad value names the variable and exits 2.
	if r := runWithEnv(t, map[string]string{"REG": "x", "COUNT": "many"}); r.code != 2 || !strings.Contains(r.stderr, "$COUNT") {
		t.Errorf("bad env: code %d, %q", r.code, r.stderr)
	}
}

func TestFlagEnvUsage(t *testing.T) {
	c := &cobra.Command{Use: "x"}
	c.Flags().String("registry", "", "registry host")
	FlagEnv(c, "registry", "REG")
	if u := c.Flags().Lookup("registry").Usage; u != "registry host (env REG)" {
		t.Errorf("usage = %q", u)
	}
}
