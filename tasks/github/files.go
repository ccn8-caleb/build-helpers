package github

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
)

// kvFileCmd builds a command that appends KEY=VALUE pairs to one of the
// Actions environment files ($GITHUB_OUTPUT, $GITHUB_ENV).
func kvFileCmd(name, envVar, short string) *cobra.Command {
	return &cobra.Command{
		Use:   name + " KEY=VALUE...",
		Short: short,
		Long: short + "\n\nAppends to $" + envVar + ". Multi-line values are written in heredoc form.\n" +
			"Use KEY=- to read the value from stdin. Outside GitHub Actions the entries are printed instead.",
		Example:           fmt.Sprintf("  bh github %s version=v1.2.3 sha=$GITHUB_SHA\n  git log -5 --oneline | bh github %s changes=-", name, name),
		Args:              cli.Args(cobra.MinimumNArgs(1)),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, args []string) error {
			var b strings.Builder
			for _, arg := range args {
				k, v, ok := strings.Cut(arg, "=")
				if !ok || k == "" {
					return cli.Usagef("invalid pair %q, want KEY=VALUE", arg)
				}
				if v == "-" {
					data, err := io.ReadAll(cmd.InOrStdin())
					if err != nil {
						return err
					}
					v = strings.TrimRight(string(data), "\n")
				}
				b.WriteString(FormatKV(k, v))
			}
			return appendEnvFile(cmd, envVar, b.String())
		},
	}
}

// summaryCmd is `bh github summary`: it joins the files, or reads stdin when
// none are given, and appends the result to the job summary.
func summaryCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "summary [FILE...]",
		Short: "Append markdown (files or stdin) to the job summary",
		Long: "Append markdown to $GITHUB_STEP_SUMMARY, from the given files or from stdin when none are given.\n" +
			"Outside GitHub Actions the markdown is printed instead.",
		Example: "  bh github summary report.md\n  bh terraform plan-summary --plan tfplan --format markdown | bh github summary",
		RunE: func(cmd *cobra.Command, args []string) error {
			var b strings.Builder
			if len(args) == 0 {
				data, err := io.ReadAll(cmd.InOrStdin())
				if err != nil {
					return err
				}
				b.Write(data)
			}
			for _, path := range args {
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				b.Write(data)
			}
			if !strings.HasSuffix(b.String(), "\n") {
				b.WriteString("\n")
			}
			return appendEnvFile(cmd, "GITHUB_STEP_SUMMARY", b.String())
		},
	}
}

// FormatKV renders one entry for $GITHUB_OUTPUT / $GITHUB_ENV, using the
// heredoc form for multi-line values.
func FormatKV(key, value string) string {
	if !strings.ContainsAny(value, "\r\n") {
		return key + "=" + value + "\n"
	}
	delim := randomDelimiter()
	for strings.Contains(value, delim) {
		delim = randomDelimiter()
	}
	return fmt.Sprintf("%s<<%s\n%s\n%s\n", key, delim, value, delim)
}

// randomDelimiter is a new heredoc delimiter for [FormatKV]: random, so a
// value can't end its own heredoc early and add entries of its own.
func randomDelimiter() string {
	buf := make([]byte, 8)
	_, _ = rand.Read(buf)
	return "ghadelimiter_" + hex.EncodeToString(buf)
}

// appendEnvFile appends content to the file named by envVar. Outside of
// Actions (envVar unset) it prints to stdout so commands work locally.
func appendEnvFile(cmd *cobra.Command, envVar, content string) error {
	path := os.Getenv(envVar)
	if path == "" {
		fmt.Fprintf(cmd.ErrOrStderr(), "%s is not set (not running in GitHub Actions?); printing instead\n", envVar)
		_, err := io.WriteString(cmd.OutOrStdout(), content)
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(f, content); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
