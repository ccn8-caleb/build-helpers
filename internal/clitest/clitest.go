// Package clitest runs bh commands in tests the way a pipeline runs them:
// through Cobra and [cli.Execute], with flags, environment variables and
// exit codes, against fake external tools (az, aws, kubectl, docker, ...)
// that answer with canned output and record how they were called.
//
// [New] gives each test a clean environment whose PATH holds only the
// fakes, so a command can never reach a real cloud CLI, and a tool the
// test didn't fake fails as missing:
//
//	env := clitest.New(t)
//	env.Set("CONTAINER_GROUP", "rg")
//	env.On("az", clitest.Reply{Stdout: appJSON}, "containerapp show")
//	res := env.Run(aca.Command(), "aca", "wait", "-a", "myapp-api")
//
// The fakes are shell scripts, so these tests need a POSIX shell (Linux or
// macOS, as in CI). Tests using an [Env] change the process environment
// and must not call t.Parallel.
package clitest

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

// Env is an isolated environment for running commands against fake tools.
type Env struct {
	t     testing.TB
	dir   string // holds calls, rules/ and the stdin of each call
	bin   string // the fakes; the only entry on PATH
	rules int
}

// New clears the process environment for the test (restoring it
// afterwards) and leaves only PATH, pointing at an empty directory of
// fakes, plus HOME and TMPDIR in the test's temporary directory.
func New(t testing.TB) *Env {
	t.Helper()
	e := &Env{t: t, dir: t.TempDir()}
	e.bin = filepath.Join(e.dir, "bin")
	for _, d := range []string{e.bin, filepath.Join(e.dir, "rules"), filepath.Join(e.dir, "home"), filepath.Join(e.dir, "tmp")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(e.dir, "calls"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	saved := os.Environ()
	t.Cleanup(func() {
		os.Clearenv()
		for _, kv := range saved {
			k, v, _ := strings.Cut(kv, "=")
			os.Setenv(k, v)
		}
	})
	os.Clearenv()
	e.Set("PATH", e.bin)
	e.Set("HOME", filepath.Join(e.dir, "home"))
	e.Set("TMPDIR", filepath.Join(e.dir, "tmp"))
	return e
}

// Set sets an environment variable for the rest of the test.
func (e *Env) Set(key, value string) {
	if err := os.Setenv(key, value); err != nil {
		e.t.Fatal(err)
	}
}

// Dir returns a directory the test can use for files (the HOME directory).
func (e *Env) Dir() string { return filepath.Join(e.dir, "home") }

// Reply is what a fake tool does when a call matches.
type Reply struct {
	Stdout, Stderr string
	Exit           int
	// Once removes the reply after its first use, so a sequence of
	// replies with the same match answers successive calls (a revision
	// that's provisioning, then running).
	Once bool
	// Script is shell run before the reply, with the call's arguments as
	// "$@": for tools that write files, such as a kubeconfig at the path
	// given in their arguments.
	Script string
}

// On makes tool answer calls whose arguments, joined with spaces, contain
// every one of match (no match answers every call). Replies are tried in
// the order they were added; a call nothing matches fails with exit code
// 127 and says so on stderr.
func (e *Env) On(tool string, r Reply, match ...string) {
	e.t.Helper()
	e.install(tool)
	e.rules++
	rule := filepath.Join(e.dir, "rules", fmt.Sprintf("%04d", e.rules))
	files := map[string]string{
		"tool":   tool,
		"match":  strings.Join(match, "\n"),
		"stdout": r.Stdout,
		"stderr": r.Stderr,
		"exit":   fmt.Sprint(r.Exit),
	}
	if r.Once {
		files["once"] = ""
	}
	if r.Script != "" {
		files["script"] = r.Script
	}
	if err := os.Mkdir(rule, 0o755); err != nil {
		e.t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(rule, name), []byte(content), 0o644); err != nil {
			e.t.Fatal(err)
		}
	}
}

// fake is the script behind every fake tool. It logs the call (its process
// ID, tool and arguments, tab-separated, in one write so that parallel
// calls don't interleave) and its stdin, then answers with the first
// matching rule.
const fake = `#!/bin/sh
PATH=/usr/bin:/bin
d=%q
tool=%q
line="$$	$tool"
for a in "$@"; do line="$line	$a"; done
cat > "$d/stdin.$$"
printf '%%s\n' "$line" >> "$d/calls"
args="$*"
for r in "$d"/rules/*; do
	[ -d "$r" ] || continue
	[ "$(cat "$r/tool")" = "$tool" ] || continue
	ok=1
	while IFS= read -r m || [ -n "$m" ]; do
		case "$args" in *"$m"*) ;; *) ok=0 ;; esac
	done < "$r/match"
	[ $ok = 1 ] || continue
	[ -f "$r/script" ] && . "$r/script"
	cat "$r/stdout"
	cat "$r/stderr" >&2
	code=$(cat "$r/exit")
	[ -f "$r/once" ] && rm -rf "$r"
	exit "$code"
done
echo "fake $tool: no reply for: $args" >&2
exit 127
`

// install puts a fake tool on PATH (once per tool).
func (e *Env) install(tool string) {
	path := filepath.Join(e.bin, tool)
	if _, err := os.Stat(path); err == nil {
		return
	}
	if err := os.WriteFile(path, []byte(fmt.Sprintf(fake, e.dir, tool)), 0o755); err != nil {
		e.t.Fatal(err)
	}
}

// Call is one recorded call of a fake tool.
type Call struct {
	Tool  string
	Args  []string
	Stdin string
}

// String is the call as a command line, without quoting.
func (c Call) String() string { return c.Tool + " " + strings.Join(c.Args, " ") }

// Calls returns every call of the fake tools, in order.
func (e *Env) Calls() []Call {
	e.t.Helper()
	data, err := os.ReadFile(filepath.Join(e.dir, "calls"))
	if err != nil {
		e.t.Fatal(err)
	}
	var calls []Call
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 2 {
			continue
		}
		stdin, _ := os.ReadFile(filepath.Join(e.dir, "stdin."+f[0]))
		calls = append(calls, Call{Tool: f[1], Args: f[2:], Stdin: string(stdin)})
	}
	return calls
}

// Called returns the first call of tool whose command line contains every
// one of match, and whether there was one.
func (e *Env) Called(tool string, match ...string) (Call, bool) {
	e.t.Helper()
next:
	for _, c := range e.Calls() {
		if c.Tool != tool {
			continue
		}
		line := c.String()
		for _, m := range match {
			if !strings.Contains(line, m) {
				continue next
			}
		}
		return c, true
	}
	return Call{}, false
}

// MustCall fails the test unless tool was called with every one of match,
// listing the calls that were made.
func (e *Env) MustCall(tool string, match ...string) Call {
	e.t.Helper()
	c, ok := e.Called(tool, match...)
	if !ok {
		e.t.Errorf("no %s call containing %q; calls:\n%s", tool, match, e.callList())
	}
	return c
}

// MustNotCall fails the test if tool was called with every one of match.
func (e *Env) MustNotCall(tool string, match ...string) {
	e.t.Helper()
	if c, ok := e.Called(tool, match...); ok {
		e.t.Errorf("unexpected call %s", c)
	}
}

// callList is every recorded call, one per line, for failure messages.
func (e *Env) callList() string {
	var b strings.Builder
	for _, c := range e.Calls() {
		fmt.Fprintf(&b, "  %s\n", c)
	}
	return b.String()
}

// Result is what a command run produced.
type Result struct {
	Code           int
	Stdout, Stderr string
}

// Run runs `bh <args>` with group attached to a bare root, as cmd/bh
// does: errors are mapped to exit codes by [cli.Execute] and printed to
// Stderr, which also receives the tools' logged command lines and their
// streamed output.
func (e *Env) Run(group *cobra.Command, args ...string) Result {
	e.t.Helper()
	return e.RunStdin("", group, args...)
}

// RunStdin is Run with stdin reading in.
func (e *Env) RunStdin(in string, group *cobra.Command, args ...string) Result {
	e.t.Helper()
	var stdout, stderr bytes.Buffer
	oldOut, oldErr := execx.Stdout, execx.Stderr
	execx.Stdout, execx.Stderr = &stderr, &stderr
	defer func() { execx.Stdout, execx.Stderr = oldOut, oldErr }()

	root := cli.Group("bh", "test root", nil, group)
	root.SetOut(&stdout)
	root.SetIn(strings.NewReader(in))
	root.SetArgs(args)
	code := cli.Execute(context.Background(), root, &stderr)
	return Result{Code: code, Stdout: stdout.String(), Stderr: stderr.String()}
}

// Expect fails the test unless the run exited with code, showing its
// output and the tool calls when it didn't.
func (e *Env) Expect(r Result, code int) {
	e.t.Helper()
	if r.Code != code {
		e.t.Fatalf("exit code %d, want %d\nstdout:\n%s\nstderr:\n%s\ncalls:\n%s", r.Code, code, r.Stdout, r.Stderr, e.callList())
	}
}
