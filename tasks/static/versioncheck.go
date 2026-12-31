package static

import (
	"fmt"
	"os"
	"regexp"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
)

// versionCheckCmd is `bh static version-check`: it prints the version
// [CheckVersion] returns.
func versionCheckCmd() *cobra.Command {
	var versionFile, changelog string
	cmd := &cobra.Command{
		Use:   "version-check",
		Short: "Fail if the app's version has no CHANGELOG.md entry",
		Long: "Reads APP_VERSION from the version file and checks CHANGELOG.md has a\n" +
			"\"## [x.y.z]\" heading for it, so every release is described. Prints the version.",
		Example: "  bh static version-check\n" +
			"  bh static version-check --version-file src/modules/version.js",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			v, err := CheckVersion(versionFile, changelog)
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), v)
			return nil
		},
	}
	cmd.Flags().StringVar(&versionFile, "version-file", "site/js/core/version.js", "file holding export const APP_VERSION")
	cmd.Flags().StringVar(&changelog, "changelog", "CHANGELOG.md", "changelog to look in")
	_ = cmd.MarkFlagFilename("version-file", "js", "ts")
	_ = cmd.MarkFlagFilename("changelog", "md")
	return cmd
}

// CheckVersion returns the APP_VERSION in versionFile, or an error when the
// changelog has no "## [version]" heading for it.
func CheckVersion(versionFile, changelog string) (string, error) {
	src, err := os.ReadFile(versionFile)
	if err != nil {
		return "", cli.Failf("version file: %v", err)
	}
	m := appVersionRe.FindSubmatch(src)
	if m == nil {
		return "", cli.Failf("APP_VERSION not found in %s", versionFile)
	}
	v := string(m[1])
	log, err := os.ReadFile(changelog)
	if err != nil {
		return "", cli.Failf("changelog: %v", err)
	}
	if !regexp.MustCompile(`(?m)^## \[` + regexp.QuoteMeta(v) + `\]`).Match(log) {
		return "", cli.Failf("%s has no \"## [%s]\" entry", changelog, v)
	}
	return v, nil
}
