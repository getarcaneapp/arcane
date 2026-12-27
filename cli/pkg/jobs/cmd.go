package jobs

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var jobRef = cmdutil.ResourceRef[types.JobStatus, types.JobStatus]{
	EnvironmentScoped: true, Singular: "job", Plural: "jobs", IDHint: "the job ID", ListCmd: "arcane-cli jobs list",
	SearchCandidates: func(ctx context.Context, c *client.Client, identifier string) ([]types.JobStatus, error) {
		result, err := c.DoJSON[types.JobListResponse](ctx, http.MethodGet, clitypes.Jobs(c.EnvID()), nil)
		if err != nil {
			return nil, err
		}
		return slices.DeleteFunc(result.Jobs, func(item types.JobStatus) bool { return !strings.EqualFold(item.ID, identifier) }), nil
	},
	IdentifierOf: func(item types.JobStatus) string { return item.ID },
	Label:        func(item types.JobStatus) string { return item.Name + " (" + item.ID + ")" },
	Promote:      func(item types.JobStatus) *types.JobStatus { return &item },
}

func Command() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "jobs",
		Aliases: []string{"job"},
		Short:   "Manage background jobs",
	}
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	cmd.AddCommand(newSchedulesCmd())
	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newRunCmd())
	cmd.AddCommand(newJobGetCmd())
	cmd.AddCommand(newRestartCmd())
	cmd.AddCommand(newRunsCmd())
	return cmd
}

func newSchedulesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "schedules",
		Short: "Manage job schedules",
	}
	cmd.AddCommand(newGetCmd())
	cmd.AddCommand(newUpdateCmd())
	return cmd
}

func newGetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "get",
		Short:        "Show when background jobs run",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			cfg, err := c.DoJSON[types.JobScheduleConfig](cmd.Context(), http.MethodGet, clitypes.JobSchedules(c.EnvID()), nil)
			if err != nil {
				return fmt.Errorf("failed to get job schedules: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(cfg)
			}

			printSchedules(cfg)
			return nil
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newUpdateCmd() *cobra.Command {
	var opts struct {
		environmentHealthInterval      string
		eventCleanupInterval           string
		expiredSessionsCleanupInterval string
		autoUpdateInterval             string
		dockerClientRefreshInterval    string
		pollingInterval                string
		scheduledPruneInterval         string
		vulnerabilityScanInterval      string
		imageAutoPatchInterval         string
		autoHealInterval               string
	}
	cmd := &cobra.Command{
		Use:          "update",
		Short:        "Change when background jobs run",
		Example:      `  arcane-cli jobs schedules update --auto-update-interval "0 4 * * *"`,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			req := map[string]any{}
			for _, field := range []struct {
				flag  string
				key   string
				value string
			}{
				{flag: "agent-health-interval", key: "environmentHealthInterval", value: opts.environmentHealthInterval},
				{flag: "event-cleanup-interval", key: "eventCleanupInterval", value: opts.eventCleanupInterval},
				{flag: "expired-sessions-cleanup-interval", key: "expiredSessionsCleanupInterval", value: opts.expiredSessionsCleanupInterval},
				{flag: "auto-update-interval", key: "autoUpdateInterval", value: opts.autoUpdateInterval},
				{flag: "docker-client-refresh-interval", key: "dockerClientRefreshInterval", value: opts.dockerClientRefreshInterval},
				{flag: "polling-interval", key: "pollingInterval", value: opts.pollingInterval},
				{flag: "scheduled-prune-interval", key: "scheduledPruneInterval", value: opts.scheduledPruneInterval},
				{flag: "vulnerability-scan-interval", key: "vulnerabilityScanInterval", value: opts.vulnerabilityScanInterval},
				{flag: "image-auto-patch-interval", key: "imageAutoPatchInterval", value: opts.imageAutoPatchInterval},
				{flag: "auto-heal-interval", key: "autoHealInterval", value: opts.autoHealInterval},
			} {
				if cmd.Flags().Changed(field.flag) {
					req[field.key] = field.value
				}
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.JobScheduleConfig]{
				Method:         http.MethodPatch,
				Path:           clitypes.JobSchedules(c.EnvID()),
				Body:           req,
				FailureMessage: "failed to update job schedules",
				Render: func(data types.JobScheduleConfig) error {
					output.Success("Job schedules updated")
					printSchedules(data)
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeMergedAction, cmd)
	cmd.Flags().StringVar(&opts.environmentHealthInterval, "agent-health-interval", "", "Agent health job interval (cron expression)")
	cmd.Flags().StringVar(&opts.eventCleanupInterval, "event-cleanup-interval", "", "Event cleanup job interval (cron expression)")
	cmd.Flags().StringVar(&opts.expiredSessionsCleanupInterval, "expired-sessions-cleanup-interval", "", "Expired sessions cleanup job interval (cron expression)")
	cmd.Flags().StringVar(&opts.autoUpdateInterval, "auto-update-interval", "", "Auto update job interval (cron expression)")
	cmd.Flags().StringVar(&opts.dockerClientRefreshInterval, "docker-client-refresh-interval", "", "Docker client refresh job interval (cron expression)")
	cmd.Flags().StringVar(&opts.pollingInterval, "polling-interval", "", "Image update polling interval (cron expression)")
	cmd.Flags().StringVar(&opts.scheduledPruneInterval, "scheduled-prune-interval", "", "Scheduled prune job interval (cron expression)")
	cmd.Flags().StringVar(&opts.vulnerabilityScanInterval, "vulnerability-scan-interval", "", "Vulnerability scan job interval (cron expression)")
	cmd.Flags().StringVar(&opts.imageAutoPatchInterval, "image-auto-patch-interval", "", "Image auto patch job interval (cron expression)")
	cmd.Flags().StringVar(&opts.autoHealInterval, "auto-heal-interval", "", "Auto heal job interval (cron expression)")
	cmd.MarkFlagsOneRequired("agent-health-interval", "event-cleanup-interval", "expired-sessions-cleanup-interval", "auto-update-interval", "docker-client-refresh-interval",
		"polling-interval", "scheduled-prune-interval", "vulnerability-scan-interval", "image-auto-patch-interval", "auto-heal-interval")
	return cmd
}

func newListCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List background jobs",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			result, err := c.DoJSON[types.JobListResponse](cmd.Context(), http.MethodGet, clitypes.Jobs(c.EnvID()), nil)
			if err != nil {
				return fmt.Errorf("failed to list jobs: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result)
			}

			headers := []string{"ID", "NAME", "CATEGORY", "SCHEDULE", "NEXT RUN", "LAST STATUS", "ENABLED"}
			rows := make([][]string, len(result.Jobs))
			for i, job := range result.Jobs {
				rows[i] = []string{
					job.ID,
					job.Name,
					job.Category,
					job.Schedule,
					output.Time(kit.FromPtr(job.NextRun)),
					statusLabel(kit.FromPtr(job.LastRun).Status),
					kit.Ternary(job.Enabled, "Yes", "No"),
				}
			}

			return cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "jobs"})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newRunCmd() *cobra.Command {
	var opts struct {
		requestID string
	}
	cmd := &cobra.Command{
		Use:          "run <job-id>",
		Short:        "Queue a background job now",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			id := opts.requestID
			if id == "" {
				var value [16]byte
				_, _ = rand.Read(value[:])
				value[6] = (value[6] & 0x0f) | 0x40
				value[8] = (value[8] & 0x3f) | 0x80
				id = fmt.Sprintf("%x-%x-%x-%x-%x", value[0:4], value[4:6], value[6:8], value[8:10], value[10:16])
			}
			result, err := c.DoJSON[types.JobRunResponse](cmd.Context(), http.MethodPost, clitypes.JobAction(c.EnvID(), args[0], "run"), nil, http.Header{"Idempotency-Key": []string{id}})
			if err != nil {
				return fmt.Errorf("failed to queue job (reuse --request-id %s if delivery is uncertain): %w", id, err)
			}

			if !result.Success {
				return fmt.Errorf("job %s failed: %s", args[0], result.Message)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result)
			}
			output.Success("%s", result.Message)
			output.KeyValue("Job", args[0])
			output.KeyValue("Run ID", result.RunID)
			output.KeyValue("Status", statusLabel(result.Status))
			output.Info("Follow it with `arcane-cli jobs runs get %s %s --agent %s`", args[0], result.RunID, c.EnvID())
			return nil
		},
	}
	cmdutil.SetResource(jobRef, cmd)
	cmd.Flags().StringVar(&opts.requestID, "request-id", "", "Stable request ID to reuse when retrying an uncertain submission")
	return cmd
}

func printSchedules(schedules types.JobScheduleConfig) {
	output.Header("Job Schedules")
	output.KeyValue("Agent Health", schedules.EnvironmentHealthInterval)
	output.KeyValue("Event Cleanup", schedules.EventCleanupInterval)
	output.KeyValue("Expired Session Cleanup", schedules.ExpiredSessionsCleanupInterval)
	output.KeyValue("Auto Update", schedules.AutoUpdateInterval)
	output.KeyValue("Docker Client Refresh", schedules.DockerClientRefreshInterval)
	output.KeyValue("Image Update Polling", schedules.PollingInterval)
	output.KeyValue("Scheduled Prune", schedules.ScheduledPruneInterval)
	output.KeyValue("Vulnerability Scan", schedules.VulnerabilityScanInterval)
	output.KeyValue("Image Auto Patch", schedules.ImageAutoPatchInterval)
	output.KeyValue("Auto Heal", schedules.AutoHealInterval)
}
