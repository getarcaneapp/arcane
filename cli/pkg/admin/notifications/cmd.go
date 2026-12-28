package notifications

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cobra.Command {
	command := &cobra.Command{
		Use:     "notifications",
		Aliases: []string{"notif", "notify"},
		Short:   "Manage notifications",
	}
	command.AddCommand(newSettingsCmd())
	command.AddCommand(newTestProviderCmd())
	command.AddCommand(newEmailCmd())
	command.AddCommand(newPushCmd())
	return command
}

func newSettingsCmd() *cobra.Command {
	command := &cobra.Command{
		Use:   "settings",
		Short: "Manage notification settings",
	}
	command.AddCommand(newSettingsGetCmd())
	command.AddCommand(newSettingsSetCmd())
	command.AddCommand(newSettingsDeleteCmd())
	return command
}

func newSettingsGetCmd() *cobra.Command {
	command := &cobra.Command{
		Use:          "get [provider]",
		Short:        "List notification providers, or show the settings of one",
		SilenceUsage: true,
		Args:         cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			if len(args) == 1 {
				return printProvider(cmd, c, args[0])
			}

			body, err := c.DoRaw(cmd.Context(), http.MethodGet, clitypes.NotificationsSettings(), nil)
			if err != nil {
				return fmt.Errorf("failed to get settings: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintRawJSON(body)
			}

			var result []types.NotificationSettings
			if decodeErr := json.Unmarshal(body, &result); decodeErr != nil {
				return fmt.Errorf("failed to get settings: %w", decodeErr)
			}

			headers := []string{"ID", "PROVIDER", "ENABLED"}
			rows := make([][]string, len(result))
			for i, setting := range result {
				rows[i] = []string{
					strconv.FormatUint(uint64(setting.ID), 10),
					string(setting.Provider),
					kit.Ternary(setting.Enabled, "Yes", "No"),
				}
			}

			if tableErr := cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "notification providers"}); tableErr != nil {
				return tableErr
			}
			return nil
		},
	}
	return command
}

func printProvider(cmd *cobra.Command, c *client.Client, provider string) error {
	setting, err := c.DoJSON[types.NotificationSettings](cmd.Context(), http.MethodGet, clitypes.NotificationSettingsProvider(provider), nil)
	if err != nil {
		return fmt.Errorf("failed to get settings for %s: %w", provider, err)
	}
	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintJSON(setting)
	}
	output.Header("Notification Settings")
	output.KeyValue("Provider", string(setting.Provider))
	output.KeyValue("Enabled", setting.Enabled)
	output.Header("Configuration")
	for _, key := range slices.Sorted(maps.Keys(setting.Config)) {
		value := setting.Config[key]
		switch value.(type) {
		case map[string]any, []any:
			encoded, encodeErr := json.Marshal(value, json.Deterministic(true))
			if encodeErr != nil {
				return fmt.Errorf("failed to read setting %s: %w", key, encodeErr)
			}
			value = string(encoded)
		}
		output.KeyValue(key, value)
	}
	return nil
}

func newSettingsDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "delete <provider>",
		Short:        "Delete notification provider settings",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			_, lookupErr := c.DoRaw(cmd.Context(), http.MethodGet, clitypes.NotificationSettingsProvider(args[0]), nil)
			if statusErr, ok := errors.AsType[*client.StatusError](lookupErr); ok && statusErr.StatusCode == http.StatusNotFound {
				return fmt.Errorf("no notification settings for %q; see `arcane-cli admin notifications settings get`", args[0])
			}
			if lookupErr != nil {
				return fmt.Errorf("failed to look up notification settings: %w", lookupErr)
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete notification settings for %s?", args[0]),
				Path:           clitypes.NotificationSettingsProvider(args[0]),
				FailureMessage: "failed to delete notification settings",
				SuccessMessage: fmt.Sprintf("Notification settings for %s deleted", args[0]),
			})
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return command
}

func newSettingsSetCmd() *cobra.Command {
	var opts struct {
		provider types.NotificationProvider
		config   string
		file     string
		enabled  bool
	}
	command := &cobra.Command{
		Use:   "set",
		Short: "Create or update notification provider settings",
		Example: "  arcane-cli admin notifications settings set --file provider.json\n" +
			"  arcane-cli admin notifications settings set --provider generic --enabled --provider-config '{\"webhookUrl\":\"https://example.com/notify\"}'",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var req types.NotificationSettings
			if opts.file != "" {
				data, err := cmdutil.ReadInput(cmd, opts.file, "settings file")
				if err != nil {
					return err
				}
				if unmarshalErr := json.Unmarshal(data, &req); unmarshalErr != nil {
					return fmt.Errorf("failed to parse settings file: %w", unmarshalErr)
				}
			}

			if cmd.Flags().Changed("provider") {
				req.Provider = opts.provider
			}
			if cmd.Flags().Changed("enabled") {
				req.Enabled = opts.enabled
			}
			if cmd.Flags().Changed("provider-config") {
				if configErr := json.Unmarshal([]byte(opts.config), &req.Config); configErr != nil {
					return fmt.Errorf("failed to parse --provider-config JSON: %w", configErr)
				}
			}

			if req.Provider == "" {
				return errors.New("provider is required (use --provider or --file)")
			}
			if req.Config == nil {
				return errors.New("config is required (use --provider-config or --file)")
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			body, err := c.DoRaw(cmd.Context(), http.MethodPost, clitypes.NotificationsSettings(), req)
			if err != nil {
				return fmt.Errorf("failed to save notification settings: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintRawJSON(body)
			}

			var result types.NotificationSettings
			if decodeErr := json.Unmarshal(body, &result); decodeErr != nil {
				return fmt.Errorf("failed to save notification settings: %w", decodeErr)
			}
			output.Success("Notification settings for %s saved", result.Provider)
			output.KeyValue("ID", strconv.FormatUint(uint64(result.ID), 10))
			output.KeyValue("Enabled", result.Enabled)
			return nil
		},
	}
	cmdutil.EnumVarP(command, command.Flags(), &opts.provider, "provider", "", "", "Notification provider",
		types.NotificationProviderDiscord, types.NotificationProviderEmail, types.NotificationProviderTelegram,
		types.NotificationProviderSignal, types.NotificationProviderSlack, types.NotificationProviderNtfy,
		types.NotificationProviderPushover, types.NotificationProviderGotify, types.NotificationProviderMatrix,
		types.NotificationProviderGoogleChat, types.NotificationProviderGeneric)
	command.Flags().BoolVar(&opts.enabled, "enabled", false, "Enable the provider")
	command.Flags().StringVar(&opts.config, "provider-config", "", "Provider configuration as a JSON object")
	command.Flags().StringVar(&opts.file, "file", "", "Path to a JSON file with provider, enabled, and config fields, or - for standard input")
	return command
}

func newTestProviderCmd() *cobra.Command {
	var opts struct {
		sample string
	}
	command := &cobra.Command{
		Use:          "test <provider>",
		Short:        "Test a notification provider",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.NotificationTestResponse]{
				Method:         http.MethodPost,
				Path:           cmdutil.AppendQuery(clitypes.NotificationSettingsProviderAction(args[0], "test"), url.Values{"type": {opts.sample}}),
				FailureMessage: "failed to test notification provider",
				Render: func(data types.NotificationTestResponse) error {
					output.Success("Test notification sent through %s", args[0])
					if data.Warning != "" {
						output.Warning("%s", data.Warning)
					}
					return nil
				},
			})
		},
	}
	cmdutil.EnumVarP(command, command.Flags(), &opts.sample, "type", "", "simple", "Notification to send as a sample", sampleTypes...)
	return command
}
