package terraform

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

// planSummaryCmd is `bh terraform plan-summary`. The summary is printed
// before --deny-destroy is checked, so a failing gate still shows what it
// objected to.
func planSummaryCmd() *cobra.Command {
	var (
		plan, jsonFile, dir, format string
		denyDestroy                 bool
	)
	cmd := &cobra.Command{
		Use:   "plan-summary (--plan FILE | --json FILE)",
		Short: "Summarise a plan's changes; optionally fail on destroys",
		Long: `Summarise a Terraform plan: how many resources are added, changed, replaced
and destroyed, with their addresses. Read a binary plan with --plan (runs
` + "`terraform show -json`" + `) or existing plan JSON with --json.

Use --format markdown for PR comments and job summaries, and --deny-destroy
as a policy gate that fails when anything would be deleted or replaced.`,
		Example: `  bh terraform plan-summary --plan tfplan --dir infra
  bh terraform plan-summary --plan tfplan --format markdown | bh github comment --marker tf-plan
  terraform show -json tfplan | bh terraform plan-summary --json - --deny-destroy`,
		Args: cli.Args(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if (plan == "") == (jsonFile == "") {
				return cli.Usagef("exactly one of --plan or --json is required")
			}
			if format != "text" && format != "markdown" {
				return cli.Usagef("--format must be text or markdown, not %q", format)
			}

			var r io.Reader
			switch {
			case plan != "":
				out, err := execx.Output(cmd.Context(), dir, "terraform", "show", "-json", plan)
				if err != nil {
					return fmt.Errorf("terraform show: %w", err)
				}
				r = bytes.NewReader(out)
			case jsonFile == "-":
				r = cmd.InOrStdin()
			default:
				f, err := os.Open(jsonFile)
				if err != nil {
					return err
				}
				defer f.Close()
				r = f
			}

			s, err := Summarize(r)
			if err != nil {
				return err
			}
			out := s.Text()
			if format == "markdown" {
				out = s.Markdown()
			}
			fmt.Fprint(cmd.OutOrStdout(), out)
			if denyDestroy && s.Destroys() > 0 {
				return cli.Failf("plan destroys %d resource(s) and --deny-destroy is set", s.Destroys())
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVarP(&plan, "plan", "p", "", "binary plan file (from terraform plan -out)")
	f.StringVar(&jsonFile, "json", "", "plan JSON (from terraform show -json), - for stdin")
	f.StringVarP(&dir, "dir", "C", ".", "working directory for terraform show (with --plan)")
	f.StringVarP(&format, "format", "o", "text", "output format: text or markdown")
	f.BoolVar(&denyDestroy, "deny-destroy", false, "exit 1 if the plan deletes or replaces anything")
	_ = cmd.MarkFlagFilename("json", "json")
	_ = cmd.MarkFlagDirname("dir")
	_ = cmd.RegisterFlagCompletionFunc("format", cli.FixedCompletions("text", "markdown"))
	// --plan keeps Cobra's default (any file): plan files have no fixed extension.
	return cmd
}

// Summary groups resource addresses by planned action.
type Summary struct {
	Create, Update, Replace, Delete []string
}

// Destroys counts resources that will be deleted, including replacements.
func (s *Summary) Destroys() int { return len(s.Delete) + len(s.Replace) }

// Changes counts all resources with a planned change.
func (s *Summary) Changes() int {
	return len(s.Create) + len(s.Update) + len(s.Replace) + len(s.Delete)
}

// Summarize parses `terraform show -json` output.
func Summarize(r io.Reader) (*Summary, error) {
	var plan struct {
		FormatVersion   string `json:"format_version"`
		ResourceChanges []struct {
			Address string `json:"address"`
			Change  struct {
				Actions []string `json:"actions"`
			} `json:"change"`
		} `json:"resource_changes"`
	}
	if err := json.NewDecoder(r).Decode(&plan); err != nil {
		return nil, fmt.Errorf("parsing plan JSON: %w", err)
	}
	if plan.FormatVersion == "" {
		return nil, fmt.Errorf("input does not look like `terraform show -json` plan output")
	}

	s := &Summary{}
	for _, rc := range plan.ResourceChanges {
		a := rc.Change.Actions
		switch {
		case slices.Contains(a, "delete") && slices.Contains(a, "create"):
			s.Replace = append(s.Replace, rc.Address)
		case slices.Contains(a, "create"):
			s.Create = append(s.Create, rc.Address)
		case slices.Contains(a, "update"):
			s.Update = append(s.Update, rc.Address)
		case slices.Contains(a, "delete"):
			s.Delete = append(s.Delete, rc.Address)
		}
		// "no-op" and "read" are not changes.
	}
	return s, nil
}

// counts is the summary in one line, such as "1 to add, 0 to change, 0 to
// replace, 2 to destroy".
func (s *Summary) counts() string {
	return fmt.Sprintf("%d to add, %d to change, %d to replace, %d to destroy",
		len(s.Create), len(s.Update), len(s.Replace), len(s.Delete))
}

// section is one kind of change as a summary prints it.
type section struct {
	symbol, title string
	addrs         []string
}

// sections lists the kinds of change in the order both formats print them.
func (s *Summary) sections() []section {
	return []section{
		{"+", "Create", s.Create},
		{"~", "Update", s.Update},
		{"-/+", "Replace", s.Replace},
		{"-", "Destroy", s.Delete},
	}
}

// Text renders a plain-text summary for logs.
func (s *Summary) Text() string {
	if s.Changes() == 0 {
		return "No changes.\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Plan: %s\n", s.counts())
	for _, sec := range s.sections() {
		for _, addr := range sec.addrs {
			fmt.Fprintf(&b, "  %-3s %s\n", sec.symbol, addr)
		}
	}
	return b.String()
}

// Markdown renders a summary for PR comments and job summaries.
func (s *Summary) Markdown() string {
	var b strings.Builder
	b.WriteString("### Terraform plan\n\n")
	if s.Changes() == 0 {
		b.WriteString("No changes. Infrastructure matches the configuration.\n")
		return b.String()
	}
	fmt.Fprintf(&b, "**%s**\n", s.counts())
	if s.Destroys() > 0 {
		fmt.Fprintf(&b, "\n> [!WARNING]\n> This plan destroys or replaces %d resource(s).\n", s.Destroys())
	}
	for _, sec := range s.sections() {
		if len(sec.addrs) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n<details><summary>%s (%d)</summary>\n\n", sec.title, len(sec.addrs))
		for _, addr := range sec.addrs {
			fmt.Fprintf(&b, "- `%s`\n", addr)
		}
		b.WriteString("\n</details>\n")
	}
	return b.String()
}
