package notifications

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ofkm/cli"

	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/help"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var providerRef = cmdutil.ResourceRef[types.NotificationSettings, types.NotificationSettings]{
	EnvironmentScoped: true,
	Singular:          "provider", Plural: "providers",
	IDHint: "the identifier", ListCmd: "arcane-cli admin notifications settings get",
	GetPath:  func(_, identifier string) string { return clitypes.NotificationSettingsProvider(identifier) },
	ListPath: func(string) string { return clitypes.NotificationsSettings() },
	Matches: func(item types.NotificationSettings, lower, original string) bool {
		return strings.EqualFold(string(item.Provider), original)
	},
	Label:        func(item types.NotificationSettings) string { return string(item.Provider) },
	Promote:      func(item types.NotificationSettings) *types.NotificationSettings { return &item },
	IdentifierOf: func(item types.NotificationSettings) string { return string(item.Provider) },
}

func Command() *cli.Command {
	command := &cli.Command{
		Name:     "notifications",
		Aliases:  []string{"notif", "notify"},
		Synopsis: "Manage notifications",
		Commands: cli.Commands{
			newSettingsCmd(),
			newTestProviderCmd(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeResource, command)
	return command
}

func newSettingsCmd() *cli.Command {
	command := &cli.Command{
		Name:     "settings",
		Synopsis: "Manage notification settings",
		Commands: cli.Commands{
			newSettingsGetCmd(),
			newSettingsSetCmd(),
			newSettingsDeleteCmd(),
		},
	}
	return command
}

func newSettingsGetCmd() *cli.Command {
	command := &cli.Command{
		Name:     "get",
		Synopsis: "Get notification settings",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			body, err := c.DoRaw(cmd.Ctx, http.MethodGet, clitypes.NotificationsSettings(), nil)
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
					strconv.FormatBool(setting.Enabled),
				}
			}

			if tableErr := cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "notification settings"}); tableErr != nil {
				return tableErr
			}
			return nil
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, command)
	return command
}

func newSettingsDeleteCmd() *cli.Command {
	command := &cli.Command{
		Name:     "delete",
		Synopsis: "Delete notification provider settings",
		Usage:    "<provider>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Force deletion without confirmation"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				force bool
			}{
				force: cmd.Flag[bool]("force"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete notification settings for %s?", cmd.Args[0]),
				Path:           clitypes.NotificationSettingsProvider(cmd.Args[0]),
				FailureMessage: "failed to delete notification settings",
				SuccessMessage: fmt.Sprintf("Notification settings for %s deleted successfully", cmd.Args[0]),
			})
		},
	}
	cmdutil.SetResource(providerRef, command)
	return command
}

func newSettingsSetCmd() *cli.Command {
	command := &cli.Command{
		Name:     "set",
		Synopsis: "Create or update notification provider settings",
		Help: "Create or update notification provider settings" + help.Examples + "  arcane admin notifications settings set --file provider.json\n" +
			"  arcane admin notifications settings set --provider generic --enabled --provider-config '{\"webhookUrl\":\"https://example.com/notify\"}'",
		Flags: cli.Flags{
			cmdutil.Enum(cli.Flag[types.NotificationProvider]{Name: "provider", Usage: "Notification provider"},
				types.NotificationProviderDiscord, types.NotificationProviderEmail, types.NotificationProviderTelegram,
				types.NotificationProviderSignal, types.NotificationProviderSlack, types.NotificationProviderNtfy, types.NotificationProviderPushover,
				types.NotificationProviderGotify, types.NotificationProviderMatrix, types.NotificationProviderGoogleChat,
				types.NotificationProviderGeneric,
			),
			cli.Flag[bool]{Name: "enabled", Usage: "Enable the provider"},
			cli.Flag[string]{Name: "provider-config", Usage: "Provider configuration as a JSON object"},
			cli.Flag[string]{Name: "file", Usage: "Path to a JSON file with provider, enabled, and config fields"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				provider types.NotificationProvider
				config   string
				file     string
				enabled  bool
			}{
				provider: cmd.Flag[types.NotificationProvider]("provider"),
				enabled:  cmd.Flag[bool]("enabled"),
				config:   cmd.Flag[string]("provider-config"),
				file:     cmd.Flag[string]("file"),
			}

			var req types.NotificationSettings
			if opts.file != "" {
				filePath, err := filepath.Abs(opts.file)
				if err != nil {
					return fmt.Errorf("failed to read settings file: %w", err)
				}
				data, err := acfs.Host{Special: true}.ReadFile(cmd.Ctx, filePath)
				if err != nil {
					return fmt.Errorf("failed to read settings file: %w", err)
				}
				if unmarshalErr := json.Unmarshal(data, &req); unmarshalErr != nil {
					return fmt.Errorf("failed to parse settings file: %w", unmarshalErr)
				}
			}

			if cmd.Flags.IsSet("provider") {
				req.Provider = opts.provider
			}
			if cmd.Flags.IsSet("enabled") {
				req.Enabled = opts.enabled
			}
			if cmd.Flags.IsSet("provider-config") {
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

			body, err := c.DoRaw(cmd.Ctx, http.MethodPost, clitypes.NotificationsSettings(), req)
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
			output.Success("Notification settings for %s saved successfully", result.Provider)
			output.KeyValue("ID", strconv.FormatUint(uint64(result.ID), 10))
			output.KeyValue("Enabled", strconv.FormatBool(result.Enabled))
			return nil
		},
	}
	cmdutil.SetScope(cmdutil.ScopeAll, command)
	return command
}

func newTestProviderCmd() *cli.Command {
	command := &cli.Command{
		Name:     "test",
		Synopsis: "Test a notification provider",
		Usage:    "<provider>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.NotificationTestResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.NotificationSettingsProviderAction(cmd.Args[0], "test"),
				FailureMessage: "failed to test notification provider",
				Render: func(types.NotificationTestResponse) error {
					output.Success("%s", fmt.Sprintf("Notification test for %s successful", cmd.Args[0]))
					return nil
				},
			})
		},
	}
	cmdutil.SetResource(providerRef, command)
	return command
}
