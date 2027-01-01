// Package run is `bh run`: it runs any command unchanged and adds what bh
// puts around a wrapped tool (decision 004): a step line with its duration,
// a JSON report record, the same command across directories, and
// automation defaults for the tools bh knows.
//
// The command after `--` gets its own arguments, environment, stdin and,
// without --each, exit code. The running and recording are
// [runner.Runner]'s, shared with the bh terraform commands.
package run

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/ci"
	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/internal/report"
	"github.com/ccn8-caleb/build-helpers/internal/runner"
	"github.com/ccn8-caleb/build-helpers/internal/secrets"
	"github.com/ccn8-caleb/build-helpers/internal/steps"
)

// options are bh run's own flags.
type options struct {
	each           []string
	reportFile     string
	chdir, name    string
	vals, messages string
	allowWeak      []string
	grace          time.Duration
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
			"-v streams it and --quiet keeps only the status lines and failures. Once a command has\n" +
			"run for 30 seconds or written 1 MB, its output is shown as it comes (not with --quiet).\n\n" +
			"When bh is stopped (Ctrl-C, a cancelled job), it tells COMMAND to stop and lets it finish\n" +
			"safely, for as long as it keeps writing output. After a minute of silence, or --grace,\n" +
			"bh ends it.\n\n" +
			"For terraform and tofu in CI, bh sets TF_IN_AUTOMATION=1 and TF_INPUT=0 unless they're\n" +
			"already set. When bh recognises a tool's summary (terraform test, plan and apply), it's\n" +
			"added to the status line and the record.\n\n" +
			"--vals FILE gives COMMAND secrets from OpenBao, AWS, Azure and other stores. FILE is a\n" +
			"vals file (https://github.com/helmfile/vals) of NAME: value lines, where a value can be\n" +
			"an address such as ref+openbao://secret/shop/db#/password. bh has vals read them, as a\n" +
			"step of its own, and sets them for COMMAND only. If one can't be read or is empty,\n" +
			"COMMAND doesn't start and bh exits 1.\n\n" +
			"With --vals, COMMAND's output isn't shown, whether it passes or fails: it could hold a\n" +
			"secret in a form nothing can recognise. Its exit code and duration still are. So give\n" +
			"--vals to the one step that needs the secrets, and do the rest in others.\n\n" +
			"A secret that's clearly too weak stops COMMAND from starting too. --allow-weak NAME\n" +
			"makes an exception for one variable, such as a PIN.\n\n" +
			"--messages FILE helps when it fails. FILE lists messages to look for, one on each line,\n" +
			"such as \"connection refused\" or the names of your script's steps. bh says which of them\n" +
			"were in the output, and nothing else of it.",
		Example: "  bh run -- terraform test -filter=tests/eks.tftest.hcl -verbose\n" +
			"  bh run --each 'modules/*/*' --report bh-report.json -- terraform test\n" +
			"  bh run -C infra --name plan -- terraform plan -out tfplan\n" +
			"  bh run -- kubectl rollout status deploy/api -n prod\n" +
			"  bh run --vals env.yaml --messages known.txt -- ./migrate.sh",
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
			if o.vals != "" && o.verbose {
				return cli.Usagef("-v can't be used with --vals, which doesn't show the command's output")
			}
			if o.grace <= 0 {
				return cli.Usagef("--grace has to be more than 0")
			}
			if o.vals == "" && len(o.allowWeak) > 0 {
				return cli.Usagef("--allow-weak goes with --vals")
			}
			if o.vals == "" && cmd.Flags().Changed("messages") {
				return cli.Usagef("--messages goes with --vals; without it, the command's output is shown")
			}
			if o.messages == "" && cmd.Flags().Changed("messages") {
				return cli.Usagef("--messages needs a file")
			}
			if o.vals == "" && cmd.Flags().Changed("vals") {
				// An unset variable in a pipeline, say: don't run without the secrets.
				return cli.Usagef("--vals needs a file")
			}
			return o.run(cmd.Context(), cmd, args)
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
	f.StringVar(&o.vals, "vals", "", "give the command the variables and secrets in this vals file, and don't show its output")
	_ = cmd.MarkFlagFilename("vals", "yaml", "yml", "json")
	f.StringArrayVar(&o.allowWeak, "allow-weak", nil, "with --vals: accept the secret in this variable though it's weak (repeatable)")
	_ = cmd.RegisterFlagCompletionFunc("allow-weak", cobra.NoFileCompletions)
	f.StringVar(&o.messages, "messages", "", "with --vals: when the command fails, say which of the messages in this file its output had")
	_ = cmd.MarkFlagFilename("messages")
	f.DurationVar(&o.grace, "grace", runner.DefaultGrace, "when bh is stopped: end the command once it has written nothing for this long")
	_ = cmd.RegisterFlagCompletionFunc("grace", cobra.NoFileCompletions)
	f.BoolVarP(&o.quiet, "quiet", "q", false, "only status lines, and a failed run's output")
	f.BoolVarP(&o.verbose, "verbose", "v", false, "stream the command's output, in CI too")
	return cmd
}

// run runs argv once, or in each --each directory, and turns the outcome
// into bh's exit code.
func (o options) run(ctx context.Context, cmd *cobra.Command, argv []string) error {
	env := ci.Detect(nil)
	stderr := cmd.ErrOrStderr()
	name := o.name
	if name == "" {
		name = report.Name(argv)
	}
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

	r := &runner.Runner{
		Reporter: steps.Reporter{W: stderr, Mode: o.mode(env)}, Env: env, Stdin: cmd.InOrStdin(),
		ReportFile: o.reportFile, Warn: stderr, Who: cmd.CommandPath(), Grace: o.grace,
	}
	if !o.quiet {
		r.Reporter.LiveAfter, r.Reporter.LiveSize = steps.DefaultLiveAfter, steps.DefaultLiveSize
	}
	if o.vals != "" {
		if err := o.readSecrets(ctx, r, name); err != nil {
			return err
		}
	}
	var failed, changed []string
	lastCode := 0
	for _, dir := range dirs {
		stepName := name
		if len(o.each) > 0 {
			stepName = dir + ": " + name
		}
		res := r.Step(ctx, stepName, dir, runner.Command{Name: o.name, Argv: argv})
		switch {
		case res.Outcome == report.Changes:
			changed = append(changed, dir)
		case !res.Passed():
			failed = append(failed, dir)
		}
		if res.ExitCode != 0 && (len(failed) == 0 || !res.Passed()) {
			lastCode = res.ExitCode
		}
		if ctx.Err() != nil {
			return cli.Failf("stopped: %v", context.Cause(ctx))
		}
	}

	if len(o.each) == 0 {
		switch {
		case len(failed) > 0:
			return &cli.ExitError{Code: lastCode}
		case r.ReportErr() != nil:
			return &cli.ExitError{Code: 1}
		case lastCode != 0:
			return &cli.ExitError{Code: lastCode} // changes: the tool's own code
		}
		return nil
	}
	if len(failed) > 0 {
		return cli.Failf("%s failed in %d of %d directories:\n  %s", name, len(failed), len(dirs), strings.Join(failed, "\n  "))
	}
	if r.ReportErr() != nil {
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

// readSecrets reads the --vals file as a step of its own, before the
// command called name, and has r give the command what's in it and keep the
// command's output to itself. It's read once, however many directories the
// command runs in.
func (o options) readSecrets(ctx context.Context, r *runner.Runner, name string) error {
	var messages []string
	if o.messages != "" {
		var err error
		if messages, err = secrets.ReadMessages(o.messages); err != nil {
			return cli.Failf("%v", err)
		}
	}
	var set *secrets.Set
	res := r.Work("secrets", ".", secrets.Argv(o.vals), func(rec *report.Record) error {
		var err error
		if set, err = secrets.Load(ctx, o.vals); err != nil {
			return err
		}
		if err := set.CheckStrength(o.allowWeak); err != nil {
			return err
		}
		rec.Summary = set.Stores
		rec.Secrets = &report.Secrets{Variables: set.Names, ValsVersion: secrets.Version(ctx)}
		return nil
	})
	if ctx.Err() != nil {
		return cli.Failf("stopped: %v", context.Cause(ctx))
	}
	if !res.Passed() {
		return cli.Failf("can't use the secrets in %s, so %s didn't start", o.vals, name)
	}
	if names := set.Replaces(os.LookupEnv); len(names) > 0 {
		fmt.Fprintf(r.Warn, "%s: already set, and replaced by %s: %s\n", r.Who, o.vals, strings.Join(names, ", "))
	}
	fmt.Fprintf(r.Warn, "%s: the output of %s isn't shown, as it could hold a secret\n", r.Who, name)
	r.Vars, r.Withhold, r.Messages = set.Env(), true, set.Tellable(messages)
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
