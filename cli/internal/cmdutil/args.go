package cmdutil

import (
	"fmt"
	"strings"

	"github.com/ofkm/cli"
)

// NoArgs rejects positional arguments; use it as a command's Before hook.
func NoArgs(cmd *cli.Context) error {
	if len(cmd.Args) > 0 {
		return fmt.Errorf("unknown command %q for %q", cmd.Args[0], strings.Join(append([]string{cmd.CLI.Name}, cmd.CommandPath...), " "))
	}
	return nil
}

func ExactArgs(n int) cli.ActionFunc {
	return func(cmd *cli.Context) error {
		if len(cmd.Args) != n {
			return fmt.Errorf("accepts %d arg(s), received %d", n, len(cmd.Args))
		}
		return nil
	}
}

func MinimumNArgs(n int) cli.ActionFunc {
	return func(cmd *cli.Context) error {
		if len(cmd.Args) < n {
			return fmt.Errorf("requires at least %d arg(s), only received %d", n, len(cmd.Args))
		}
		return nil
	}
}

func MaximumNArgs(n int) cli.ActionFunc {
	return func(cmd *cli.Context) error {
		if len(cmd.Args) > n {
			return fmt.Errorf("accepts at most %d arg(s), received %d", n, len(cmd.Args))
		}
		return nil
	}
}

func RangeArgs(minArgs, maxArgs int) cli.ActionFunc {
	return func(cmd *cli.Context) error {
		if len(cmd.Args) < minArgs || len(cmd.Args) > maxArgs {
			return fmt.Errorf("accepts between %d and %d arg(s), received %d", minArgs, maxArgs, len(cmd.Args))
		}
		return nil
	}
}
