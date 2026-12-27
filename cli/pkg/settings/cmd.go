package settings

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	settingsListConfig struct {
		endpoint       func(*cobra.Command, string) (string, error)
		failureMessage string
		totalLabel     string
	}
)

func Command() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "settings",
		Aliases: []string{"setting"},
		Short:   "Manage settings",
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	scoped := []*cobra.Command{newListCmd(), newUpdateCmd(), newSetCmd()}
	for _, child := range scoped {
		child.Flags().String("scope", "agent", "Settings scope: agent, manager (app-wide), or authentication (global admin only)")
		child.PreRunE = prepareScope
	}
	cmd.AddCommand(append(scoped, newPublicCmd(), newCategoriesCmd(), newSearchCmd())...)
	return cmd
}

func prepareScope(cmd *cobra.Command, args []string) error {
	scope, err := cmd.Flags().GetString("scope")
	if err != nil {
		return err
	}
	if scope != "agent" {
		cmdutil.SetScope(cmdutil.ScopeGlobal, cmd)
	}
	if cmd.Name() == "set" {
		cmd.Annotations["arcane:prompt"] = "Set " + args[0]
		key := strings.ToLower(args[0])
		if args[1] != "-" && !strings.HasSuffix(key, "token") && !strings.HasSuffix(key, "secret") && !strings.HasSuffix(key, "password") {
			cmd.Annotations["arcane:prompt"] += fmt.Sprintf(" to %q", args[1])
		}
	}
	return nil
}

func settingsEndpoint(cmd *cobra.Command, envID string) (string, error) {
	scope, err := cmd.Flags().GetString("scope")
	if err != nil {
		return "", err
	}
	switch scope {
	case "agent":
		return clitypes.Settings(envID), nil
	case "manager":
		return clitypes.ManagerSettings(), nil
	case "authentication":
		return clitypes.AuthenticationSettings(), nil
	default:
		return "", fmt.Errorf("invalid scope %q: must be agent, manager, or authentication", scope)
	}
}

func newListCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List settings",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSettingsList(cmd, settingsListConfig{
				endpoint:       settingsEndpoint,
				failureMessage: "failed to get settings",
				totalLabel:     "settings",
			})
		},
	}
}

func newUpdateCmd() *cobra.Command {
	var opts struct {
		file string
		data []byte
	}
	cmd := &cobra.Command{
		Use:          "update",
		Short:        "Update settings from a JSON file",
		Example:      `  arcane-cli settings update --file settings.json`,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.data == nil {
				data, err := cmdutil.ReadInput(cmd, opts.file, "settings file")
				if err != nil {
					return err
				}
				opts.data = data
			}

			var req types.SettingsUpdate
			if unmarshalErr := json.Unmarshal(opts.data, &req); unmarshalErr != nil {
				return fmt.Errorf("failed to parse settings file: %w", unmarshalErr)
			}

			return runSettingsUpdate(cmd, req)
		},
	}
	cmdutil.SetScope(cmdutil.ScopeAll, cmd)
	cmd.Flags().StringVarP(&opts.file, "file", "f", "", "Path to a JSON file that maps setting keys to values, or - for standard input")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}

func newSetCmd() *cobra.Command {
	var typed string
	cmd := &cobra.Command{
		Use:   "set <key> <value>",
		Short: "Set one setting",
		Long:  "Set one setting. Pass - as the value to type it at a hidden prompt or read it from stdin, so that a secret stays out of your shell history and the process list.",
		Example: `  arcane-cli settings set pollingInterval "0 * * * *"
  arcane-cli settings set --scope authentication oidcClientSecret - < secret.txt`,
		SilenceUsage: true,
		Args:         cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			value := args[1]
			if value == "-" && typed == "" {
				secret, err := cmdutil.ReadSecret(cmd, "-", "Setting value", "")
				if err != nil {
					return err
				}
				typed = secret
			}
			if value == "-" {
				value = typed
			}
			return runSettingsUpdate(cmd, types.SettingsUpdate{args[0]: value})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeAll, cmd)
	return cmd
}

func runSettingsUpdate(cmd *cobra.Command, update types.SettingsUpdate) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	endpoint, err := settingsEndpoint(cmd, c.EnvID())
	if err != nil {
		return err
	}
	keys := strings.Join(slices.Sorted(maps.Keys(update)), ", ")
	if app, ok := runtime.From(cmd.Context()); ok && app.AllEnvironments() {
		confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: fmt.Sprintf("Change %s for the whole Arcane server?", keys)})
		if confirmErr != nil || !confirmed {
			return confirmErr
		}
	}
	resp, err := c.Request(cmd.Context(), http.MethodPatch, endpoint, update)
	if err != nil {
		return fmt.Errorf("failed to update settings: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if statusErr, ok := errors.AsType[*client.StatusError](cmdutil.EnsureSuccessStatus(resp)); ok {
		var problem struct {
			Detail string `json:"detail"`
		}
		if statusErr.StatusCode == http.StatusBadRequest && json.Unmarshal([]byte(statusErr.Body), &problem) == nil && problem.Detail != "" {
			return errors.New(problem.Detail)
		}
		return fmt.Errorf("failed to update settings: %w", statusErr)
	}

	var snapshot types.SettingsSnapshot
	if decodeErr := cmdutil.DecodeJSON(resp, &snapshot); decodeErr != nil {
		return fmt.Errorf("failed to update settings: %w", decodeErr)
	}
	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintJSON(snapshot)
	}
	output.Success("%s %s updated", kit.Ternary(len(update) == 1, "Setting", "Settings"), keys)
	return nil
}

func newPublicCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "public",
		Short:        "List settings that need no sign-in to read",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSettingsList(cmd, settingsListConfig{
				endpoint: func(_ *cobra.Command, envID string) (string, error) {
					return clitypes.SettingsPublic(envID), nil
				},
				failureMessage: "failed to get public settings",
				totalLabel:     "public settings",
			})
		},
	}
}

func runSettingsList(cmd *cobra.Command, cfg settingsListConfig) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	endpoint, err := cfg.endpoint(cmd, c.EnvID())
	if err != nil {
		return err
	}
	result, err := c.DoJSON[types.SettingsSnapshot](cmd.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("%s: %w", cfg.failureMessage, err)
	}

	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintJSON(result)
	}

	headers := []string{"KEY", "TYPE", "VALUE", "SOURCE", "LOCKED"}
	rows := make([][]string, len(result.Settings))
	for i, s := range result.Settings {
		rows[i] = []string{s.Key, s.Type, s.Value, s.Source, kit.Ternary(s.Locked, cmp.Or(s.LockReason, "Yes"), "No")}
	}

	return cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: cfg.totalLabel})
}
