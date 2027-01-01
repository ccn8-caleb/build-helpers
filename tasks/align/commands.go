package align

import (
	"cmp"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/tasks/github"
)

// checkCmd is `bh align check`: [LoadPolicy], [selectProjects], [Run], then the
// report in the chosen format. The report is printed before the command fails,
// so a pipeline can keep it.
func checkCmd() *cobra.Command {
	var (
		dir, suite, format, api string
		all                     bool
	)
	cmd := &cobra.Command{
		Use:   "check [REPOSITORY...]",
		Short: "Report where repositories have drifted from the policy",
		Long: "Compare repositories on GitHub with the policy in --policy (projects.json and rules.json),\n" +
			"and report what doesn't match: every project the policy lists, those in --suite, or the\n" +
			"ones named. It only reads.\n\n" +
			"Each rule is aligned, drifted, excepted (the policy turns it off for that project, with a\n" +
			"reason) or unchecked (bh couldn't tell, for example because the token isn't allowed to\n" +
			"look). Checking every project also reports repositories of the owner's that the policy\n" +
			"neither covers nor excludes.\n\n" +
			"Needs GITHUB_TOKEN (or GH_TOKEN), able to read the repositories. Exits 1 when something\n" +
			"has drifted or couldn't be checked, or when the policy itself is wrong.",
		Example: "  GITHUB_TOKEN=$(gh auth token) bh align check\n" +
			"  bh align check my-app --all\n" +
			"  bh align check --suite platform --format json > align-report.json",
		Args: cli.Args(cobra.ArbitraryArgs),
		ValidArgsFunction: func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
			p, err := LoadPolicy(dir)
			if err != nil {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			return sortedKeys(p.Projects), cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if !slices.Contains([]string{"text", "markdown", "json"}, format) {
				return cli.Usagef("--format must be text, markdown or json, not %q", format)
			}
			if suite != "" && len(args) > 0 {
				return cli.Usagef("give repositories or --suite, not both")
			}
			token := cmp.Or(os.Getenv("GITHUB_TOKEN"), os.Getenv("GH_TOKEN"))
			if token == "" {
				return cli.Usagef("GITHUB_TOKEN or GH_TOKEN must be set")
			}
			policy, err := LoadPolicy(dir)
			if err != nil {
				return cli.Failf("policy: %v", err)
			}
			projects, err := selectProjects(policy, suite, args)
			if err != nil {
				return err
			}

			client := &github.Client{API: strings.TrimRight(api, "/"), Token: token, HTTP: &http.Client{Timeout: 30 * time.Second}}
			report := Run(cmd.Context(), client, policy, projects, suite == "" && len(args) == 0)
			out := cmd.OutOrStdout()
			switch format {
			case "json":
				if err := report.JSON(out); err != nil {
					return err
				}
			case "markdown":
				report.Markdown(out, all)
			default:
				report.Text(out, all)
			}
			if !report.OK() {
				return cli.Failf("not aligned: %s", report.Totals())
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&dir, "policy", "alignment", "directory with projects.json and rules.json")
	_ = cmd.MarkFlagDirname("policy")
	f.StringVar(&suite, "suite", "", "check only this suite's projects")
	_ = cmd.RegisterFlagCompletionFunc("suite", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		p, err := LoadPolicy(dir)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return sortedKeys(p.Suites), cobra.ShellCompDirectiveNoFileComp
	})
	f.StringVarP(&format, "format", "o", "text", "output format: text, markdown or json")
	_ = cmd.RegisterFlagCompletionFunc("format", cli.FixedCompletions("text", "markdown", "json"))
	f.BoolVarP(&all, "all", "a", false, "show aligned and excepted rules too (json always has them)")
	f.StringVar(&api, "api", cmp.Or(os.Getenv("GITHUB_API_URL"), "https://api.github.com"), "GitHub API base URL")
	_ = cmd.RegisterFlagCompletionFunc("api", cobra.NoFileCompletions)
	return cmd
}

// selectProjects returns the repositories to check, ordered by suite and
// then name. Naming one the policy doesn't have is a usage error.
func selectProjects(p *Policy, suite string, names []string) ([]string, error) {
	if suite != "" {
		if _, ok := p.Suites[suite]; !ok {
			return nil, cli.Usagef("no suite %q in the policy (it has %s)", suite, strings.Join(sortedKeys(p.Suites), ", "))
		}
	}
	for _, n := range names {
		if _, ok := p.Projects[n]; !ok {
			return nil, cli.Usagef("no project %q in the policy", n)
		}
	}
	var out []string
	for _, repo := range sortedKeys(p.Projects) {
		if (suite == "" || p.Projects[repo].Suite == suite) && (len(names) == 0 || slices.Contains(names, repo)) {
			out = append(out, repo)
		}
	}
	slices.SortStableFunc(out, func(a, b string) int { return cmp.Compare(p.Projects[a].Suite, p.Projects[b].Suite) })
	return out, nil
}
