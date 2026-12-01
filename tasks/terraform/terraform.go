// Package terraform holds Terraform helpers: formatting and validation
// checks, and plan summaries for review and policy gates.
package terraform

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

// Command returns the `bh terraform` command group.
func Command() *cobra.Command {
	return cli.Group("terraform", "Terraform checks and plan summaries", []string{"tf"},
		fmtCheckCmd(),
		validateAllCmd(),
		planSummaryCmd(),
	)
}

// completeDirs completes positional args with directory names only.
func completeDirs(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return nil, cobra.ShellCompDirectiveFilterDirs
}

func dirArg(args []string) string {
	if len(args) == 0 {
		return "."
	}
	return args[0]
}

func fmtCheckCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "fmt-check [DIR]",
		Short:             "Fail if any .tf file under a directory needs formatting",
		Long:              "Run `terraform fmt -check -recursive -diff` on DIR (default: current directory) and fail with a fix hint.",
		Args:              cli.Args(cobra.MaximumNArgs(1)),
		ValidArgsFunction: completeDirs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := dirArg(args)
			if err := execx.Run(cmd.Context(), dir, "terraform", "fmt", "-check", "-recursive", "-diff"); err != nil {
				return cli.Failf("files need formatting; run: terraform fmt -recursive %s (%v)", dir, err)
			}
			return nil
		},
	}
}

func validateAllCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "validate-all [ROOT]",
		Short: "Run init (no backend) + validate in every directory containing .tf files",
		Long: "Find every directory under ROOT (default: current directory) that contains .tf files,\n" +
			"skipping hidden directories such as .terraform, and run `terraform init -backend=false`\n" +
			"and `terraform validate` in each. All directories are checked before failing.",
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

			stderr := cmd.ErrOrStderr()
			var failed []string
			for _, dir := range dirs {
				fmt.Fprintf(stderr, "==> %s\n", dir)
				err := execx.Run(ctx, dir, "terraform", "init", "-backend=false", "-input=false", "-no-color")
				if err == nil {
					err = execx.Run(ctx, dir, "terraform", "validate", "-no-color")
				}
				if err != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					failed = append(failed, dir)
				}
			}
			if len(failed) > 0 {
				return cli.Failf("%d of %d directories failed validation:\n  %s",
					len(failed), len(dirs), strings.Join(failed, "\n  "))
			}
			fmt.Fprintf(stderr, "all %d directories valid\n", len(dirs))
			return nil
		},
	}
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
