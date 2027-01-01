// Package terraform holds Terraform helpers: formatting, validation and
// test runs across a repository, and plan summaries for review and policy
// gates.
package terraform

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/ci"
	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/internal/report"
	"github.com/ccn8-caleb/build-helpers/internal/runner"
	"github.com/ccn8-caleb/build-helpers/internal/steps"
)

// Command returns the `bh terraform` command group.
func Command() *cobra.Command {
	return cli.Group("terraform", "Terraform checks, tests and plan summaries", []string{"tf"},
		fmtCheckCmd(),
		validateAllCmd(),
		testAllCmd(),
		coverageCmd(),
		planSummaryCmd(),
	)
}

// completeDirs completes positional args with directory names only.
func completeDirs(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return nil, cobra.ShellCompDirectiveFilterDirs
}

// dirArg is a command's optional directory argument, "." by default.
func dirArg(args []string) string {
	if len(args) == 0 {
		return "."
	}
	return args[0]
}

// fmtCheckCmd is `bh terraform fmt-check`: one step running `terraform fmt`.
// terraform being missing is reported as that, not as files that need
// formatting.
func fmtCheckCmd() *cobra.Command {
	var verbose bool
	var reportFile string
	cmd := &cobra.Command{
		Use:   "fmt-check [DIR]",
		Short: "Fail if any .tf file under a directory needs formatting",
		Long: "Run `terraform fmt -check -recursive -diff` on DIR (default: current directory) and fail with a fix hint.\n\n" +
			"A pass is one line with its duration; a failure shows the diff of what would change. -v\n" +
			"prints terraform's output as it happens. In GitHub Actions, a pass's output is kept in a\n" +
			"collapsed log group. --report adds a record of the run to a JSON report, as bh run does.\n\n" +
			"It's a shortcut for bh run with a fixed terraform command line (decision 004).",
		Example: "  bh tf fmt-check\n" +
			"  bh tf fmt-check infra --report bh-report.json",
		Args:              cli.Args(cobra.MaximumNArgs(1)),
		ValidArgsFunction: completeDirs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, dir := cmd.Context(), dirArg(args)
			r := stepRunner(cmd, verbose, reportFile)
			res := r.Step(ctx, dir, dir, runner.Command{Argv: []string{"terraform", "fmt", "-check", "-recursive", "-diff"}})
			switch {
			case ctx.Err() != nil:
				return ctx.Err()
			case res.Outcome == report.Error:
				return cli.Failf("%s", res.Error)
			case !res.Passed():
				return cli.Failf("files need formatting; run: terraform fmt -recursive %s (exit status %d)", dir, res.ExitCode)
			case r.ReportErr() != nil:
				return &cli.ExitError{Code: 1}
			}
			return nil
		},
	}
	addVerbose(cmd, &verbose)
	addReport(cmd, &reportFile)
	return cmd
}

// validateAllCmd is `bh terraform validate-all`: [eachDir] with validate over
// [ModuleDirs].
func validateAllCmd() *cobra.Command {
	var verbose bool
	var reportFile string
	cmd := &cobra.Command{
		Use:   "validate-all [ROOT]",
		Short: "Run init (no backend) + validate in every directory containing .tf files",
		Long: "Find every directory under ROOT (default: current directory) that contains .tf files,\n" +
			"skipping hidden directories such as .terraform, and run `terraform init -backend=false`\n" +
			"and `terraform validate` in each. All directories are checked before failing.\n\n" +
			"Each directory is one line with its duration when it passes, and its full output when\n" +
			"it fails; -v prints everything as it happens. In GitHub Actions, passing directories'\n" +
			"output is kept in collapsed log groups. --report adds a record of each init and validate\n" +
			"to a JSON report, as bh run does.\n\n" +
			"It's a shortcut for bh run --each over the directories it finds, with a fixed\n" +
			"terraform command line (decision 004).",
		Example: "  bh tf validate-all\n" +
			"  bh tf validate-all infra --report bh-report.json",
		Args:              cli.Args(cobra.MaximumNArgs(1)),
		ValidArgsFunction: completeDirs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, root := cmd.Context(), dirArg(args)
			dirs, err := ModuleDirs(root)
			if err != nil {
				return err
			}
			if len(dirs) == 0 {
				return cli.Failf("no .tf files found under %s", root)
			}

			r := stepRunner(cmd, verbose, reportFile)
			failed, err := eachDir(ctx, r, dirs, "validate")
			if err != nil {
				return err
			}
			if len(failed) > 0 {
				return cli.Failf("%d of %d directories failed validation:\n  %s",
					len(failed), len(dirs), strings.Join(failed, "\n  "))
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "all %d directories valid\n", len(dirs))
			if r.ReportErr() != nil {
				return &cli.ExitError{Code: 1}
			}
			return nil
		},
	}
	addVerbose(cmd, &verbose)
	addReport(cmd, &reportFile)
	return cmd
}

// testAllCmd is `bh terraform test-all`: [eachDir] with test over [TestDirs].
func testAllCmd() *cobra.Command {
	var verbose bool
	var reportFile string
	cmd := &cobra.Command{
		Use:   "test-all [ROOT]",
		Short: "Run terraform test in every directory under a root that has Terraform tests",
		Long: "Find every directory under ROOT (default: current directory) that holds .tf files and\n" +
			"Terraform test files (*.tftest.hcl or *.tftest.json, next to the .tf files or in a tests\n" +
			"folder), skipping hidden directories such as .terraform, and run\n" +
			"`terraform init -backend=false` and `terraform test` in each. All directories are run\n" +
			"before failing. Finding no tests at all is a failure, so a check can't pass by testing\n" +
			"nothing.\n\n" +
			"Each directory is one line with its duration and terraform's counts when its tests pass,\n" +
			"and its full output when they fail; -v prints everything as it happens. In GitHub\n" +
			"Actions, passing directories' output is kept in collapsed log groups. --report adds a\n" +
			"record of each init and test to a JSON report, as bh run does.\n\n" +
			"It's a shortcut for bh run --each over the directories it finds, with a fixed\n" +
			"terraform command line (decision 004).",
		Example:           "  bh terraform test-all\n  bh tf test-all modules --report bh-report.json",
		Args:              cli.Args(cobra.MaximumNArgs(1)),
		ValidArgsFunction: completeDirs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, root := cmd.Context(), dirArg(args)
			dirs, err := TestDirs(root)
			if err != nil {
				return err
			}
			if len(dirs) == 0 {
				return cli.Failf("no Terraform tests (*.tftest.hcl) found under %s", root)
			}

			r := stepRunner(cmd, verbose, reportFile)
			failed, err := eachDir(ctx, r, dirs, "test")
			if err != nil {
				return err
			}
			if len(failed) > 0 {
				return cli.Failf("tests failed in %d of %d directories:\n  %s",
					len(failed), len(dirs), strings.Join(failed, "\n  "))
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "tests passed in all %d directories\n", len(dirs))
			if r.ReportErr() != nil {
				return &cli.ExitError{Code: 1}
			}
			return nil
		},
	}
	addVerbose(cmd, &verbose)
	addReport(cmd, &reportFile)
	return cmd
}

// addVerbose adds -v/--verbose to a command that reports with steps.
func addVerbose(cmd *cobra.Command, verbose *bool) {
	cmd.Flags().BoolVarP(verbose, "verbose", "v", false, "print every tool's output as it happens, not only for failures")
}

// addReport adds --report (or BH_REPORT) to a command built on
// [runner.Runner].
func addReport(cmd *cobra.Command, file *string) {
	cmd.Flags().StringVar(file, "report", "", "add a JSON record of each terraform command to this report file, as bh run does")
	cli.FlagEnv(cmd, "report", "BH_REPORT")
	_ = cmd.MarkFlagFilename("report", "json")
}

// stepRunner is the runner for a command that runs terraform in many
// directories: its steps are reported as [reporter]'s, with each command
// line echoed so a failure shows which one failed.
func stepRunner(cmd *cobra.Command, verbose bool, reportFile string) *runner.Runner {
	rep := reporter(cmd, verbose)
	rep.LiveAfter, rep.LiveSize = steps.DefaultLiveAfter, steps.DefaultLiveSize
	return &runner.Runner{
		Reporter: rep, Env: ci.Detect(nil), ReportFile: reportFile, Echo: true,
		Warn: cmd.ErrOrStderr(), Who: cmd.CommandPath(),
	}
}

// reporter is the steps reporter for a command run: -v, GitHub Actions or
// quiet.
func reporter(cmd *cobra.Command, verbose bool) steps.Reporter {
	return steps.Reporter{W: cmd.ErrOrStderr(), Mode: steps.ModeFor(verbose, ci.Detect(nil))}
}

// eachDir runs terraform init -backend=false and then terraform <sub> in
// every directory, one step each, and returns the directories that failed.
// It stops only when ctx ends.
func eachDir(ctx context.Context, r *runner.Runner, dirs []string, sub string) ([]string, error) {
	var failed []string
	for _, dir := range dirs {
		res := r.Step(ctx, dir, dir,
			runner.Command{Argv: []string{"terraform", "init", "-backend=false", "-input=false", "-no-color"}},
			runner.Command{Argv: []string{"terraform", sub, "-no-color"}})
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !res.Passed() {
			failed = append(failed, dir)
		}
	}
	return failed, nil
}

// ModuleDirs returns every directory under root that directly contains a
// .tf file, skipping .terraform caches and hidden directories.
func ModuleDirs(root string) ([]string, error) {
	seen := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".tf") {
			seen[filepath.Dir(path)] = true
		}
		return nil
	})
	dirs := make([]string, 0, len(seen))
	for d := range seen {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	return dirs, err
}

// TestDirs returns the directories of [ModuleDirs] that have Terraform test
// files (*.tftest.hcl or *.tftest.json), directly or in their tests
// folder: the places `terraform test` looks by default.
func TestDirs(root string) ([]string, error) {
	mods, err := ModuleDirs(root)
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, d := range mods {
		if hasTests(d) || hasTests(filepath.Join(d, "tests")) {
			dirs = append(dirs, d)
		}
	}
	return dirs, nil
}

// hasTests reports whether dir directly holds a Terraform test file.
func hasTests(dir string) bool {
	for _, pattern := range []string{"*.tftest.hcl", "*.tftest.json"} {
		if m, _ := filepath.Glob(filepath.Join(dir, pattern)); len(m) > 0 {
			return true
		}
	}
	return false
}
