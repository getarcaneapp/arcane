package system

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cli.Command {
	cmd := &cli.Command{
		Name:     "system",
		Aliases:  []string{"sys"},
		Synopsis: "System operations",
		Commands: cli.Commands{
			newPruneCmd(),
			newDockerInfoCmd(),
			newSystemContainersCmd(),
			newConvertCmd(),
			newUpgradeCmd(),
		},
	}
	return cmd
}

func newPruneCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "prune",
		Synopsis: "Prune all unused resources",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			confirmed, confirmationErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: "Are you sure you want to prune all unused resources?"})
			if confirmationErr != nil || !confirmed {
				return confirmationErr
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.PruneAllResult]{
				Method:         http.MethodPost,
				Path:           clitypes.SystemPrune(c.EnvID()),
				FailureMessage: "failed to prune",
				Body: types.PruneAllRequest{
					Containers: &types.PruneContainersOptions{Mode: types.PruneContainerModeStopped},
					Images:     &types.PruneImagesOptions{Mode: types.PruneImageModeDangling},
					Networks:   &types.PruneNetworksOptions{Mode: types.PruneNetworkModeUnused},
				},
				Render: func(data types.PruneAllResult) error {
					if app, ok := runtime.From(cmd.Ctx); ok && app.AllConfirmed {
						output.Success("System prune started")
						return nil
					}
					output.Header("System Prune Results")
					output.KeyValue("Space Reclaimed", output.UnsignedBytes(data.SpaceReclaimed))
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeMergedAction, cmd)
	return cmd
}

func newDockerInfoCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "info",
		Aliases:  []string{"docker-info"},
		Synopsis: "Get Docker daemon information",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			// This endpoint returns dockerinfo.Info directly, not wrapped in an
			// ApiResponse envelope.
			body, err := c.DoRaw(cmd.Ctx, http.MethodGet, clitypes.SystemDockerInfo(c.EnvID()), nil)
			if err != nil {
				return fmt.Errorf("failed to get docker info: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintRawJSON(body)
			}
			var result types.DockerInfo
			if decodeErr := json.Unmarshal(body, &result); decodeErr != nil {
				return fmt.Errorf("failed to get docker info: failed to decode response: %w", decodeErr)
			}

			output.Header("Docker Info")
			output.KeyValue("API Version", result.APIVersion)
			output.KeyValue("OS", result.Os)
			output.KeyValue("Architecture", result.Arch)
			output.KeyValue("Go Version", result.GoVersion)
			return nil
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newSystemContainersCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "containers",
		Synopsis: "Bulk container operations",
		Commands: cli.Commands{
			newContainersStartCmd(),
			newContainersStopCmd(),
		},
	}
	return cmd
}

func newContainersStartCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "start",
		Synopsis: "Start all containers",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "stopped", Usage: "Only start containers that are currently stopped"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				startStoppedOnlyFlag bool
			}{
				startStoppedOnlyFlag: cmd.Flag[bool]("stopped"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerActionResult]{
				Method:         http.MethodPost,
				Path:           clitypes.SystemContainersAction(c.EnvID(), kit.Ternary(opts.startStoppedOnlyFlag, "startstopped", "startall")),
				FailureMessage: "failed to start containers",
				Render: func(types.ContainerActionResult) error {
					output.Success("%s", kit.Ternary(opts.startStoppedOnlyFlag, "Started all stopped containers", "Started all containers"))
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeAll, cmd)
	return cmd
}

func newContainersStopCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "stop",
		Synopsis: "Stop all containers",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerActionResult]{
				Method:         http.MethodPost,
				Path:           clitypes.SystemContainersAction(c.EnvID(), "stopall"),
				FailureMessage: "failed to stop all containers",
				Render:         func(types.ContainerActionResult) error { output.Success("%s", "Stopped all containers"); return nil },
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeAll, cmd)
	return cmd
}

func newConvertCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "convert",
		Synopsis: "Convert docker run command to compose",
		Usage:    "<docker-run-command>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resp, err := c.Request(cmd.Ctx, http.MethodPost, clitypes.SystemConvert(c.EnvID()), types.ConvertDockerRunRequest{DockerRunCommand: cmd.Args[0]})
			if err != nil {
				return fmt.Errorf("failed to convert command: %w", err)
			}
			defer func() { _ = resp.Body.Close() }()
			body, readErr := cmdutil.ReadJSONBody(resp)
			if readErr != nil {
				return fmt.Errorf("failed to convert command: %w", readErr)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintRawJSON(body)
			}
			var result types.ConvertDockerRunResponse
			if decodeErr := json.Unmarshal(body, &result); decodeErr != nil {
				return fmt.Errorf("failed to convert command: failed to decode response: %w", decodeErr)
			}

			output.Header("Conversion Result")
			if result.ServiceName != "" {
				_, _ = fmt.Fprintf(output.Stdout(), "Service: %s\n\n", result.ServiceName)
			}
			if result.DockerCompose != "" {
				_, _ = fmt.Fprintln(output.Stdout(), "Docker Compose:")
				_, _ = fmt.Fprintln(output.Stdout(), result.DockerCompose)
			}
			if result.EnvVars != "" {
				_, _ = fmt.Fprintln(output.Stdout(), "Environment Variables:")
				_, _ = fmt.Fprintln(output.Stdout(), result.EnvVars)
			}
			return nil
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newUpgradeCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "upgrade",
		Synopsis: "Trigger system upgrade",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Skip confirmation"},
			cli.Flag[bool]{Name: "all", Usage: "Update all agents with available updates"},
			cli.Flag[bool]{Name: "status", Usage: "Show the status of the latest upgrade job (requires --all)"},
			cli.Flag[bool]{Name: "check", Usage: "Only check whether an upgrade is available"},
		},
		Before: func(cmd *cli.Context) error {
			if err := cmdutil.NoArgs(cmd); err != nil {
				return err
			}
			if cmd.Flag[bool]("status") && !cmd.Flag[bool]("all") {
				return errors.New("--status requires --all")
			}
			return cmdutil.ExclusiveFlags(cmd, "check", "all")
		},
		Run: func(cmd *cli.Context) error {
			opts := struct{ force, all, status, check bool }{
				force:  cmd.Flag[bool]("force"),
				all:    cmd.Flag[bool]("all"),
				status: cmd.Flag[bool]("status"),
				check:  cmd.Flag[bool]("check"),
			}

			app, _ := runtime.From(cmd.Ctx)
			switch {
			case opts.check:
				return cmdutil.RunEnvironments(cmd, runUpgradeCheck, false)
			case app.AllEnvironments() || opts.all:
				return runUpgradeAll(cmd, opts.force, opts.status)
			default:
				confirmed, confirmationErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: "Are you sure you want to upgrade the system?", Force: opts.force})
				if confirmationErr != nil || !confirmed {
					return confirmationErr
				}
				c, err := cmdutil.ClientFromCommand(cmd)
				if err != nil {
					return err
				}
				return cmdutil.Run(cmd, c, cmdutil.Spec[any]{
					Method:         http.MethodPost,
					Path:           clitypes.SystemUpgrade(c.EnvID()),
					FailureMessage: "failed to upgrade system",
					Render:         func(any) error { output.Success("System upgrade initiated"); return nil },
				})
			}
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, cmd)
	return cmd
}

func runUpgradeCheck(cmd *cli.Context) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}
	// Upgrade checks return a direct payload rather than an API envelope.
	body, err := c.DoRaw(cmd.Ctx, http.MethodGet, clitypes.SystemUpgradeCheck(c.EnvID()), nil)
	if err != nil {
		return fmt.Errorf("failed to check for upgrades: %w", err)
	}
	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintRawJSON(body)
	}
	var result types.UpgradeCheckResult
	if decodeErr := json.Unmarshal(body, &result); decodeErr != nil {
		return fmt.Errorf("failed to check for upgrades: failed to decode response: %w", decodeErr)
	}
	output.Header("Upgrade Check")
	output.KeyValue("Can Upgrade", strconv.FormatBool(result.CanUpgrade))
	output.KeyValue("Message", result.Message)
	if result.Error {
		output.KeyValue("Error", "true")
	}
	return nil
}

func runUpgradeAll(cmd *cli.Context, force, status bool) error {
	app, _ := runtime.From(cmd.Ctx)
	if app.AllEnvironments() {
		environments, discoveryErr := app.Environments(cmd.Ctx)
		if discoveryErr != nil {
			return discoveryErr
		}
		if len(environments) == 0 {
			return errors.New("no enabled agents available")
		}
		app.SelectEnvironment("0")
		defer app.SelectEnvironment("")
	}
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}
	if status {
		return cmdutil.Run(cmd, c, cmdutil.Spec[types.UpgradeJob]{
			Method:         http.MethodGet,
			Path:           clitypes.SystemUpgradeJobCurrent(c.EnvID()),
			FailureMessage: "failed to get upgrade job status",
			Render: func(data types.UpgradeJob) error {
				output.Header("Upgrade Job Status")
				return renderUpgradeResults(data)
			},
		})
	}
	confirmed, confirmationErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: "Are you sure you want to update all agents?", Force: force})
	if confirmationErr != nil || !confirmed {
		return confirmationErr
	}
	environments, err := app.Environments(cmd.Ctx)
	if err != nil {
		return err
	}
	environmentIDs := make([]string, 0, len(environments))
	for _, environment := range environments {
		if environment.Enabled {
			environmentIDs = append(environmentIDs, environment.ID)
		}
	}
	return cmdutil.Run(cmd, c, cmdutil.Spec[types.UpgradeJob]{
		Method:         http.MethodPost,
		Path:           clitypes.SystemUpgradeJobs(strings.Join(environmentIDs, ",")),
		FailureMessage: "failed to start upgrade job",
		Render: func(data types.UpgradeJob) error {
			output.Success("Upgrade job started")
			return renderUpgradeResults(data)
		},
	})
}

func renderUpgradeResults(job types.UpgradeJob) error {
	output.KeyValue("Status", job.Status)
	if job.Username != "" {
		output.KeyValue("Triggered By", job.Username)
	}
	if job.ManagerVersionAtStart != "" {
		output.KeyValue("Manager Version", job.ManagerVersionAtStart)
	}
	if job.ManagerTargetVersion != "" {
		output.KeyValue("Target Version", job.ManagerTargetVersion)
	}
	if kit.FromPtr(job.Error) != "" {
		output.KeyValue("Error", *job.Error)
	}
	if job.CompletedAt != nil {
		output.KeyValue("Completed At", job.CompletedAt.Format(time.RFC3339))
	}
	if len(job.Results) == 0 {
		return nil
	}
	rows := make([][]string, len(job.Results))
	for i, res := range job.Results {
		rows[i] = []string{cmp.Or(res.EnvironmentName, res.EnvironmentID), res.Status, res.FromVersion, res.ToVersion, cmp.Or(res.Error, "-")}
	}
	if _, spacingErr := fmt.Fprintln(output.Stdout()); spacingErr != nil {
		return fmt.Errorf("failed to print update status: %w", spacingErr)
	}
	return output.Table([]string{"AGENT", "STATUS", "FROM", "TO", "ERROR"}, rows)
}
