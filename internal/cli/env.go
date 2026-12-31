package cli

import (
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// envAnnotation marks a flag that falls back to an environment variable.
const envAnnotation = "bh_env"

// LookupEnv reads environment variables for flag fallbacks; swap it in tests.
var LookupEnv = os.LookupEnv

// FlagEnv makes a flag fall back to an environment variable: when the flag
// isn't given on the command line and the variable is set and non-empty,
// its value is used as if it had been passed as the flag. The variable name
// is appended to the flag's help text. Call it after defining the flag.
//
// Pipelines can then configure a command once through CI variables, and an
// explicit flag still overrides them. Values are applied before Cobra checks
// required flags, so a required flag is satisfied by its variable.
func FlagEnv(cmd *cobra.Command, flag, env string) {
	f := cmd.Flags().Lookup(flag)
	if f == nil {
		panic("cli.FlagEnv: no flag --" + flag + " on " + cmd.Name())
	}
	_ = cmd.Flags().SetAnnotation(flag, envAnnotation, []string{env})
	f.Usage += " (env " + env + ")"
}

// prepareFlags fills unset flags from their environment variables, then
// checks required flags and flag groups so that a missing one is a usage
// error (exit 2); Cobra's own check would exit 1. Group installs it as a
// PersistentPreRunE, so it runs for every command.
func prepareFlags(cmd *cobra.Command) error {
	if err := applyFlagEnv(cmd); err != nil {
		return err
	}
	if err := cmd.ValidateRequiredFlags(); err != nil {
		return Usagef("%v\nRun '%s --help' for usage.", err, cmd.CommandPath())
	}
	if err := cmd.ValidateFlagGroups(); err != nil {
		return Usagef("%v\nRun '%s --help' for usage.", err, cmd.CommandPath())
	}
	return nil
}

// applyFlagEnv sets every flag that has a variable (see [FlagEnv]), wasn't
// given on the command line, and whose variable isn't empty. It sets it the
// way Cobra would, so a value that doesn't parse is a usage error naming the
// variable.
func applyFlagEnv(cmd *cobra.Command) error {
	var err error
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		names := f.Annotations[envAnnotation]
		if err != nil || f.Changed || len(names) == 0 {
			return
		}
		v, ok := LookupEnv(names[0])
		if !ok || v == "" {
			return
		}
		if setErr := cmd.Flags().Set(f.Name, v); setErr != nil {
			err = Usagef("invalid value %q from $%s for --%s: %v", v, names[0], f.Name, setErr)
		}
	})
	return err
}
