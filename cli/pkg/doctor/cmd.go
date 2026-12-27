package doctor

import (
	"errors"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/config"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
)

type (
	checkResult struct {
		Name    string `json:"name"`
		Status  string `json:"status"`
		Details string `json:"details,omitempty"`
	}

	report struct {
		Checks  []checkResult `json:"checks"`
		Healthy bool          `json:"healthy"`
	}
)

func Command() *cobra.Command {
	return &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeGlobal},
		Use:          "doctor",
		Short:        "Check the CLI configuration and server connection",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			app, ok := runtime.From(cmd.Context())
			if !ok {
				created, err := runtime.New(cmd.Context(), runtime.Options{})
				if err != nil {
					return err
				}
				app = created
			}

			cfg := app.Config()
			if cfg == nil {
				return errors.New("configuration unavailable")
			}

			path, _ := config.ConfigPath()
			serverConfigured, hasAuth := strings.TrimSpace(cfg.ServerURL) != "", cfg.HasAuth()
			checks := []checkResult{
				{Name: "config_path", Status: "ok", Details: path},
				{
					Name:    "server_url",
					Status:  kit.Ternary(serverConfigured, "ok", "fail"),
					Details: kit.Ternary(serverConfigured, cfg.ServerURL, "server_url is not configured (run `arcane-cli config set server-url <url>`)"),
				},
				{Name: "agent", Status: "ok", Details: kit.Ternary(app.AllEnvironments(), "all", app.EnvID())},
				{
					Name:    "auth",
					Status:  kit.Ternary(hasAuth, "ok", "fail"),
					Details: kit.Ternary(hasAuth, "credentials configured", "authentication is not configured (run `arcane-cli config set api-key ...` or `arcane-cli auth login`)"),
				},
			}

			switch {
			case !serverConfigured:
				checks = append(checks, checkResult{Name: "api_connection", Status: "skip", Details: "server_url missing"})
			case !hasAuth:
				checks = append(checks, checkResult{Name: "api_connection", Status: "skip", Details: "auth missing"})
			default:
				c, err := app.Client()
				if err == nil {
					err = c.TestConnection(cmd.Context())
				}
				if err != nil {
					checks = append(checks, checkResult{Name: "api_connection", Status: "fail", Details: err.Error()})
				} else {
					checks = append(checks, checkResult{Name: "api_connection", Status: "ok", Details: "connected"})
				}
			}
			rep := report{
				Healthy: !slices.ContainsFunc(checks, func(item checkResult) bool { return item.Status == "fail" }),
				Checks:  checks,
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				if printErr := cmdutil.PrintJSON(rep); printErr != nil {
					return printErr
				}
			} else {
				output.Header("Arcane CLI Diagnostics")
				labels := map[string]string{
					"config_path":    "Config file",
					"server_url":     "Server URL",
					"agent":          "Agent",
					"auth":           "Credentials",
					"api_connection": "Server connection",
				}
				rows := make([][]string, len(rep.Checks))
				for i, item := range rep.Checks {
					rows[i] = []string{labels[item.Name], item.Status, item.Details}
				}
				if tableErr := output.Table([]string{"CHECK", "STATUS", "DETAILS"}, rows); tableErr != nil {
					return tableErr
				}
				if rep.Healthy {
					output.Success("Everything looks good")
				} else {
					output.Warning("Some checks failed")
				}
			}

			if !rep.Healthy {
				return errors.New("diagnostics failed")
			}
			return nil
		},
	}
}
