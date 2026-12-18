package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"

	"github.com/ofkm/cli"

	"kit.getarcane.app/signals"

	"getarcane.dev/arcane/v3/cli/admin"
	"getarcane.dev/arcane/v3/cli/recovery"
	"getarcane.dev/arcane/v3/cli/upgrade"
	"getarcane.dev/arcane/v3/internal/bootstrap"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/cli/v3/pkg/generate"
)

const rootName = "arcane"

var errUnknownCommand = errors.New("unknown command")

func Execute() {
	ctx := signals.SignalContext(context.Background()) //nolint:forbidigo // Process entry point creates the signal-controlled application context.

	commands := cli.Commands{
		admin.AdminCmd, configSchemaCmd, generate.Command(), healthCmd, openapiCmd,
		permissionsCmd, recovery.RestoreCmd, upgrade.UpgradeCmd, versionCmd,
	}
	root := &cli.Command{
		Name:     rootName,
		Help:     "Arcane - Modern Docker Management, Designed for Everyone.",
		Commands: slices.Concat(commands, cli.Commands{&cli.Command{Name: "help", Synopsis: "Help about any command"}}),
	}
	usages := map[*cli.Command]string{root: usage([]string{rootName}, root)}
	installHelp([]string{rootName}, commands, usages)

	code, err := (&cli.CLI{
		Name:        rootName,
		Version:     rootName + " version " + config.Version,
		ErrorWriter: io.Discard,
		Commands:    commands,
		HelpFunc: func(string, map[string]*cli.Command) string {
			return root.Help + "\n\n" + usages[root]
		},
		Action: func(cmd *cli.Context) error {
			if len(cmd.Args) > 0 {
				return fmt.Errorf("%w %q for %q", errUnknownCommand, cmd.Args[0], rootName)
			}
			if bootstrapErr := bootstrap.Bootstrap(cmd.Ctx); bootstrapErr != nil {
				slog.ErrorContext(cmd.Ctx, "Failed to run Arcane", "error", bootstrapErr)
				bootstrap.FlushLogs()
				os.Exit(1)
			}
			return nil
		},
	}).Run(ctx)
	switch {
	case err != nil:
		fmt.Fprintln(os.Stderr, "Error:", err)
		switch {
		case errors.Is(err, errUnknownCommand):
			fmt.Fprintf(os.Stderr, "Run '%s --help' for usage.\n", rootName)
		case code == 2: // flag parsing failed
			fmt.Fprintln(os.Stderr, usages[invoked(root, os.Args[1:])]+"\n")
		}
		os.Exit(1)
	case code == 127: // only `help <unknown command>` ends here
		fmt.Fprintf(os.Stderr, "Unknown help topic %#q\n%s\n", os.Args[2:], usages[root])
	}
}

// invoked returns the command the leading words of args name.
func invoked(cmd *cli.Command, args []string) *cli.Command {
	for _, word := range args {
		idx := slices.IndexFunc(cmd.Commands, func(def cli.CommandDef) bool {
			sub, ok := def.(*cli.Command)
			return ok && (sub.Name == word || slices.Contains(sub.Aliases, word))
		})
		if idx < 0 {
			break
		}
		cmd, _ = cmd.Commands[idx].(*cli.Command)
	}
	return cmd
}
