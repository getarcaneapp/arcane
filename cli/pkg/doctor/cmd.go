package doctor

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/config"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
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

			if fileErr := config.RequireFile(); fileErr != nil {
				checks[0] = checkResult{Name: "config_path", Status: "fail", Details: fileErr.Error()}
			}

			switch {
			case !serverConfigured:
				checks = append(checks, checkResult{Name: "api_connection", Status: "skip", Details: "server_url missing"})
			case !hasAuth:
				checks = append(checks, checkResult{Name: "api_connection", Status: "skip", Details: "auth missing"})
			default:
				c, err := app.Client()
				if err == nil {
					_, err = c.DoRaw(cmd.Context(), http.MethodGet, clitypes.Health(), nil)
				}
				if err != nil {
					checks = append(checks, checkResult{Name: "api_connection", Status: "fail", Details: err.Error()})
					break
				}
				checks = append(checks, checkResult{Name: "api_connection", Status: "ok", Details: "connected"})
				if _, authErr := c.DoRaw(cmd.Context(), http.MethodGet, clitypes.AuthMe(), nil); authErr != nil {
					checks[len(checks)-2] = checkResult{Name: "auth", Status: "fail", Details: "the server did not accept your credentials: " + authErr.Error()}
				}
				if resolveErr := app.ResolveOverride(cmd.Context()); resolveErr != nil {
					checks[2] = checkResult{Name: "agent", Status: "fail", Details: resolveErr.Error()}
				}
				checks = append(checks, serverChecks(cmd.Context(), c)...)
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
					"database":       "Server database",
					"docker":         "Server Docker",
				}
				rows := make([][]string, len(rep.Checks))
				for i, item := range rep.Checks {
					rows[i] = []string{cmp.Or(labels[item.Name], item.Name), item.Status, item.Details}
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

func serverChecks(ctx context.Context, c *client.Client) []checkResult {
	body, err := c.DoRaw(ctx, http.MethodGet, clitypes.HealthReady(), nil)
	if statusErr, ok := errors.AsType[*client.StatusError](err); ok {
		body = []byte(statusErr.Body)
	}
	var ready types.ReadinessResponse
	if json.Unmarshal(body, &ready) != nil {
		return nil
	}
	checks := make([]checkResult, 0, len(ready.Checks))
	for _, name := range slices.Sorted(maps.Keys(ready.Checks)) {
		result := ready.Checks[name]
		switch result {
		case "ok":
			checks = append(checks, checkResult{Name: name, Status: "ok", Details: "reachable from the server"})
		case "disabled":
			checks = append(checks, checkResult{Name: name, Status: "skip", Details: "turned off on the server"})
		default:
			checks = append(checks, checkResult{Name: name, Status: "fail", Details: result})
		}
	}
	return checks
}
