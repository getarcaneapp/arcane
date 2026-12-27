package settings

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newCategoriesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "categories",
		Short:        "List the groups of settings",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			categories, err := c.DoJSON[[]types.Category](cmd.Context(), http.MethodGet, clitypes.SettingsCategories(), nil)
			if err != nil {
				return fmt.Errorf("failed to list setting categories: %w", err)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(categories)
			}
			rows := make([][]string, len(categories))
			for i, category := range categories {
				rows[i] = []string{category.ID, category.Title, strconv.Itoa(len(category.Settings)), category.Description}
			}
			return cmdutil.PrintTable(cmd, []string{"ID", "NAME", "SETTINGS", "DESCRIPTION"}, rows, cmdutil.TableSummary{Resource: "categories"})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, cmd)
	return cmd
}

func newSearchCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "search <text>",
		Short:        "Find a setting by name, description or keyword",
		Example:      "  arcane-cli settings search polling",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			result, err := c.DoJSON[types.SearchResponse](cmd.Context(), http.MethodPost, clitypes.SettingsSearch(), types.SearchRequest{Query: args[0]})
			if err != nil {
				return fmt.Errorf("failed to search settings: %w", err)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result)
			}
			var rows [][]string
			for _, category := range result.Results {
				if len(category.MatchingSettings) == 0 {
					rows = append(rows, []string{"", "", category.Title, "", category.Description})
				}
				for _, setting := range category.MatchingSettings {
					rows = append(rows, []string{setting.Key, setting.Label, category.Title, setting.Type, setting.Description})
				}
			}
			if printErr := cmdutil.PrintTable(cmd, []string{"KEY", "NAME", "CATEGORY", "TYPE", "DESCRIPTION"}, rows, cmdutil.TableSummary{Resource: "settings"}); printErr != nil {
				return printErr
			}
			if len(rows) > 0 {
				output.Info("Change one with `arcane-cli settings set <key> <value>`")
			}
			return nil
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, cmd)
	return cmd
}
