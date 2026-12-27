package plugin

import (
	"fmt"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/plugin"
)

func Command() *cobra.Command {
	var dest string
	var targets []string
	var index bool
	cmd := &cobra.Command{
		Use:     "plugin",
		Aliases: []string{"plugins"},
		Short:   "Install, run and develop Arcane plugins",
	}
	build := &cobra.Command{
		Use:   "build [directory]",
		Short: "Build a trusted Go plugin and run it locally to generate its manifest",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := plugin.Build(cmd.Context(), plugin.BuildOptions{
				Dir:     cmd.Flags().Arg(0),
				Archive: dest,
				Targets: targets,
				Index:   index,
			})
			if err != nil {
				return err
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(map[string]string{"path": path})
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), path)
			return err
		},
	}
	build.Flags().StringSliceVar(&targets, "target", nil, "Target os-arch (repeatable, defaults to all Arcane release platforms and this machine)")
	build.Flags().StringVarP(&dest, "archive", "o", "", "ZIP path (default <plugin-id>.zip)")
	build.Flags().BoolVar(&index, "index", false, "Also write index.json next to the ZIP. Attach both to a GitHub release to make the repository installable")
	cmd.AddCommand(
		build,
		newListCmd(),
		newGetCmd(),
		newStoreCmd(),
		newInstallCmd(),
		newUninstallCmd(),
		newImportCmd(),
		newRegistriesCmd(),
		newSignInCmd(),
		newPageCmd(),
		newCallCmd(),
	)
	cmdutil.SetScope(cmdutil.ScopeGlobal, cmd)
	return cmd
}
