package run

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/ci"
	"github.com/ccn8-caleb/build-helpers/internal/clitest"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
	"github.com/ccn8-caleb/build-helpers/internal/report"
)

// These tests run bh run end to end against fake tools. The fakes' Script
// records what the command saw (its directory and environment) in files
// under the test's HOME.

func readReport(t *testing.T, path string) []report.Record {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc report.Document
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("report: %v\n%s", err, data)
	}
	return doc.Records
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, _ := os.ReadFile(path)
	return string(data)
}

func dirs(t *testing.T, names ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, n := range names {
		path := filepath.Join(root, n)
		var err error
		if strings.HasSuffix(n, "/") {
			err = os.MkdirAll(path, 0o755)
		} else {
			err = os.WriteFile(path, nil, 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestRun(t *testing.T) {
	work := dirs(t, "infra/")
	env := clitest.New(t)
	rep := filepath.Join(env.Dir(), "reports", "bh.json")
	env.On("terraform", clitest.Reply{
		Script: `pwd > "$HOME/pwd"; echo "${TF_IN_AUTOMATION-unset}" > "$HOME/tfa"`,
		Stdout: "\x1b[32mSuccess!\x1b[0m 2 passed, 0 failed.\n",
	})

	// The command gets its arguments and stdin unchanged, and runs where
	// -C says; on a terminal its output streams.
	r := env.RunStdin("yes\n", Command(), "run", "--report", rep, "-C", filepath.Join(work, "infra"), "--",
		"terraform", "test", "-filter=tests/a.tftest.hcl", "-verbose")
	env.Expect(r, 0)
	call := env.MustCall("terraform", "test -filter=tests/a.tftest.hcl -verbose")
	if call.Stdin != "yes\n" {
		t.Errorf("stdin: %q", call.Stdin)
	}
	if got := strings.TrimSpace(read(t, filepath.Join(env.Dir(), "pwd"))); got != filepath.Join(work, "infra") {
		t.Errorf("ran in %s", got)
	}
	// Outside CI bh adds nothing to the environment.
	if got := read(t, filepath.Join(env.Dir(), "tfa")); got != "unset\n" {
		t.Errorf("TF_IN_AUTOMATION outside CI: %q", got)
	}
	for _, want := range []string{"==> terraform test\n", "Success!", "==> terraform test: ok in ", " (2 passed, 0 failed)\n"} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}

	recs := readReport(t, rep)
	if len(recs) != 1 {
		t.Fatalf("records: %+v", recs)
	}
	got := recs[0]
	if got.Name != "terraform test" || strings.Join(got.Command, " ") != "terraform test -filter=tests/a.tftest.hcl -verbose" ||
		got.OmittedArgs != 0 || len(got.RunID) != 16 || got.Dir != filepath.Join(work, "infra") || got.Outcome != report.OK ||
		got.ExitCode != 0 || got.CI != nil || got.BhVersion == "" || got.Started.IsZero() ||
		!reflect.DeepEqual(got.Summary, map[string]int{"passed": 2, "failed": 0}) {
		t.Errorf("record: %+v", got)
	}
}

func TestRunExitCode(t *testing.T) {
	env := clitest.New(t)
	rep := filepath.Join(env.Dir(), "bh.json")
	env.Set("BH_REPORT", rep)
	env.On("kubectl", clitest.Reply{Stderr: "error: timed out\n", Exit: 3})

	// bh exits with the command's own code, and --name names the step.
	r := env.Run(Command(), "run", "--name", "rollout", "--", "kubectl", "rollout", "status", "deploy/api", "-n", "prod")
	env.Expect(r, 3)
	if !strings.Contains(r.Stderr, "==> rollout: FAILED (exit 3) in ") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	recs := readReport(t, rep)
	if len(recs) != 1 || recs[0].Name != "rollout" || recs[0].Outcome != report.Failed || recs[0].ExitCode != 3 ||
		strings.Join(recs[0].Command, " ") != "kubectl rollout status deploy/api -n=prod" || recs[0].OmittedArgs != 0 {
		t.Errorf("records: %+v", recs)
	}

	// A command that isn't there: 127, as from a shell, and an error record.
	r = env.Run(Command(), "run", "--", "nosuchtool", "--version")
	env.Expect(r, 127)
	if !strings.Contains(r.Stderr, "nosuchtool: not found on PATH") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	recs = readReport(t, rep)
	if len(recs) != 2 || recs[1].Outcome != report.Error || recs[1].ExitCode != 127 || recs[1].Error != "nosuchtool: not found on PATH" {
		t.Errorf("records: %+v", recs)
	}
}

func TestRunEach(t *testing.T) {
	root := dirs(t, "mods/a/", "mods/b/", "mods/c/", "mods/notes.md", "other/")
	env := clitest.New(t)
	for k, v := range map[string]string{
		"GITHUB_ACTIONS": "true", "GITHUB_JOB": "check", "GITHUB_RUN_NUMBER": "212", "GITHUB_SHA": "abc123",
		"GITHUB_REF_NAME": "development", "TF_INPUT": "1",
	} {
		env.Set(k, v)
	}
	rep := filepath.Join(env.Dir(), "bh.json")
	env.On("terraform", clitest.Reply{Script: `
env | grep '^TF_' | sort > "$HOME/env-$(basename "$(pwd)")"
case "$(pwd)" in */b) echo "Failure! 1 passed, 1 failed."; exit 1 ;; esac
echo "Success! 2 passed, 0 failed."`})

	// Every directory runs, even after b fails; repeats run once.
	r := env.Run(Command(), "run", "--report", rep, "-C", root, "--each", "mods/*", "--each", "mods/a", "--", "terraform", "test")
	env.Expect(r, 1)
	a, b, c := filepath.Join(root, "mods/a"), filepath.Join(root, "mods/b"), filepath.Join(root, "mods/c")
	for _, want := range []string{
		"::group::" + a + ": terraform test: ok in ",
		"==> " + b + ": terraform test: FAILED (exit 1) in ",
		" (1 passed, 1 failed)\n    Failure! 1 passed, 1 failed.\n",
		"::group::" + c + ": terraform test: ok in ",
		"terraform test failed in 1 of 3 directories:\n  " + b + "\n",
	} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
	// In CI bh adds the automation variables that aren't already set.
	if got := read(t, filepath.Join(env.Dir(), "env-a")); got != "TF_INPUT=1\nTF_IN_AUTOMATION=1\n" {
		t.Errorf("environment in CI:\n%s", got)
	}

	recs := readReport(t, rep)
	if len(recs) != 3 {
		t.Fatalf("records: %+v", recs)
	}
	if recs[0].RunID == "" || recs[1].RunID != recs[0].RunID || recs[2].RunID != recs[0].RunID {
		t.Errorf("an --each run's records don't share a run_id: %q %q %q", recs[0].RunID, recs[1].RunID, recs[2].RunID)
	}
	for i, want := range []struct {
		dir     string
		outcome string
		failed  int
	}{{a, report.OK, 0}, {b, report.Failed, 1}, {c, report.OK, 0}} {
		got := recs[i]
		if got.Dir != want.dir || got.Outcome != want.outcome || got.Summary["failed"] != want.failed ||
			got.CI == nil || got.CI.Platform != ci.GitHub || got.CI.Job != "check" || got.CI.Commit != "abc123" {
			t.Errorf("record %d: %+v (ci %+v)", i, got, got.CI)
		}
	}

	// All passing: one closing line, exit 0. Quiet keeps output out.
	env.On("make", clitest.Reply{Stdout: "built\n"})
	r = env.Run(Command(), "run", "-q", "-C", root, "--each", "mods/[ac]", "--", "make")
	env.Expect(r, 0)
	if strings.Contains(r.Stderr, "built") || !strings.Contains(r.Stderr, "==> make: ok in all 2 directories\n") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}

	// No directory matches: a check that ran nowhere hasn't passed.
	r = env.Run(Command(), "run", "-C", root, "--each", "nothing/*", "--", "make")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "no directories match --each nothing/*") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	env.Expect(env.Run(Command(), "run", "--each", "[", "--", "make"), 2)
}

func TestRunPlanChanges(t *testing.T) {
	root := dirs(t, "a/", "b/", "c/")
	env := clitest.New(t)
	rep := filepath.Join(env.Dir(), "bh.json")
	// a has changes, b none, c fails.
	env.On("terraform", clitest.Reply{Script: `
case "$(pwd)" in
*/a) echo "Plan: 1 to add, 0 to change, 0 to destroy."; exit 2 ;;
*/b) echo "No changes."; exit 0 ;;
*/c) echo "Error: Invalid reference"; exit 1 ;;
esac`})

	// -detailed-exitcode's 2 is "changes", not a failure, and bh exits 2
	// as terraform does.
	r := env.Run(Command(), "run", "--report", rep, "-C", filepath.Join(root, "a"), "--", "terraform", "plan", "-detailed-exitcode")
	env.Expect(r, 2)
	if !strings.Contains(r.Stderr, "==> terraform plan: changes in ") || !strings.Contains(r.Stderr, "(1 to add, 0 to change, 0 to destroy)") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	recs := readReport(t, rep)
	if recs[0].Outcome != report.Changes || recs[0].ExitCode != 2 || recs[0].Summary["add"] != 1 {
		t.Errorf("record: %+v", recs[0])
	}
	// Without the flag, 2 is a failure like any other code.
	env.Expect(env.Run(Command(), "run", "--report", rep, "-C", filepath.Join(root, "a"), "--", "terraform", "plan"), 2)
	if recs = readReport(t, rep); recs[1].Outcome != report.Failed || recs[1].RunID == recs[0].RunID {
		t.Errorf("record: %+v", recs[1])
	}

	// Across directories: 2 when some have changes and none failed, with
	// the list; 1 when any failed.
	r = env.Run(Command(), "run", "-q", "-C", root, "--each", "[ab]", "--", "terraform", "plan", "-detailed-exitcode")
	env.Expect(r, 2)
	if !strings.Contains(r.Stderr, "==> terraform plan: changes in 1 of 2 directories:\n  "+filepath.Join(root, "a")+"\n") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	r = env.Run(Command(), "run", "-q", "-C", root, "--each", "*", "--", "terraform", "plan", "-detailed-exitcode")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "terraform plan failed in 1 of 3 directories:\n  "+filepath.Join(root, "c")+"\n") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

func TestRunSignal(t *testing.T) {
	env := clitest.New(t)
	rep := filepath.Join(env.Dir(), "bh.json")
	env.On("make", clitest.Reply{Script: `kill -TERM $$`})
	r := env.Run(Command(), "run", "--report", rep, "--", "make")
	env.Expect(r, 143)
	if !strings.Contains(r.Stderr, "==> make: FAILED (exit 143, SIGTERM) in ") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	if recs := readReport(t, rep); recs[0].ExitCode != 143 || recs[0].Signal != "SIGTERM" || recs[0].Outcome != report.Failed {
		t.Errorf("record: %+v", recs[0])
	}
}

func TestRunReportError(t *testing.T) {
	env := clitest.New(t)
	notes := filepath.Join(env.Dir(), "notes.json")
	os.WriteFile(notes, []byte("my notes"), 0o644)
	env.On("make", clitest.Reply{})

	// The command passed but its record was lost: bh says so and fails.
	r := env.Run(Command(), "run", "--report", notes, "--", "make")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "isn't a bh report") || read(t, notes) != "my notes" {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	root := dirs(t, "a/")
	env.Expect(env.Run(Command(), "run", "--report", notes, "-C", root, "--each", "*", "--", "make"), 1)
}

func TestRunUsage(t *testing.T) {
	env := clitest.New(t)
	for _, args := range [][]string{
		{"run", "terraform", "test"},
		{"run", "--"},
		{"run", "-q", "-v", "--", "make"},
	} {
		r := env.Run(Command(), args...)
		env.Expect(r, 2)
	}
	r := env.Run(Command(), "run", "terraform", "test")
	if !strings.Contains(r.Stderr, "put the command after --") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

// valsFile writes a --vals file and a fake vals that reads it as out.
func valsFile(t *testing.T, env *clitest.Env, content, out string) string {
	t.Helper()
	path := filepath.Join(env.Dir(), "env.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	env.On("vals", clitest.Reply{Stdout: "Version: 0.54.0\n"}, "version")
	env.On("vals", clitest.Reply{Stdout: out}, "eval -f "+path+" -o json")
	return path
}

func TestRunVals(t *testing.T) {
	root := dirs(t, "a/", "b/")
	env := clitest.New(t)
	rep := filepath.Join(env.Dir(), "bh.json")
	env.Set("LOG_LEVEL", "debug")
	file := valsFile(t, env, "DB_PASSWORD: ref+openbao://secret/shop/db#/password\nPIN: ref+awsssm://shop/pin\nLOG_LEVEL: info\n",
		`{"DB_PASSWORD":"hunter2","PIN":"12","LOG_LEVEL":"info"}`)
	env.On("migrate", clitest.Reply{Script: `echo "$DB_PASSWORD $PIN $LOG_LEVEL" >> "$HOME/saw"`, Exit: 7})

	// In two directories: read once, and given to both.
	r := env.Run(Command(), "run", "--report", rep, "--vals", file, "--allow-weak", "DB_PASSWORD", "--allow-weak", "PIN", "-C", root, "--each", "*", "--", "migrate")
	env.Expect(r, 1)
	if got := read(t, filepath.Join(env.Dir(), "saw")); got != "hunter2 12 info\nhunter2 12 info\n" {
		t.Errorf("the command saw %q", got)
	}
	for _, want := range []string{"==> secrets: ok in ", " (1 awsssm, 1 openbao)\n", "already set, and replaced by " + file + ": LOG_LEVEL\n",
		"the output of migrate isn't shown, as it could hold a secret\n", "a: migrate: FAILED (exit 7)"} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
	recs := readReport(t, rep)
	if len(recs) != 3 {
		t.Fatalf("records: %+v", recs)
	}
	got := recs[0]
	if got.Name != "secrets" || got.Outcome != report.OK || got.RunID != recs[1].RunID || got.Secrets == nil ||
		!reflect.DeepEqual(*got.Secrets, report.Secrets{Variables: []string{"DB_PASSWORD", "LOG_LEVEL", "PIN"}, ValsVersion: "0.54.0"}) ||
		!reflect.DeepEqual(got.Summary, map[string]int{"openbao": 1, "awsssm": 1}) {
		t.Errorf("the secrets' record: %+v", got)
	}
	if recs[1].Name != "migrate" || recs[1].ExitCode != 7 || recs[1].Secrets != nil {
		t.Errorf("the command's record: %+v", recs[1])
	}
	if got := read(t, rep); strings.Contains(got, "shop/db") {
		t.Errorf("the report has an address:\n%s", got)
	}
}

// TestRunValsShowsNoOutput has a command print its secrets in many forms,
// one of them as a summary bh would otherwise show. Rather than look for each
// form, it checks that what bh prints is the same, apart from durations, as
// for a command that prints nothing.
func TestRunValsShowsNoOutput(t *testing.T) {
	leak := `
echo "$S $PIN"; echo "$S" >&2
printf %s "$S" | base64; printf %s "$S" | od -An -tx1; printf %s "$S" | rev 2>/dev/null
printf %s "$S" | tr a-z A-Z; printf %s "$S" | sed 's/./& /g'; printf '%s\n' "$S" | fold -w 3
echo "Plan: $PIN to add, 1 $S."
env; set -x; : "$S"; set +x
for f in "$GITHUB_STEP_SUMMARY" "$GITHUB_ENV" "$GITHUB_OUTPUT" "$GITHUB_STATE"; do [ -z "$f" ] || echo "$S" >> "$f"; done
`
	durations := regexp.MustCompile(`in \d+\.\ds`)
	for _, platform := range []string{"", "GITHUB_ACTIONS", "GITLAB_CI"} {
		for _, args := range [][]string{nil, {"--quiet"}} {
			for _, exit := range []int{0, 2, 3} {
				var shown []string
				for _, script := range []string{leak, ":"} {
					env := clitest.New(t)
					if platform != "" {
						env.Set(platform, "true")
					}
					page := filepath.Join(env.Dir(), "page")
					for _, name := range []string{"GITHUB_STEP_SUMMARY", "GITHUB_ENV", "GITHUB_OUTPUT", "GITHUB_STATE"} {
						env.Set(name, page)
					}
					env.Set("BH_REPORT", filepath.Join(env.Dir(), "bh.json"))
					file := valsFile(t, env, "S: ref+openbao://a/b#/c\nPIN: ref+openbao://a/b#/d\n", `{"S":"hunterx","PIN":"94817"}`)
					env.On("terraform", clitest.Reply{Script: script, Exit: exit})
					argv := append(append([]string{"run", "--vals", file, "--allow-weak", "S", "--allow-weak", "PIN"}, args...), "--", "terraform", "plan", "-detailed-exitcode")
					r := env.Run(Command(), argv...)
					env.Expect(r, exit)
					if got := read(t, page); got != "" {
						t.Errorf("written to GitHub's files: %q", got)
					}
					rec := readReport(t, filepath.Join(env.Dir(), "bh.json"))[1]
					if rec.Summary != nil || rec.Error != "" {
						t.Errorf("record: %+v", rec)
					}
					shown = append(shown, strings.ReplaceAll(durations.ReplaceAllString(r.Stdout+r.Stderr, "in X"), env.Dir(), "HOME"))
				}
				if shown[0] != shown[1] {
					t.Errorf("%s %v exit %d: the command's output shows:\n%s\nwant:\n%s", platform, args, exit, shown[0], shown[1])
				}
			}
		}
	}
}

// TestRunValsMessages has a command fail after printing some of the listed
// messages, next to its secrets.
func TestRunValsMessages(t *testing.T) {
	durations := regexp.MustCompile(`in \d+\.\ds`)
	run := func(list, script string, exit int) (string, report.Record) {
		t.Helper()
		env := clitest.New(t)
		rep, known := filepath.Join(env.Dir(), "bh.json"), filepath.Join(env.Dir(), "known.txt")
		os.WriteFile(known, []byte(list), 0o600)
		file := valsFile(t, env, "S: ref+openbao://a/b#/c\nURL: pg://u:ref+openbao://a/b#/d+@h/x\n", `{"S":"Hunter2","URL":"pg://u:p4ssw0rd@h/x"}`)
		env.On("migrate", clitest.Reply{Script: script, Exit: exit})
		r := env.Run(Command(), "run", "--report", rep, "--vals", file, "--allow-weak", "S", "--allow-weak", "URL", "--messages", known, "--", "migrate")
		env.Expect(r, exit)
		recs := readReport(t, rep)
		return strings.ReplaceAll(durations.ReplaceAllString(r.Stdout+r.Stderr, "in X"), env.Dir(), "HOME"), recs[len(recs)-1]
	}

	// In the order they came, from both streams, and nothing else of the output.
	script := `echo "== step 2: backfill ($S)"; sleep 0.1; echo "pq: $URL: connection refused" >&2; sleep 0.1; echo "step 2: backfill"`
	out, rec := run("# steps\nconnection refused\nstep 1: schema\n\nstep 2: backfill\n", script, 3)
	if !strings.HasSuffix(out, "==> migrate: FAILED (exit 3) in X\n    its output had \"step 2: backfill\", \"connection refused\"\n") {
		t.Errorf("output:\n%s", out)
	}
	if !reflect.DeepEqual(rec.Messages, []string{"step 2: backfill", "connection refused"}) {
		t.Errorf("record: %+v", rec)
	}
	// A pass says nothing about them.
	if out, rec = run("connection refused\n", script, 0); strings.Contains(out, "its output had") || rec.Messages != nil {
		t.Errorf("a pass: %+v\n%s", rec, out)
	}

	// A guess at a secret looks the same whether it's right or wrong, on its
	// own in the list or not, though the command prints the secret.
	leak := `echo "$S $URL"; env`
	for _, rest := range []string{"", "never printed\n"} {
		wrong, _ := run(rest+"Wrong99\n", leak, 3)
		if !strings.Contains(wrong, "its output had none of the known messages\n") {
			t.Errorf("output:\n%s", wrong)
		}
		for _, guess := range []string{"Hunter2", "hunter2", "S=Hunter2", "Hunter", "p4ssw0rd", "u:p4ssw0rd@", "4ssw0rd"} {
			if got, rec := run(rest+guess+"\n", leak, 3); got != wrong || rec.Messages != nil {
				t.Errorf("the guess %q shows: %+v\n%s", guess, rec, got)
			}
		}
	}
}

func TestRunValsWeak(t *testing.T) {
	env := clitest.New(t)
	rep := filepath.Join(env.Dir(), "bh.json")
	file := valsFile(t, env, "PW: ref+openbao://a/b#/c\nPIN: ref+openbao://a/b#/d\nKEY: ref+openbao://a/b#/e\nMODE: dev\n",
		`{"PW":"changeme-1234","PIN":"94817","KEY":"q8Vz-Tm3k-Yw6r","MODE":"dev"}`)
	env.On("migrate", clitest.Reply{})
	run := func(args ...string) clitest.Result {
		return env.Run(Command(), append(append([]string{"run", "--report", rep, "--vals", file}, args...), "--", "migrate")...)
	}

	// The weak ones are named, without saying why; a setting isn't a secret.
	r := run()
	env.Expect(r, 1)
	const want = "below the minimum for a secret: PIN, PW; what that is: https://"
	if !strings.Contains(r.Stderr, want) || !strings.Contains(r.Stderr, "so migrate didn't start") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	if rec := readReport(t, rep)[0]; rec.Outcome != report.Failed || !strings.HasPrefix(rec.Error, want) {
		t.Errorf("record: %+v", rec)
	}
	// An exception is for its own variable only, and has to be one.
	r = run("--allow-weak", "PIN")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "below the minimum for a secret: PW;") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	env.Expect(run("--allow-weak", "PIN", "--allow-weak", "PW", "--allow-weak", "MODE"), 1)
	env.MustNotCall("migrate")
	env.Expect(run("--allow-weak", "PIN", "--allow-weak", "PW"), 0)
	env.MustCall("migrate")
}

// TestRunValsStopped: stopping bh shows a captured command's output at once,
// but never one that got secrets.
func TestRunValsStopped(t *testing.T) {
	env := clitest.New(t)
	file := valsFile(t, env, "S: ref+openbao://a/b#/c\n", `{"S":"q8Vz-Tm3k-Yw6r"}`)
	env.On("migrate", clitest.Reply{Script: fmt.Sprintf(
		`trap 'echo "saved $S"; exit 7' TERM; echo "$S"; kill -TERM %d; while :; do sleep 0.05; done`, os.Getpid())})
	t.Setenv("GITHUB_ACTIONS", "true") // so that output would be captured
	ctx, stop := execx.WithSignals(context.Background())
	defer stop()
	cmd := Command()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	oldOut, oldErr := execx.Stdout, execx.Stderr
	execx.Stdout, execx.Stderr = &out, &out
	defer func() { execx.Stdout, execx.Stderr = oldOut, oldErr }()
	cmd.SetArgs([]string{"--vals", file, "--", "migrate"})
	if err := cmd.ExecuteContext(ctx); err == nil || err.Error() != "stopped: got SIGTERM" {
		t.Errorf("err = %v", err)
	}
	if !strings.Contains(out.String(), "==> migrate: told to stop (the job was cancelled or timed out; got SIGTERM)") || !strings.Contains(out.String(), "==> migrate: FAILED (exit 7)") {
		t.Errorf("output:\n%s", out.String())
	}
	if strings.Contains(out.String(), "q8Vz") || strings.Contains(out.String(), "saved") {
		t.Errorf("the command's output is shown:\n%s", out.String())
	}
}

func TestRunValsFails(t *testing.T) {
	env := clitest.New(t)
	rep := filepath.Join(env.Dir(), "bh.json")
	env.On("migrate", clitest.Reply{})
	file := filepath.Join(env.Dir(), "env.yaml")
	os.WriteFile(file, []byte("X: ref+openbao://secret/a#/b\n"), 0o600)
	run := func() clitest.Result {
		return env.Run(Command(), "run", "--report", rep, "--vals", file, "--", "migrate")
	}

	// No vals; vals fails, quoting a secret; a secret is empty. Each time the
	// command doesn't start.
	env.Expect(run(), 1)
	env.On("vals", clitest.Reply{Stdout: "hunter2", Stderr: "expand openbao://secret/a#/b: cannot unmarshal !!str `hunter2` as yaml\n", Exit: 1, Once: true}, "eval")
	r := run()
	env.Expect(r, 1)
	if strings.Contains(r.Stdout+r.Stderr, "hunter2") || !strings.Contains(r.Stderr, "X (openbao): the secret has no keys") ||
		!strings.Contains(r.Stderr, "can't use the secrets in "+file+", so migrate didn't start") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	env.On("vals", clitest.Reply{Stdout: `{"X":""}`}, "eval")
	env.Expect(run(), 1)
	env.MustNotCall("migrate")

	recs := readReport(t, rep)
	if len(recs) != 3 {
		t.Fatalf("records: %+v", recs)
	}
	if recs[0].Outcome != report.Error || recs[0].ExitCode != 127 || !strings.Contains(recs[0].Error, "install it from") {
		t.Errorf("without vals: %+v", recs[0])
	}
	if recs[1].Outcome != report.Failed || recs[1].ExitCode != 1 || !strings.HasPrefix(recs[1].Error, "X (openbao): ") {
		t.Errorf("vals failed: %+v", recs[1])
	}
	if recs[2].Outcome != report.Failed || recs[2].Error != "X: the secret is empty" {
		t.Errorf("an empty secret: %+v", recs[2])
	}

	// An unset variable for the file's name doesn't run without the secrets,
	// and -v can't ask for the output.
	env.Expect(env.Run(Command(), "run", "--vals", "", "--", "migrate"), 2)
	env.Expect(env.Run(Command(), "run", "-v", "--vals", file, "--", "migrate"), 2)
	env.Expect(env.Run(Command(), "run", "--messages", file, "--", "migrate"), 2)
	env.Expect(env.Run(Command(), "run", "--allow-weak", "X", "--", "migrate"), 2)
	env.Expect(env.Run(Command(), "run", "--grace", "0s", "--", "migrate"), 2)
	env.Expect(env.Run(Command(), "run", "--vals", file, "--messages", "", "--", "migrate"), 2)
	env.Expect(env.Run(Command(), "run", "--vals", file, "--messages", "nosuchfile", "--", "migrate"), 1)
	env.MustNotCall("migrate")
}
