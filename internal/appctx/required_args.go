package appctx

import (
	"fmt"

	"github.com/spf13/cobra"
)

// MissingRequiredArgError preserves the Cobra diagnostic and identifies the
// same pre-handler validation failure as Node's requiredArgs option.
type MissingRequiredArgError struct{ error }

// PositionalArgs enforces the given bounds using Cobra's existing CLI messages.
func PositionalArgs(minimum, maximum int) cobra.PositionalArgs {
	validate := cobra.RangeArgs(minimum, maximum)
	if minimum == maximum {
		validate = cobra.ExactArgs(minimum)
	}
	return func(cmd *cobra.Command, args []string) error {
		err := validate(cmd, args)
		if err != nil && len(args) < minimum {
			return MissingRequiredArgError{err}
		}
		return err
	}
}

// WithRequiredArgs enforces an exact positional-arg count. On mismatch returns
// a Node-parity error: "Please supply N argument(s): <command usage>".
func WithRequiredArgs(n int) Middleware {
	return func(next RunFunc) RunFunc {
		return func(cmd *cobra.Command, args []string) error {
			if len(args) != n {
				Track(cmd, "command_validation_error", "Missing required arg")
				word := "arguments"
				if n == 1 {
					word = "argument"
				}
				return fmt.Errorf("Please supply %d %s: %s", n, word, cmd.UseLine())
			}
			return next(cmd, args)
		}
	}
}
