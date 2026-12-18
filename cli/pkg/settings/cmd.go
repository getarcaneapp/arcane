package settings

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	settingsListConfig struct {
		endpoint       func(*cli.Context, string) (string, error)
		failureMessage string
		totalLabel     string
	}
)

var scopeFlag = cli.Flag[string]{Name: "scope", Default: "agent", Usage: "Settings scope: agent, manager (app-wide), or authentication (global admin only)"}

func Command() *cli.Command {
	cmd := &cli.Command{
		Name:     "settings",
		Aliases:  []string{"setting"},
		Synopsis: "Manage settings",
		Commands: cli.Commands{newListCmd(), newUpdateCmd(), newSetCmd(), newPublicCmd()},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func settingsEndpoint(cmd *cli.Context, envID string) (string, error) {
	switch scope := cmd.Flag[string]("scope"); scope {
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

func newListCmd() *cli.Command {
	return &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List settings",
		Flags:    cli.Flags{scopeFlag},
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			return runSettingsList(cmd, settingsListConfig{
				endpoint:       settingsEndpoint,
				failureMessage: "failed to get settings",
				totalLabel:     "settings",
			})
		},
	}
}

func newUpdateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "update",
		Synopsis: "Update settings",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "file", Short: "f", Usage: "Settings JSON file", Required: true},
			scopeFlag,
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				file string
			}{
				file: cmd.Flag[string]("file"),
			}

			filePath, err := filepath.Abs(opts.file)
			if err != nil {
				return fmt.Errorf("failed to read file %s: %w", opts.file, err)
			}
			data, err := acfs.Host{Special: true}.ReadFile(cmd.Ctx, filePath)
			if err != nil {
				return fmt.Errorf("failed to read file %s: %w", opts.file, err)
			}

			var req types.SettingsUpdate
			if unmarshalErr := json.Unmarshal(data, &req); unmarshalErr != nil {
				return fmt.Errorf("failed to parse settings file: %w", unmarshalErr)
			}

			return runSettingsUpdate(cmd, req)
		},
	}
	cmdutil.SetScope(cmdutil.ScopeAll, cmd)
	return cmd
}

func newSetCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "set",
		Synopsis: "Set one setting",
		Usage:    "<key> <value>",
		Flags:    cli.Flags{scopeFlag},
		Before:   cmdutil.ExactArgs(2),
		Run: func(cmd *cli.Context) error {
			return runSettingsUpdate(cmd, types.SettingsUpdate{cmd.Args[0]: cmd.Args[1]})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeAll, cmd)
	return cmd
}

func runSettingsUpdate(cmd *cli.Context, update types.SettingsUpdate) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	endpoint, err := settingsEndpoint(cmd, c.EnvID())
	if err != nil {
		return err
	}
	resp, err := c.Request(cmd.Ctx, http.MethodPatch, endpoint, update)
	if err != nil {
		return fmt.Errorf("failed to update settings: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if statusErr, ok := errors.AsType[*cmdutil.HTTPStatusError](cmdutil.EnsureSuccessStatus(resp)); ok {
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
	output.Success("Settings updated successfully")
	return nil
}

func newPublicCmd() *cli.Command {
	return &cli.Command{
		Name:     "public",
		Synopsis: "List public settings",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			return runSettingsList(cmd, settingsListConfig{
				endpoint: func(_ *cli.Context, envID string) (string, error) {
					return clitypes.SettingsPublic(envID), nil
				},
				failureMessage: "failed to get public settings",
				totalLabel:     "public settings",
			})
		},
	}
}

func runSettingsList(cmd *cli.Context, cfg settingsListConfig) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	endpoint, err := cfg.endpoint(cmd, c.EnvID())
	if err != nil {
		return err
	}
	result, err := c.DoJSON[types.SettingsSnapshot](cmd.Ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("%s: %w", cfg.failureMessage, err)
	}

	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintJSON(result)
	}

	headers := []string{"KEY", "TYPE", "VALUE", "SOURCE", "LOCKED"}
	rows := make([][]string, len(result.Settings))
	for i, s := range result.Settings {
		rows[i] = []string{s.Key, s.Type, s.Value, s.Source, kit.Ternary(s.Locked, cmp.Or(s.LockReason, "yes"), "no")}
	}

	return cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: cfg.totalLabel})
}
