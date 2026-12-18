package cli

import (
	"cmp"
	"context"
	"io"
	"log/slog"
	"os"
	"slices"

	"github.com/ofkm/cli"
	"github.com/spf13/cobra"

	"kit.getarcane.app/signals"

	"getarcane.dev/arcane/v3/cli/admin"
	"getarcane.dev/arcane/v3/cli/recovery"
	"getarcane.dev/arcane/v3/cli/upgrade"
	"getarcane.dev/arcane/v3/internal/bootstrap"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/cli/v3/pkg/generate"
)

var rootCmd = &cobra.Command{
	Use:     "arcane",
	Long:    "Arcane - Modern Docker Management, Designed for Everyone.",
	Version: config.Version,
	Run: func(cmd *cobra.Command, args []string) {
		err := bootstrap.Bootstrap(cmd.Context())
		if err != nil {
			slog.ErrorContext(cmd.Context(), "Failed to run Arcane", "error", err)
			bootstrap.FlushLogs()
			os.Exit(1)
		}
	},
	CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
}

func init() {
	rootCmd.AddCommand(admin.AdminCmd)
	rootCmd.AddCommand(upgrade.UpgradeCmd)
	rootCmd.AddCommand(recovery.RestoreCmd)
	rootCmd.AddCommand(generateCommand())
}

// generateCommand mounts the CLI's generate commands, which are built on
// github.com/ofkm/cli, by handing each subcommand its raw arguments.
func generateCommand() *cobra.Command {
	group := generate.Command()
	generateCmd := &cobra.Command{Use: group.Name, Aliases: group.Aliases, Short: group.Synopsis}
	for _, def := range group.Commands {
		sub, ok := def.(*cli.Command)
		if !ok {
			continue
		}
		// Help holds the long description; show it with the flags instead of on its own.
		command := *sub
		command.Synopsis, command.Help = cmp.Or(sub.Help, sub.Synopsis), ""
		generateCmd.AddCommand(&cobra.Command{
			Use:                sub.Name,
			Aliases:            sub.Aliases,
			Short:              sub.Synopsis,
			DisableFlagParsing: true,
			RunE: func(cmd *cobra.Command, args []string) error {
				_, err := (&cli.CLI{
					Name:        cmd.Parent().CommandPath(),
					ErrorWriter: io.Discard,
					Commands:    cli.Commands{&command},
					Args:        slices.Concat([]string{command.Name}, args),
				}).Run(cmd.Context())
				return err
			},
		})
	}
	return generateCmd
}

func Execute() {
	ctx := signals.SignalContext(context.Background()) //nolint:forbidigo // Process entry point creates the signal-controlled application context.

	err := rootCmd.ExecuteContext(ctx)
	if err != nil {
		os.Exit(1)
	}
}
