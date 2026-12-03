package changelog

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

func checkCmd() *cobra.Command {
	var dir, base string
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Check the change files, and that a pull request adds one",
		Long: "Parse every change file in --dir (default changes/): each needs ### headings from Added,\n" +
			"Changed, Deprecated, Removed, Fixed and Security, with list items under them.\n\n" +
			"With --base, also fail unless the commits since that ref add or change a change file:\n" +
			"the check for a pull request into development. Changes that don't need a changelog line\n" +
			"(a typo, CI tweaks) skip the check, for example with a label in the workflow.",
		Example: "  bh changelog check\n" +
			"  bh changelog check --base origin/development",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, paths, err := ReadFragments(dir)
			if err != nil {
				return cli.Failf("%v", err)
			}
			if base != "" {
				out, err := execx.Output(cmd.Context(), "", "git", "diff", "--name-only", "--diff-filter=AM", base+"...HEAD", "--", dir)
				if err != nil {
					return cli.Failf("git diff against %s: %v", base, err)
				}
				added := 0
				for _, f := range strings.Fields(string(out)) {
					if isFragment(filepath.Base(f)) {
						added++
					}
				}
				if added == 0 {
					return cli.Failf("no change file: add one under %s/ describing this change for the changelog (see %s/README.md)", dir, dir)
				}
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "%d change file(s) in %s, all valid\n", len(paths), dir)
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "changes", "directory of change files")
	cmd.Flags().StringVar(&base, "base", "", "require a change file added or changed since this git ref")
	_ = cmd.MarkFlagDirname("dir")
	_ = cmd.RegisterFlagCompletionFunc("base", cobra.NoFileCompletions)
	return cmd
}

func releaseCmd() *cobra.Command {
	var (
		versionFile, changelog, dir string
		title, summary, date        string
		releasedRef                 string
		minor, allowEmpty           bool
	)
	cmd := &cobra.Command{
		Use:   "release",
		Short: "Turn the change files into the next version and its CHANGELOG.md entry",
		Long: "Prepare a release: work out the version, write the change files into its CHANGELOG.md\n" +
			"entry, and delete them. Prints the version.\n\n" +
			"If the version in --version-file is already released, it's bumped by one patch (or with\n" +
			"--minor, one minor) and a new entry is added above the newest one, headed by --title. If\n" +
			"it isn't released yet (an earlier run prepared it), the change files are added to its\n" +
			"existing entry and the version stays. With no change files, an unreleased version means\n" +
			"there's nothing more to do; a released one fails, since there's nothing to release, unless\n" +
			"--allow-empty makes it a maintenance release (for changes users don't see, such as CI).\n\n" +
			"Released means a git tag v<version> exists, or with --released-ref, that ref's version\n" +
			"file has the same version (for deployed sites without tags). --version-file holds a Go\n" +
			"`const Version = \"x.y.z\"` or a JavaScript `export const APP_VERSION = 'x.y.z';`.\n" +
			"A leading \"Release:\" or \"Release x.y.z:\" in --title is dropped, so a pull request\n" +
			"title can be passed as it is.",
		Example: "  bh changelog release --version-file internal/version/version.go --title \"Release: faster deploys\"\n" +
			"  bh changelog release --version-file site/js/core/version.js --released-ref origin/master --title \"Bookshelf\" --minor",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, log := cmd.Context(), cmd.ErrOrStderr()
			src, err := os.ReadFile(versionFile)
			if err != nil {
				return cli.Failf("version file: %v", err)
			}
			current, err := ReadVersion(string(src))
			if err != nil {
				return cli.Failf("%s: %v", versionFile, err)
			}
			released, err := isReleased(ctx, current, versionFile, releasedRef)
			if err != nil {
				return cli.Failf("%v", err)
			}
			changes, paths, err := ReadFragments(dir)
			if err != nil {
				return cli.Failf("%v", err)
			}
			if len(paths) == 0 && released && allowEmpty {
				changes = Maintenance
				fmt.Fprintf(log, "no change files: a maintenance release (--allow-empty)\n")
			} else if len(paths) == 0 {
				if released {
					return cli.Failf("nothing to release: %s is released and %s/ has no change files (--allow-empty makes a maintenance release)", current, dir)
				}
				fmt.Fprintf(log, "%s isn't released yet and there are no new change files: nothing to do\n", current)
				fmt.Fprintln(cmd.OutOrStdout(), current)
				return nil
			}

			version := current
			if released {
				if Title(title) == "" {
					return cli.Usagef("--title is required for a new release")
				}
				if version, err = NextVersion(current, minor); err != nil {
					return cli.Failf("%v", err)
				}
			} else if minor {
				fmt.Fprintf(log, "%s isn't released yet, so --minor changes nothing\n", current)
			}

			old, err := os.ReadFile(changelog)
			if err != nil {
				return cli.Failf("changelog: %v", err)
			}
			if date == "" {
				date = time.Now().UTC().Format("2006-01-02")
			}
			updated, err := Insert(string(old), Entry{Version: version, Date: date, Title: Title(title), Summary: summary, Changes: changes})
			if err != nil {
				return cli.Failf("%s: %v", changelog, err)
			}
			if version != current {
				newSrc, err := SetVersion(string(src), version)
				if err != nil {
					return cli.Failf("%s: %v", versionFile, err)
				}
				if err := os.WriteFile(versionFile, []byte(newSrc), 0o644); err != nil {
					return err
				}
				fmt.Fprintf(log, "%s: %s -> %s\n", versionFile, current, version)
			}
			if err := os.WriteFile(changelog, []byte(updated), 0o644); err != nil {
				return err
			}
			for _, p := range paths {
				if err := os.Remove(p); err != nil {
					return err
				}
			}
			if len(paths) > 0 {
				fmt.Fprintf(log, "%s: %s entry from %d change file(s): %s\n", changelog, version, len(paths), strings.Join(paths, ", "))
			} else {
				fmt.Fprintf(log, "%s: %s maintenance entry\n", changelog, version)
			}
			fmt.Fprintln(cmd.OutOrStdout(), version)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&versionFile, "version-file", "", "file holding the version (Go const Version or JavaScript APP_VERSION)")
	_ = cmd.MarkFlagRequired("version-file")
	_ = cmd.MarkFlagFilename("version-file", "go", "js", "ts")
	f.StringVar(&changelog, "changelog", "CHANGELOG.md", "changelog to write the entry into")
	_ = cmd.MarkFlagFilename("changelog", "md")
	f.StringVar(&dir, "dir", "changes", "directory of change files")
	_ = cmd.MarkFlagDirname("dir")
	f.StringVar(&title, "title", "", "the entry's title, e.g. the release pull request's title")
	f.StringVar(&summary, "summary", "", "a paragraph under the entry's heading on what the release is about")
	f.StringVar(&date, "date", "", "the entry's date, YYYY-MM-DD (default: today, UTC)")
	f.StringVar(&releasedRef, "released-ref", "", "git ref whose version file is the released version (default: check git tags)")
	f.BoolVar(&minor, "minor", false, "bump the minor number: a milestone, called out on purpose")
	f.BoolVar(&allowEmpty, "allow-empty", false, "with no change files, make a maintenance release instead of failing")
	for _, name := range []string{"title", "summary", "date", "released-ref"} {
		_ = cmd.RegisterFlagCompletionFunc(name, cobra.NoFileCompletions)
	}
	return cmd
}

// isReleased reports whether version is released: tagged v<version>, or
// with ref set, the version in ref's copy of versionFile.
func isReleased(ctx context.Context, version, versionFile, ref string) (bool, error) {
	if ref == "" {
		out, err := execx.Output(ctx, "", "git", "tag", "--list", "v"+version)
		if err != nil {
			return false, fmt.Errorf("listing git tags: %w", err)
		}
		return strings.TrimSpace(string(out)) != "", nil
	}
	out, err := execx.Output(ctx, "", "git", "show", ref+":"+filepath.ToSlash(versionFile))
	if err != nil {
		return false, fmt.Errorf("reading %s at %s: %w", versionFile, ref, err)
	}
	theirs, err := ReadVersion(string(out))
	if err != nil {
		return false, fmt.Errorf("%s at %s: %w", versionFile, ref, err)
	}
	return theirs == version, nil
}
