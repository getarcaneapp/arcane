package cli

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"getarcane.dev/arcane/v3/api"
	pluginInternal "getarcane.dev/arcane/v3/internal/plugin"
)

func init() {
	cmd := &cobra.Command{Use: "plugin", Short: "Inspect Arcane plugin hooks"}
	cmd.AddCommand(&cobra.Command{
		Use: "hooks", Short: "List hooks and their required API permissions", Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintln(out, "auth.signIn  lifecycle.start  lifecycle.stop  event.*  schedule.<method>")
			_, _ = fmt.Fprintln(out, "ui.app  ui.sidebar  ui.dashboard.widget  ui.container.tab  ui.container.actions  ui.<project|container|image|network|volume>.actions.<method>")
			ops := api.SetupAPIForSpec().ByID
			for _, id := range slices.Sorted(maps.Keys(ops)) {
				perm, actions := pluginInternal.ActionPermissions(ops[id])
				if perm == "" && len(actions) == 0 {
					continue
				}
				if len(actions) > 0 {
					var choices []string
					for _, key := range slices.Sorted(maps.Keys(actions)) {
						choices = append(choices, key+"="+actions[key])
					}
					perm = strings.Join(choices, ", ")
				}
				_, _ = fmt.Fprintf(out, "action.before.%s  action.after.%s  %s  %s\n", id, id, ops[id].Method, perm)
			}
		},
	})
	rootCmd.AddCommand(cmd)
}
