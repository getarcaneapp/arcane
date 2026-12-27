package system

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "system",
		Aliases: []string{"sys"},
		Short:   "System operations",
	}
	cmd.AddCommand(
		newPruneCmd(),
		newDockerInfoCmd(),
		newSystemContainersCmd(),
		newConvertCmd(),
		newUpgradeCmd(),
		newStatsCmd(),
		newMetricsCmd(),
		newDiskUsageCmd(),
		newTemperaturesCmd(),
	)
	return cmd
}

func newPruneCmd() *cobra.Command {
	opts := types.PruneAllRequest{
		Containers: &types.PruneContainersOptions{},
		Images:     &types.PruneImagesOptions{},
		Networks:   &types.PruneNetworksOptions{},
		Volumes:    &types.PruneVolumesOptions{},
		BuildCache: &types.PruneBuildCacheOptions{},
	}
	cmd := &cobra.Command{
		Use:          "prune",
		Short:        "Prune all unused resources",
		Example:      "  arcane-cli system prune\n  arcane-cli system prune --images all --volumes anonymous\n  arcane-cli system prune --images-until 168h",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		PreRunE: func(cmd *cobra.Command, _ []string) error {
			for _, name := range []string{"containers", "images", "networks", "cache"} {
				if err := cmdutil.ExclusiveFlags(cmd, name, name+"-until"); err != nil {
					return err
				}
			}
			switch opts.Volumes.Mode {
			case types.PruneVolumeModeAnonymous:
				cmd.Short = "Prune, deleting unused anonymous volumes and data for good"
			case types.PruneVolumeModeAll:
				cmd.Short = "Prune, deleting all unused volumes and their data for good"
			case types.PruneVolumeModeNone:
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			label := "Are you sure you want to prune all unused resources?"
			if opts.Volumes.Mode != types.PruneVolumeModeNone {
				label = cmd.Short + "?"
			}
			confirmed, confirmationErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: label})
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
				Body:           pruneRequest(opts),
				Render: func(data types.PruneAllResult) error {
					output.Success("System prune started")
					if kit.FromPtr(data.ActivityID) != "" {
						output.Info("See the result with: arcane-cli activities get %s", *data.ActivityID)
					}
					return nil
				},
			})
		},
	}
	flags := cmd.Flags()
	cmdutil.EnumVarP(cmd, flags, &opts.Containers.Mode, "containers", "", types.PruneContainerModeStopped, "Containers to remove", types.PruneContainerModeNone, types.PruneContainerModeStopped)
	cmdutil.EnumVarP(cmd, flags, &opts.Images.Mode, "images", "", types.PruneImageModeDangling, "Unused images to remove", types.PruneImageModeNone, types.PruneImageModeDangling, types.PruneImageModeAll)
	cmdutil.EnumVarP(cmd, flags, &opts.Networks.Mode, "networks", "", types.PruneNetworkModeUnused, "Networks to remove", types.PruneNetworkModeNone, types.PruneNetworkModeUnused)
	cmdutil.EnumVarP(cmd, flags, &opts.Volumes.Mode, "volumes", "", types.PruneVolumeModeNone, "Unused volumes to remove, with their data",
		types.PruneVolumeModeNone, types.PruneVolumeModeAnonymous, types.PruneVolumeModeAll)
	cmdutil.EnumVarP(cmd, flags, &opts.BuildCache.Mode, "cache", "", types.PruneBuildCacheModeNone, "Build cache to remove",
		types.PruneBuildCacheModeNone, types.PruneBuildCacheModeUnused, types.PruneBuildCacheModeAll)
	flags.StringVar(&opts.Containers.Until, "containers-until", "", "Only remove stopped containers older than this (for example 24h)")
	flags.StringVar(&opts.Images.Until, "images-until", "", "Only remove unused images older than this (for example 168h)")
	flags.StringVar(&opts.Networks.Until, "networks-until", "", "Only remove unused networks older than this (for example 24h)")
	flags.StringVar(&opts.BuildCache.Until, "cache-until", "", "Only remove build cache older than this (for example 24h)")
	cmdutil.SetScope(cmdutil.ScopeMergedAction, cmd)
	return cmd
}

func pruneRequest(opts types.PruneAllRequest) types.PruneAllRequest {
	request := types.PruneAllRequest{
		Containers: &types.PruneContainersOptions{
			Mode:  kit.Ternary(opts.Containers.Until != "", types.PruneContainerModeOlderThan, opts.Containers.Mode),
			Until: opts.Containers.Until,
		},
		Images: &types.PruneImagesOptions{
			Mode:  kit.Ternary(opts.Images.Until != "", types.PruneImageModeOlderThan, opts.Images.Mode),
			Until: opts.Images.Until,
		},
		Networks: &types.PruneNetworksOptions{
			Mode:  kit.Ternary(opts.Networks.Until != "", types.PruneNetworkModeOlderThan, opts.Networks.Mode),
			Until: opts.Networks.Until,
		},
	}
	if opts.Volumes.Mode != types.PruneVolumeModeNone {
		request.Volumes = opts.Volumes
	}
	if opts.BuildCache.Until != "" || opts.BuildCache.Mode != types.PruneBuildCacheModeNone {
		request.BuildCache = &types.PruneBuildCacheOptions{
			Mode:  kit.Ternary(opts.BuildCache.Until != "", types.PruneBuildCacheModeOlderThan, opts.BuildCache.Mode),
			Until: opts.BuildCache.Until,
		}
	}
	return request
}

func newDockerInfoCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "info",
		Aliases:      []string{"docker-info"},
		Short:        "Get Docker daemon information",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			// This endpoint returns dockerinfo.Info directly, not wrapped in an
			// ApiResponse envelope.
			body, err := c.DoRaw(cmd.Context(), http.MethodGet, clitypes.SystemDockerInfo(c.EnvID()), nil)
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
			output.KeyValue("Host", result.Name)
			output.KeyValue("Docker Version", result.ServerVersion)
			output.KeyValue("API Version", result.APIVersion)
			output.KeyValue("OS", cmp.Or(result.OperatingSystem, result.Os))
			output.KeyValue("Architecture", result.Arch)
			output.KeyValue("Kernel", result.KernelVersion)
			output.KeyValue("CPUs", result.NCPU)
			output.KeyValue("Memory", output.Bytes(result.MemTotal))
			output.KeyValue("Containers", fmt.Sprintf("%d running, %d paused, %d stopped", result.ContainersRunning, result.ContainersPaused, result.ContainersStopped))
			output.KeyValue("Images", result.Images)
			output.KeyValue("Storage Driver", result.Driver)
			output.KeyValue("Data Directory", result.DockerRootDir)
			output.KeyValue("Go Version", result.GoVersion)
			return nil
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newSystemContainersCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "containers",
		Short: "Bulk container operations",
	}
	cmd.AddCommand(
		newContainersStartCmd(),
		newContainersStopCmd(),
	)
	return cmd
}

func newContainersStartCmd() *cobra.Command {
	var opts struct {
		startStoppedOnlyFlag bool
	}
	cmd := &cobra.Command{
		Use:          "start",
		Short:        "Start all containers",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerActionResult]{
				Method:         http.MethodPost,
				Path:           clitypes.SystemContainersAction(c.EnvID(), kit.Ternary(opts.startStoppedOnlyFlag, "startstopped", "startall")),
				FailureMessage: "failed to start containers",
				Render: func(data types.ContainerActionResult) error {
					if len(data.Errors) == 0 {
						output.Success("%s", kit.Ternary(opts.startStoppedOnlyFlag, "Started all stopped containers", "Started all containers"))
					}
					return nil
				},
				Check: checkContainersAction,
			})
		},
	}
	cmd.Flags().BoolVar(&opts.startStoppedOnlyFlag, "stopped", false, "Only start containers that are currently stopped")
	cmdutil.SetScope(cmdutil.ScopeAll, cmd)
	return cmd
}

func newContainersStopCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "stop",
		Short:        "Stop all containers",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerActionResult]{
				Method:         http.MethodPost,
				Path:           clitypes.SystemContainersAction(c.EnvID(), "stopall"),
				FailureMessage: "failed to stop all containers",
				Render: func(data types.ContainerActionResult) error {
					if len(data.Errors) == 0 {
						output.Success("%s", "Stopped all containers")
					}
					return nil
				},
				Check: checkContainersAction,
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeAll, cmd)
	return cmd
}

func checkContainersAction(data types.ContainerActionResult) error {
	if len(data.Errors) > 0 {
		return errors.New(strings.Join(data.Errors, "; "))
	}
	return nil
}

func newConvertCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "convert <docker-run-command>",
		Short:        "Convert docker run command to compose",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resp, err := c.Request(cmd.Context(), http.MethodPost, clitypes.SystemConvert(c.EnvID()), types.ConvertDockerRunRequest{DockerRunCommand: args[0]})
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

func newUpgradeCmd() *cobra.Command {
	var opts struct {
		target                    string
		force, all, status, check bool
	}
	cmd := &cobra.Command{
		Use:          "upgrade",
		Short:        "Trigger system upgrade",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		PreRunE: func(cmd *cobra.Command, _ []string) error {
			if opts.status && !opts.all {
				return errors.New("--status requires --all")
			}
			if opts.target != "" && (opts.check || opts.all) {
				return errors.New("--target cannot be used with --check or --all")
			}
			return cmdutil.ExclusiveFlags(cmd, "check", "all")
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			app, _ := runtime.From(cmd.Context())
			switch {
			case opts.check:
				return cmdutil.RunEnvironments(cmd, args, runUpgradeCheck, false)
			case app.AllEnvironments() && opts.target != "":
				return errors.New("--target upgrades one agent; pass --agent <id>")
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
				var body any
				if opts.target != "" {
					body = map[string]string{"targetVersion": opts.target}
				}
				return cmdutil.Run(cmd, c, cmdutil.Spec[struct {
					UpToDate bool `json:"upToDate"`
				}]{
					Method:         http.MethodPost,
					Path:           clitypes.SystemUpgrade(c.EnvID()),
					Body:           body,
					FailureMessage: "failed to upgrade system",
					Render: func(data struct {
						UpToDate bool `json:"upToDate"`
					},
					) error {
						if data.UpToDate {
							output.Success("Arcane is already up to date")
							return nil
						}
						output.Success("System upgrade initiated")
						output.Info("Follow it with: arcane-cli system upgrade progress --agent %s", c.EnvID())
						return nil
					},
				})
			}
		},
	}
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip confirmation")
	cmd.Flags().StringVar(&opts.target, "target", "", "Release version to upgrade to (default: the newest available)")
	cmd.Flags().BoolVar(&opts.all, "all", false, "Update all agents with available updates")
	cmd.Flags().BoolVar(&opts.status, "status", false, "Show the status of the latest upgrade job (requires --all)")
	cmd.Flags().BoolVar(&opts.check, "check", false, "Only check whether an upgrade is available")
	cmdutil.SetScope(cmdutil.ScopeGlobal, cmd)
	cmd.AddCommand(newUpgradeProgressCmd())
	return cmd
}

func runUpgradeCheck(cmd *cobra.Command, _ []string) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}
	// Upgrade checks return a direct payload rather than an API envelope.
	body, err := c.DoRaw(cmd.Context(), http.MethodGet, clitypes.SystemUpgradeCheck(c.EnvID()), nil)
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
	output.KeyValue("Can Upgrade", kit.Ternary(result.CanUpgrade, "Yes", "No"))
	output.KeyValue("Message", result.Message)
	return nil
}

func runUpgradeAll(cmd *cobra.Command, force, status bool) error {
	app, _ := runtime.From(cmd.Context())
	if app.AllEnvironments() {
		environments, discoveryErr := app.Environments(cmd.Context())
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
	environments, err := app.Environments(cmd.Context())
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
