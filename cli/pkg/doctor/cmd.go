package doctor

import (
	"errors"
	"slices"
	"strings"

	"github.com/ofkm/cli"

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

func Command() *cli.Command {
	cmd := &cli.Command{
		Name:     "doctor",
		Synopsis: "Run CLI diagnostics",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			app, ok := runtime.From(cmd.Ctx)
			if !ok {
				created, err := runtime.New(cmd.Ctx, runtime.Options{})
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
					Details: kit.Ternary(serverConfigured, cfg.ServerURL, "server_url is not configured (run `arcane config set server-url <url>`)"),
				},
				{Name: "agent", Status: "ok", Details: kit.Ternary(app.AllEnvironments(), "all", app.EnvID())},
				{
					Name:    "auth",
					Status:  kit.Ternary(hasAuth, "ok", "fail"),
					Details: kit.Ternary(hasAuth, "credentials configured", "authentication is not configured (run `arcane config set api-key ...` or `arcane auth login`)"),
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
					err = c.TestConnection(cmd.Ctx)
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
				rows := make([][]string, len(rep.Checks))
				for i, item := range rep.Checks {
					rows[i] = []string{item.Name, item.Status, item.Details}
				}
				if tableErr := output.Table([]string{"CHECK", "STATUS", "DETAILS"}, rows); tableErr != nil {
					return tableErr
				}
				if rep.Healthy {
					output.Success("Doctor checks passed")
				} else {
					output.Warning("Doctor found issues")
				}
			}

			if !rep.Healthy {
				return errors.New("diagnostics failed")
			}
			return nil
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, cmd)
	return cmd
}
