// Package cli holds the shared conventions for the `bh` binary, which is
// built on Cobra:
//
//	bh <group> <command> [flags] [args]
//
// Each task directory under tasks/ exposes a Command() returning a group
// built with Group(), and internal/app adds the groups to the root.
//
// Exit codes: 0 success, 1 a task failed or found problems, 2 bad usage.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
)

// UsageError means the command was invoked incorrectly (exit code 2).
type UsageError struct{ Msg string }

// Error returns the message, printed after the command path.
func (e *UsageError) Error() string { return e.Msg }

// Usagef builds a UsageError.
func Usagef(format string, a ...any) error {
	return &UsageError{Msg: fmt.Sprintf(format, a...)}
}

// ExitError lets a command fail with a specific exit code and message,
// e.g. a check that ran fine but found problems.
type ExitError struct {
	Code int
	Msg  string
}

// Error returns the message, printed after the command path.
func (e *ExitError) Error() string { return e.Msg }

// Failf returns an ExitError with exit code 1.
func Failf(format string, a ...any) error {
	return &ExitError{Code: 1, Msg: fmt.Sprintf(format, a...)}
}

// Group builds a parent command for a family of subcommands. Unlike a bare
// Cobra parent, it treats an unknown subcommand as a usage error (with
// "did you mean" suggestions) instead of printing help and exiting 0.
func Group(use, short string, aliases []string, subcommands ...*cobra.Command) *cobra.Command {
	cmd := &cobra.Command{
		Use:     use,
		Short:   short,
		Aliases: aliases,
		Args:    cobra.ArbitraryArgs,
		// Cobra only defaults this inside its own root-level lookup.
		SuggestionsMinimumDistance: 2,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				_ = cmd.Help()
				return &UsageError{}
			}
			msg := fmt.Sprintf("unknown command %q for %q", args[0], cmd.CommandPath())
			if s := cmd.SuggestionsFor(args[0]); len(s) > 0 {
				msg += "\n\nDid you mean this?\n\t" + strings.Join(s, "\n\t")
			}
			return Usagef("%s\n\nRun '%s --help' for usage.", msg, cmd.CommandPath())
		},
		// Completion for a group is just its subcommand names, which Cobra
		// adds itself; don't fall back to file names.
		ValidArgsFunction: NoFileCompletions,
		// Cobra runs the nearest ancestor's hook, so every command under a
		// group gets its flags' environment fallbacks (see FlagEnv).
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			return prepareFlags(cmd)
		},
	}
	cmd.AddCommand(subcommands...)
	return cmd
}

// Args wraps a Cobra positional-args validator (cobra.NoArgs,
// cobra.MaximumNArgs(1), ...) so that failures exit with code 2.
func Args(validate cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := validate(cmd, args); err != nil {
			return Usagef("%v\nRun '%s --help' for usage.", err, cmd.CommandPath())
		}
		return nil
	}
}

// NoFileCompletions disables shell file-name completion for positional args.
func NoFileCompletions(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return nil, cobra.ShellCompDirectiveNoFileComp
}

// FixedCompletions completes a flag or argument from a fixed list.
func FixedCompletions(choices ...string) cobra.CompletionFunc {
	return func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return choices, cobra.ShellCompDirectiveNoFileComp
	}
}

// Execute runs the root command and maps the result to an exit code,
// printing errors to stderr.
func Execute(ctx context.Context, root *cobra.Command, stderr io.Writer) int {
	root.SilenceErrors = true
	root.SilenceUsage = true
	root.SetErr(stderr)
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		return Usagef("%v\nRun '%s --help' for usage.", err, c.CommandPath())
	})

	cmd, err := root.ExecuteContextC(ctx)
	if cmd == nil {
		cmd = root
	}
	return exitCode(stderr, cmd.CommandPath(), err)
}

// exitCode maps a command's error to the process's exit code and prints its
// message once, after prefix (the command's path). A [UsageError] is 2, an
// [ExitError] its own code, and any other error 1. An empty message prints
// nothing: the command has already said what's wrong.
func exitCode(stderr io.Writer, prefix string, err error) int {
	var usage *UsageError
	var exit *ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &usage):
		if usage.Msg != "" {
			fmt.Fprintf(stderr, "%s: %s\n", prefix, usage.Msg)
		}
		return 2
	case errors.As(err, &exit):
		if exit.Msg != "" {
			fmt.Fprintf(stderr, "%s: %s\n", prefix, exit.Msg)
		}
		return exit.Code
	default:
		fmt.Fprintf(stderr, "%s: %v\n", prefix, err)
		return 1
	}
}
