// Package run is `bh run`: it runs any command unchanged and adds what bh
// puts around a wrapped tool (decision 004): a step line with its duration,
// a JSON report record, the same command across directories, and
// automation defaults for the tools bh knows.
//
// The command after `--` gets its own arguments, environment, stdin and,
// without --each, exit code. [Summaries] holds the tools whose output bh
// recognises; [AutomationEnv] the environment bh adds for them in CI.
package run

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/ci"
	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
	"github.com/ccn8-caleb/build-helpers/internal/report"
	"github.com/ccn8-caleb/build-helpers/internal/steps"
	"github.com/ccn8-caleb/build-helpers/internal/version"
)

// options are bh run's own flags.
type options struct {
	each           []string
	reportFile     string
	chdir, name    string
	quiet, verbose bool
}

// Command returns the `bh run` command.
func Command() *cobra.Command {
	var o options
	cmd := &cobra.Command{
		Use:   "run [flags] -- COMMAND [ARG...]",
		Short: "Run any command unchanged, timed and reported, in one directory or many",
		Long: "Run COMMAND with its own arguments, environment and stdin, and report how it went: a\n" +
			"step line with its duration, and with --report a JSON record (decision 004). Everything\n" +
			"after -- belongs to the command, so bh's flags never clash with the tool's.\n\n" +
			"Without --each, bh run exits with the command's own exit code (128 plus the signal's\n" +
			"number if a signal ended it, as in a shell). With --each it runs the command in every\n" +
			"matching directory, even after one fails, then exits 1 if any failed; each directory's\n" +
			"result is in its own step line and record.\n\n" +
			"terraform and tofu plan -detailed-exitcode exit 2 when the plan has changes: bh shows\n" +
			"that as \"changes\" rather than a failure, and exits 2 too (with --each, when any\n" +
			"directory has changes and none failed).\n\n" +
			"On a terminal the command's output streams as usual, prompts included. In CI each run is\n" +
			"a status line, with the output in a collapsed group on GitHub, or in full when it fails;\n" +
			"-v streams it and --quiet keeps only the status lines and failures.\n\n" +
			"For terraform and tofu in CI, bh sets TF_IN_AUTOMATION=1 and TF_INPUT=0 unless they're\n" +
			"already set. When bh recognises a tool's summary (terraform test, plan and apply), it's\n" +
			"added to the status line and the record.",
		Example: "  bh run -- terraform test -filter=tests/eks.tftest.hcl -verbose\n" +
			"  bh run --each 'modules/*/*' --report bh-report.json -- terraform test\n" +
			"  bh run -C infra --name plan -- terraform plan -out tfplan\n" +
			"  bh run -- kubectl rollout status deploy/api -n prod",
		Args: cobra.ArbitraryArgs,
		ValidArgsFunction: func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
			return nil, cobra.ShellCompDirectiveDefault
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.ArgsLenAtDash() != 0 || len(args) == 0 {
				return cli.Usagef("put the command after --, e.g. bh run -- terraform test\nRun '%s --help' for usage.", cmd.CommandPath())
			}
			if o.quiet && o.verbose {
				return cli.Usagef("--quiet and -v can't be used together")
			}
			return o.run(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr(), args)
		},
	}
	f := cmd.Flags()
	f.StringArrayVar(&o.each, "each", nil, "run the command in every directory matching this glob pattern (repeatable)")
	_ = cmd.RegisterFlagCompletionFunc("each", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return nil, cobra.ShellCompDirectiveFilterDirs
	})
	f.StringVar(&o.reportFile, "report", "", "add a JSON record of each run to this report file")
	cli.FlagEnv(cmd, "report", "BH_REPORT")
	_ = cmd.MarkFlagFilename("report", "json")
	f.StringVarP(&o.chdir, "chdir", "C", "", "run in this directory; --each patterns are relative to it")
	_ = cmd.MarkFlagDirname("chdir")
	f.StringVar(&o.name, "name", "", "the step's name in status lines and records (default: the command's leading words)")
	_ = cmd.RegisterFlagCompletionFunc("name", cobra.NoFileCompletions)
	f.BoolVarP(&o.quiet, "quiet", "q", false, "only status lines, and a failed run's output")
	f.BoolVarP(&o.verbose, "verbose", "v", false, "stream the command's output, in CI too")
	return cmd
}

// run runs argv once, or in each --each directory, and turns the outcome
// into bh's exit code.
func (o options) run(ctx context.Context, stdin io.Reader, stderr io.Writer, argv []string) error {
	env := ci.Detect(nil)
	name := o.name
	if name == "" {
		name = report.Name(argv)
	}
	r := steps.Reporter{W: stderr, Mode: o.mode(env)}
	base := o.chdir
	if base == "" {
		base = "."
	}

	dirs := []string{base}
	if len(o.each) > 0 {
		var err error
		if dirs, err = matchDirs(base, o.each); err != nil {
			return err
		}
	}

	runID := newRunID()
	var failed, changed []string
	var reportErr error
	lastCode := 0
	for _, dir := range dirs {
		stepName := name
		if len(o.each) > 0 {
			stepName = dir + ": " + name
		}
		rec := runOne(ctx, r, env, stdin, stepName, name, dir, argv)
		rec.RunID = runID
		switch rec.Outcome {
		case report.OK:
		case report.Changes:
			changed = append(changed, dir)
			lastCode = rec.ExitCode
		default:
			failed = append(failed, dir)
		}
		if rec.Outcome == report.Failed || rec.Outcome == report.Error {
			lastCode = rec.ExitCode
		}
		if o.reportFile != "" && reportErr == nil {
			if err := report.Append(o.reportFile, rec); err != nil {
				reportErr = err
				fmt.Fprintf(stderr, "bh run: %v\n", err)
			}
		}
		if ctx.Err() != nil {
			return cli.Failf("stopped: %v", ctx.Err())
		}
	}

	if len(o.each) == 0 {
		switch {
		case len(failed) > 0:
			return &cli.ExitError{Code: lastCode}
		case reportErr != nil:
			return &cli.ExitError{Code: 1}
		case lastCode != 0:
			return &cli.ExitError{Code: lastCode} // changes: the tool's own code
		}
		return nil
	}
	if len(failed) > 0 {
		return cli.Failf("%s failed in %d of %d directories:\n  %s", name, len(failed), len(dirs), strings.Join(failed, "\n  "))
	}
	if reportErr != nil {
		return &cli.ExitError{Code: 1}
	}
	if len(changed) > 0 {
		// The tool's own "changes" code, as for one directory.
		fmt.Fprintf(stderr, "==> %s: changes in %d of %d directories:\n  %s\n", name, len(changed), len(dirs), strings.Join(changed, "\n  "))
		return &cli.ExitError{Code: lastCode}
	}
	fmt.Fprintf(stderr, "==> %s: ok in all %d directories\n", name, len(dirs))
	return nil
}

// mode is how the runs are shown: as asked, else streamed on a terminal
// (so prompts work) and as status lines in CI.
func (o options) mode(env ci.Env) steps.Mode {
	switch {
	case o.verbose:
		return steps.Verbose
	case o.quiet:
		return steps.Quiet
	case env.Platform == ci.Local:
		return steps.Verbose
	}
	return steps.ModeFor(false, env)
}

// runOne runs argv in dir as one step and returns its record. stdin is
// bh's own (os.Stdin outside tests), so the command reads it directly.
func runOne(ctx context.Context, r steps.Reporter, env ci.Env, stdin io.Reader, stepName, name, dir string, argv []string) report.Record {
	words, omitted := report.CommandWords(argv)
	rec := report.Record{
		Name: name, Command: words, OmittedArgs: omitted, Dir: dir,
		Started: time.Now().UTC().Truncate(time.Second), BhVersion: version.Version, BhBuild: buildID(version.Build()),
		CI: report.CIOf(env),
	}
	summarize := Summaries(argv)
	var note map[string]int
	res := r.RunTimed(stepName, PassCodes(argv), func(out string) string {
		note = summarize(out)
		return FormatSummary(note)
	}, func() error {
		path, err := exec.LookPath(argv[0])
		if err != nil {
			return &startError{fmt.Errorf("%s: not found on PATH", argv[0])}
		}
		c := exec.CommandContext(ctx, path, argv[1:]...)
		c.Args[0] = argv[0]
		c.Dir = dir
		c.Env = append(os.Environ(), AutomationEnv(argv, env, os.LookupEnv)...)
		c.Stdin, c.Stdout, c.Stderr = stdin, execx.Stdout, execx.Stderr
		if err := c.Start(); err != nil {
			return &startError{err}
		}
		return c.Wait()
	})
	rec.DurationMS = res.Duration.Milliseconds()
	rec.Summary = note
	var start *startError
	switch {
	case errors.As(res.Err, &start):
		rec.Outcome, rec.ExitCode, rec.Error = report.Error, 127, start.Error()
	case res.Status == "ok":
		rec.Outcome = report.OK
	case res.Passed():
		rec.Outcome, rec.ExitCode = report.Changes, res.ExitCode()
	default:
		rec.Outcome, rec.ExitCode, rec.Signal = report.Failed, res.ExitCode(), res.Signal()
	}
	return rec
}

// PassCodes are the non-zero exit codes of argv that bh counts as passing,
// with the word its status line shows: 2 is "changes" for terraform and
// tofu plan with -detailed-exitcode, which exits 1 for errors and 2 when
// the plan has changes.
func PassCodes(argv []string) map[int]string {
	if p := program(argv); (p == "terraform" || p == "tofu") && subcommand(argv) == "plan" {
		for _, a := range argv[1:] {
			if a == "-detailed-exitcode" || a == "--detailed-exitcode" {
				return map[int]string{2: report.Changes}
			}
		}
	}
	return nil
}

// newRunID returns a random ID shared by the records of one bh run.
func newRunID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// buildID is a record's bh_build: the short commit, marked when the build
// had uncommitted changes, or the release tag when that's all there is.
func buildID(b version.BuildInfo) string {
	switch {
	case b.Revision == "":
		return b.Release
	case len(b.Revision) > 12:
		b.Revision = b.Revision[:12]
	}
	if b.Modified {
		return b.Revision + "-modified"
	}
	return b.Revision
}

// startError is a command that couldn't be started.
type startError struct{ err error }

func (e *startError) Error() string { return e.err.Error() }

// matchDirs expands the --each patterns under base into a sorted list of
// directories without repeats. Matching nothing is an error: a check that
// runs in no directory can't pass by accident.
func matchDirs(base string, patterns []string) ([]string, error) {
	seen := map[string]bool{}
	var dirs []string
	for _, p := range patterns {
		matches, err := filepath.Glob(filepath.Join(base, p))
		if err != nil {
			return nil, cli.Usagef("--each %q: %v", p, err)
		}
		for _, m := range matches {
			if fi, err := os.Stat(m); err == nil && fi.IsDir() && !seen[m] {
				seen[m] = true
				dirs = append(dirs, m)
			}
		}
	}
	if len(dirs) == 0 {
		return nil, cli.Failf("no directories match --each %s", strings.Join(patterns, " "))
	}
	sort.Strings(dirs)
	return dirs, nil
}

// program is a command's program name, without its directory.
func program(argv []string) string { return filepath.Base(argv[0]) }

// subcommand is the first argument that isn't a flag, or "".
func subcommand(argv []string) string {
	for _, a := range argv[1:] {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}

// AutomationEnv is the environment bh adds for a known tool in CI, leaving
// out any variable that's already set (lookup is os.LookupEnv). Outside CI
// it adds nothing, so a run on a terminal behaves like the tool on its own.
// For terraform and tofu: TF_IN_AUTOMATION=1, which drops the "next steps"
// hints written for people, and TF_INPUT=0, so a missing variable fails
// instead of waiting for a prompt nobody answers.
func AutomationEnv(argv []string, env ci.Env, lookup func(string) (string, bool)) []string {
	if env.Platform == ci.Local {
		return nil
	}
	var add []string
	switch program(argv) {
	case "terraform", "tofu":
		for _, kv := range []string{"TF_IN_AUTOMATION=1", "TF_INPUT=0"} {
			k, _, _ := strings.Cut(kv, "=")
			if _, set := lookup(k); !set {
				add = append(add, kv)
			}
		}
	}
	return add
}

// Summaries returns the function that reads argv's tool output into
// counts, for the tools and subcommands bh recognises; for any other
// command it returns one that finds nothing. The counts come from the
// tool's human-readable summary line, so a run that changes the output
// format (terraform's -json) has none.
//
//   - terraform test: "Success! 3 passed, 0 failed." gives passed, failed
//     (and skipped, when terraform prints it).
//   - terraform plan: "Plan: 1 to add, 0 to change, 2 to destroy." gives
//     add, change, destroy; "No changes." gives zeros.
//   - terraform apply and destroy: "Apply complete! Resources: 1 added,
//     0 changed, 0 destroyed." gives added, changed, destroyed.
func Summaries(argv []string) func(out string) map[string]int {
	parse := summaryParser(argv)
	if parse == nil {
		return func(string) map[string]int { return nil }
	}
	return func(out string) map[string]int { return parse(ansi.ReplaceAllString(out, "")) }
}

// summaryParser picks the parser for argv's tool and subcommand, or nil.
func summaryParser(argv []string) func(out string) map[string]int {
	if p := program(argv); p != "terraform" && p != "tofu" {
		return nil
	}
	switch subcommand(argv) {
	case "test":
		return lastMatch(testLine)
	case "plan":
		return func(out string) map[string]int {
			if m := lastMatch(planLine)(out); m != nil {
				return m
			}
			if strings.Contains(out, "No changes.") {
				return map[string]int{"add": 0, "change": 0, "destroy": 0}
			}
			return nil
		}
	case "apply", "destroy":
		return lastMatch(applyLine)
	}
	return nil
}

var (
	// ansi matches terminal colour and style codes: terraform colours its
	// output unless -no-color is given, CI included.
	ansi      = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	testLine  = regexp.MustCompile(`(?m)^\s*(?:Success|Failure)! (.+?)\.?\s*$`)
	planLine  = regexp.MustCompile(`(?m)^\s*Plan: (.+?)\.?\s*$`)
	applyLine = regexp.MustCompile(`(?m)^\s*(?:Apply|Destroy) complete! Resources: (.+?)\.?\s*$`)
	countPart = regexp.MustCompile(`^(\d+) (?:to )?([a-z]+)$`)
)

// lastMatch reads the last line matching re as "N word, N word" counts.
func lastMatch(re *regexp.Regexp) func(string) map[string]int {
	return func(out string) map[string]int {
		all := re.FindAllStringSubmatch(out, -1)
		if len(all) == 0 {
			return nil
		}
		counts := map[string]int{}
		for _, part := range strings.Split(all[len(all)-1][1], ", ") {
			m := countPart.FindStringSubmatch(strings.TrimSpace(part))
			if m == nil {
				return nil
			}
			n, _ := strconv.Atoi(m[1])
			counts[m[2]] = n
		}
		return counts
	}
}

// FormatSummary prints counts for a status line in a fixed order: the
// order terraform prints them, then any others alphabetically.
func FormatSummary(counts map[string]int) string {
	if len(counts) == 0 {
		return ""
	}
	order := []string{"passed", "failed", "skipped", "add", "change", "destroy", "added", "changed", "destroyed"}
	var keys []string
	seen := map[string]bool{}
	for _, k := range order {
		if _, ok := counts[k]; ok {
			keys, seen[k] = append(keys, k), true
		}
	}
	var rest []string
	for k := range counts {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	keys = append(keys, rest...)
	parts := make([]string, len(keys))
	for i, k := range keys {
		switch k {
		case "add", "change", "destroy":
			parts[i] = fmt.Sprintf("%d to %s", counts[k], k)
		default:
			parts[i] = fmt.Sprintf("%d %s", counts[k], k)
		}
	}
	return strings.Join(parts, ", ")
}
