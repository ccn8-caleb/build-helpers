package github

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
)

// These tests run the bh github commands end to end. Command() reads
// GitHub's variables when it's built, so each test builds it after setting
// them.

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestOutputAndEnv(t *testing.T) {
	env := clitest.New(t)
	out := filepath.Join(env.Dir(), "output")
	vars := filepath.Join(env.Dir(), "env")
	env.Set("GITHUB_OUTPUT", out)
	env.Set("GITHUB_ENV", vars)

	env.Expect(env.Run(Command(), "github", "output", "version=v1.2.3", "sha=abc"), 0)
	env.Expect(env.RunStdin("line 1\nline 2\n", Command(), "gh", "output", "changes=-"), 0)
	got := readFile(t, out)
	if !strings.HasPrefix(got, "version=v1.2.3\nsha=abc\nchanges<<ghadelimiter_") || !strings.Contains(got, "\nline 1\nline 2\nghadelimiter_") {
		t.Errorf("GITHUB_OUTPUT =\n%s", got)
	}

	env.Expect(env.Run(Command(), "github", "env", "STAGE=prod"), 0)
	if got := readFile(t, vars); got != "STAGE=prod\n" {
		t.Errorf("GITHUB_ENV = %q", got)
	}
}

func TestOutsideActions(t *testing.T) {
	env := clitest.New(t)
	r := env.Run(Command(), "github", "output", "a=1")
	env.Expect(r, 0)
	if r.Stdout != "a=1\n" || !strings.Contains(r.Stderr, "GITHUB_OUTPUT is not set") {
		t.Errorf("stdout %q, stderr %q", r.Stdout, r.Stderr)
	}

	r = env.RunStdin("# Report", Command(), "github", "summary")
	env.Expect(r, 0)
	if r.Stdout != "# Report\n" {
		t.Errorf("summary stdout = %q", r.Stdout)
	}
}

func TestSummary(t *testing.T) {
	env := clitest.New(t)
	summary := filepath.Join(env.Dir(), "summary")
	env.Set("GITHUB_STEP_SUMMARY", summary)
	a, b := filepath.Join(env.Dir(), "a.md"), filepath.Join(env.Dir(), "b.md")
	os.WriteFile(a, []byte("## Plan\n"), 0o644)
	os.WriteFile(b, []byte("no changes"), 0o644)

	env.Expect(env.Run(Command(), "github", "summary", a, b), 0)
	if got := readFile(t, summary); got != "## Plan\nno changes\n" {
		t.Errorf("summary = %q", got)
	}
	env.Expect(env.Run(Command(), "github", "summary", filepath.Join(env.Dir(), "missing.md")), 1)

	env.Set("GITHUB_STEP_SUMMARY", filepath.Join(env.Dir(), "no", "such", "dir"))
	env.Expect(env.Run(Command(), "github", "summary", a), 1)
}

func TestComment(t *testing.T) {
	fake := &fakeGitHub{}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	env := clitest.New(t)
	env.Set("GITHUB_TOKEN", "t")
	env.Set("GITHUB_REF", "refs/pull/7/merge")
	env.Set("GITHUB_REPOSITORY", "o/r")
	env.Set("GITHUB_API_URL", srv.URL+"/")

	r := env.RunStdin("plan v1", Command(), "github", "comment", "--marker", "tf-plan")
	env.Expect(r, 0)
	if r.Stdout != "https://example/c/1\n" {
		t.Errorf("stdout = %q", r.Stdout)
	}
	body := filepath.Join(env.Dir(), "plan.md")
	os.WriteFile(body, []byte("plan v2"), 0o644)
	env.Expect(env.Run(Command(), "github", "comment", "--marker", "tf-plan", "-F", body), 0)
	if len(fake.comments) != 1 || !strings.Contains(fake.comments[0].Body, "plan v2") {
		t.Errorf("comments = %+v, want one, updated", fake.comments)
	}

	// GH_TOKEN works too; an API error fails the command.
	os.Unsetenv("GITHUB_TOKEN")
	env.Set("GH_TOKEN", "t")
	r = env.RunStdin("hi", Command(), "github", "comment", "--repo", "o/other")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "404 Not Found") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

func TestCommentUsage(t *testing.T) {
	for _, tt := range []struct {
		env   map[string]string
		stdin string
		args  []string
	}{
		{map[string]string{"GITHUB_TOKEN": "t", "GITHUB_REPOSITORY": "o/r"}, "x", nil}, // no PR
		{map[string]string{"GITHUB_TOKEN": "t"}, "x", []string{"--pr", "7"}},           // no repo
		{nil, "x", []string{"--pr", "7", "--repo", "o/r"}},                             // no token
		{map[string]string{"GITHUB_TOKEN": "t"}, "  \n", []string{"--pr", "7", "--repo", "o/r"}},
	} {
		env := clitest.New(t)
		for k, v := range tt.env {
			env.Set(k, v)
		}
		env.Set("GITHUB_API_URL", "http://127.0.0.1:1") // never reached
		r := env.RunStdin(tt.stdin, Command(), append([]string{"github", "comment"}, tt.args...)...)
		if r.Code != 2 {
			t.Errorf("%v %q: exit %d, want 2\n%s", tt.env, tt.args, r.Code, r.Stderr)
		}
	}
	env := clitest.New(t)
	for _, args := range [][]string{{"github", "output"}, {"github", "output", "novalue"}, {"github", "env", "=x"}} {
		if r := env.Run(Command(), args...); r.Code != 2 {
			t.Errorf("%q: exit %d, want 2", args, r.Code)
		}
	}
}
